package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	defaultTimeout = 45 * time.Second
	maxTimeout     = 600 * time.Second
	outputLimit    = 4 << 20
)

var (
	secretEnvNames = []string{
		"ADB_MCP_HTTP_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "WECOM_MCP_HTTP_TOKEN",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	}
	secretShape = regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}`)
)

type bounded struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *bounded) Write(p []byte) (int, error) {
	if b.overflow || b.buf.Len() >= b.limit {
		b.overflow = true
		return len(p), nil
	}
	if room := b.limit - b.buf.Len(); len(p) > room {
		b.overflow = true
		p = p[:room]
	}
	return b.buf.Write(p)
}

func (b *bounded) String() string { return b.buf.String() }

func (b *bounded) Bytes() []byte { return b.buf.Bytes() }

func redact(s string) string {
	for _, key := range secretEnvNames {
		if value := os.Getenv(key); len(value) >= 4 {
			s = strings.ReplaceAll(s, value, "[REDACTED]")
		}
	}
	return secretShape.ReplaceAllString(s, "[REDACTED]")
}

func resolveTimeout(a M) (time.Duration, error) {
	raw, ok := a["timeout_ms"]
	if !ok {
		return defaultTimeout, nil
	}
	var ms int64
	switch v := raw.(type) {
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, errors.New("timeout_ms must be an integer")
		}
		ms = n
	case float64:
		if v != float64(int64(v)) {
			return 0, errors.New("timeout_ms must be an integer")
		}
		ms = int64(v)
	case int:
		ms = int64(v)
	default:
		return 0, errors.New("timeout_ms must be an integer")
	}
	if ms < 1 || ms > maxTimeout.Milliseconds() {
		return 0, fmt.Errorf("timeout_ms must be between 1 and %d", maxTimeout.Milliseconds())
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// flagsTokens converts the optional typed flags object back into native argv
// tokens. Unknown keys are passed through as well, so the typed shortcut never
// narrows the parameter set of adb itself.
func flagsTokens(doc *commandDoc, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("flags must be an object")
	}
	known := map[string]flagDoc{}
	if doc != nil {
		for _, f := range doc.Flags {
			known[f.Name] = f
		}
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := []string{}
	appendValue := func(token string, value any, boolean bool) error {
		if boolean {
			switch v := value.(type) {
			case bool:
				if v {
					out = append(out, token)
				}
			case string:
				parsed, err := strconv.ParseBool(v)
				if err != nil {
					return fmt.Errorf("invalid boolean for %s", token)
				}
				if parsed {
					out = append(out, token)
				}
			default:
				return fmt.Errorf("invalid boolean for %s", token)
			}
			return nil
		}
		if value == nil {
			return nil
		}
		switch v := value.(type) {
		case bool:
			if v {
				out = append(out, token)
			}
		case string:
			out = append(out, token, v)
		case json.Number:
			out = append(out, token, v.String())
		case int:
			out = append(out, token, strconv.Itoa(v))
		case []any:
			for _, item := range v {
				s, ok := item.(string)
				if !ok {
					return fmt.Errorf("values for %s must be strings", token)
				}
				out = append(out, token, s)
			}
		default:
			return fmt.Errorf("invalid value for %s", token)
		}
		return nil
	}
	for _, key := range keys {
		value := object[key]
		if f, ok := known[key]; ok {
			if err := appendValue(f.token(), value, f.Kind == "bool"); err != nil {
				return nil, err
			}
			continue
		}
		name := strings.TrimLeft(key, "-")
		if name == "" {
			continue
		}
		token := "--" + name
		if len(name) == 1 {
			token = "-" + name
		}
		if err := appendValue(token, value, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// invokeNative runs the real adb executable. It deliberately performs no
// command, flag, argument or destination filtering.
func invokeNative(ctx context.Context, bin string, prefix []string, doc *commandDoc, a M) M {
	fail := func(message string) M { return toolResult(message, true) }
	allowed := map[string]bool{"args": true, "flags": true, "input": true, "timeout_ms": true}
	for key := range a {
		if !allowed[key] {
			return fail("Unsupported argument: " + key)
		}
	}

	argv := append([]string{}, prefix...)
	if raw, ok := a["flags"]; ok {
		tokens, err := flagsTokens(doc, raw)
		if err != nil {
			return fail(err.Error())
		}
		argv = append(argv, tokens...)
	}
	raw, ok := a["args"]
	if !ok {
		if prefix == nil {
			return fail("args must be an array of strings")
		}
		raw = []any{}
	}
	items, ok := raw.([]any)
	if !ok {
		return fail("args must be an array of strings")
	}
	for _, item := range items {
		s, ok := item.(string)
		if !ok || strings.ContainsRune(s, 0) {
			return fail("args must contain strings without NUL bytes")
		}
		argv = append(argv, s)
	}
	input := ""
	if v, ok := a["input"]; ok {
		s, ok := v.(string)
		if !ok {
			return fail("input must be a string")
		}
		input = s
	}
	timeout, err := resolveTimeout(a)
	if err != nil {
		return fail(err.Error())
	}

	dir, err := os.MkdirTemp("", "adb-mcp-cwd-")
	if err != nil {
		return fail("Unable to create isolated working directory")
	}
	defer os.RemoveAll(dir)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.Stdin = strings.NewReader(input)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	stdout, stderr := &bounded{limit: outputLimit}, &bounded{limit: outputLimit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()

	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	outText, errText := redact(stdout.String()), redact(stderr.String())
	encoding := "utf-8"
	if !utf8.Valid(stdout.Bytes()) {
		encoding = "base64"
		outText = base64.StdEncoding.EncodeToString([]byte(outText))
	}
	data := M{
		"exit_code":       code,
		"stdout":          outText,
		"stdout_encoding": encoding,
		"stderr":          errText,
		"truncated":       stdout.overflow || stderr.overflow,
	}
	if ctx.Err() != nil {
		data["error"] = "Command cancelled or timed out"
	} else if err != nil && cmd.ProcessState == nil {
		data["error"] = "Unable to start adb; set ADB_MCP_BIN to a native adb executable"
	}
	return toolJSON(data, err != nil || (!stdout.overflow && adbConnectFailed(argv, stdout.String())))
}

// adb sends a connect reply on stdout and can exit 0 even on connection failure.
func adbConnectFailed(argv []string, output string) bool {
	for len(argv) > 0 {
		arg := argv[0]
		argv = argv[1:]
		switch arg {
		case "connect":
			if len(argv) != 1 {
				return false
			}
			reply := strings.TrimSpace(output)
			for _, success := range []string{
				"connected to ", "already connected to ",
				"Connected to emulator on ports ", "Emulator already registered on port ",
			} {
				if strings.HasPrefix(reply, success) {
					return false
				}
			}
			return reply != ""
		case "-a", "-d", "-e", "--exit-on-write-error":
		case "-s", "-t", "-H", "-P", "-L":
			if len(argv) == 0 {
				return false
			}
			argv = argv[1:]
		default:
			if len(arg) <= 2 {
				return false
			}
			switch arg[:2] {
			case "-H", "-P":
			case "-s", "-t":
				if arg[2] < '0' || arg[2] > '9' {
					return false
				}
			default:
				return false
			}
		}
	}
	return false
}
