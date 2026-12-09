package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const helpFixture = `Android Debug Bridge version TEST

global options:
 -s SERIAL                use device with given serial
 -H HOST                  name of adb server host
 -P PORT                  port of adb server

general commands:
 devices [-l]             list connected devices
 help                     show this help message
 version                  show version num

networking:
 connect HOST[:PORT]      connect to a device via TCP/IP
 forward --list           list all forward socket connections
 forward [--no-rebind] LOCAL REMOTE
     forward socket connection
 reverse --remove-all     remove all reverse socket connections

shell:
 shell [-e ESCAPE] [-n] [-Tt] [-x] [COMMAND...]
     run remote shell command
     -e: choose escape character
     -n: don't read from stdin
 emu COMMAND              run emulator console command

app installation:
 install [-lrtsdg] [--instant] PACKAGE
     push a single package and install it
     -r: replace existing application
 install-multiple [-lrtsdpg] PACKAGE...
     push multiple APKs
 uninstall [-k] PACKAGE
     remove this app package
     -k: keep data and cache

debugging:
 logcat                   show device log
 bugreport [PATH]
     write bugreport to given PATH

scripting:
 wait-for[-TRANSPORT]-STATE...
     wait for device to be in a given state
 get-state                print offline or device
 reboot [bootloader|recovery]
     reboot the device

internal debugging:
 start-server             ensure that there is a server running
 kill-server              kill the server

environment variables:
 $ADB_TRACE
     comma separated list of debug info
`

func stubADB(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	helpFile := filepath.Join(dir, "help.txt")
	if err := os.WriteFile(helpFile, []byte(helpFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "adb")
	script := `#!/bin/sh
if [ "$1" = "help" ]; then
  cat "$ADB_MCP_TEST_HELP"
  exit 0
fi
if [ "$1" = "version" ]; then
  printf 'Android Debug Bridge version TEST\n'
  exit 0
fi
printf 'ARGV'
for a in "$@"; do printf ' <%s>' "$a"; done
printf '\n'
cat
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADB_MCP_TEST_HELP", helpFile)
	catalogCache.Delete(path)
	return path
}

func structured(t *testing.T, result M) M {
	t.Helper()
	data, ok := result["structuredContent"].(M)
	if !ok {
		t.Fatalf("missing structuredContent: %#v", result)
	}
	return data
}

func callRespond(t *testing.T, bin, name string, arguments M) M {
	t.Helper()
	params, err := json.Marshal(M{"name": name, "arguments": arguments})
	if err != nil {
		t.Fatal(err)
	}
	raw, code, message := respond(context.Background(), bin, request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "tools/call",
		Params:  params,
	})
	if code != 0 {
		t.Fatalf("tools/call returned %d: %s", code, message)
	}
	result, ok := raw.(M)
	if !ok {
		t.Fatalf("unexpected result: %#v", raw)
	}
	return result
}

func TestRawToolPassesEveryArgumentVerbatim(t *testing.T) {
	bin := stubADB(t)
	args := []any{"-s", "SERIAL_PLACEHOLDER", "shell", "echo", "--flag", "value with space", "|", "&&", ";"}
	result := callRespond(t, bin, rawTool, M{"args": args})
	data := structured(t, result)
	if data["exit_code"] != 0 {
		t.Fatalf("unexpected exit: %#v", data)
	}
	want := "<-s> <SERIAL_PLACEHOLDER> <shell> <echo> <--flag> <value with space> <|> <&&> <;>"
	if got := data["stdout"]; got != "ARGV "+want+"\n" {
		t.Fatalf("argv was altered: %q", got)
	}
}

func TestRawToolAcceptsCommandsAbsentFromHelp(t *testing.T) {
	bin := stubADB(t)
	result := callRespond(t, bin, rawTool, M{"args": []any{"exec-out", "SERIAL_PLACEHOLDER", "cmd", "package", "list"}})
	data := structured(t, result)
	if !strings.Contains(data["stdout"].(string), "<exec-out> <SERIAL_PLACEHOLDER> <cmd> <package> <list>") {
		t.Fatalf("undocumented command was filtered: %#v", data)
	}
}

func TestConnectReportsNativeFailureOnExitZero(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-adb")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' \"$ADB_FIXTURE_REPLY\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const failed = "failed to connect to fixture: Connection refused"
	for _, tc := range []struct {
		args  []any
		reply string
		fail  bool
	}{
		{[]any{"connect", "fixture"}, failed, true},
		{[]any{"-Hhost", "-P", "5037", "connect", "fixture"}, failed, true},
		{[]any{"connect", "fixture"}, "already connected to fixture", false},
		{[]any{"shell", "echo", "connect", "fixture"}, failed, false},
	} {
		t.Setenv("ADB_FIXTURE_REPLY", tc.reply)
		result := callRespond(t, bin, rawTool, M{"args": tc.args})
		data := structured(t, result)
		if (result["isError"] == true) != tc.fail || data["exit_code"] != 0 || data["stdout"] != tc.reply+"\n" {
			t.Fatalf("%v returned %+v", tc.args, result)
		}
	}
}

func TestRawToolRejectsUnsupportedFields(t *testing.T) {
	bin := stubADB(t)
	result := callRespond(t, bin, rawTool, M{"args": []any{"version"}, "filter": "deny"})
	if got := result["isError"]; got != true {
		t.Fatalf("expected isError, got %#v", result)
	}
}

func TestCatalogCoversEveryHelpCommand(t *testing.T) {
	bin := stubADB(t)
	docs := loadCatalog(bin)
	want := []string{
		"connect", "forward", "reverse", "shell", "emu",
		"install", "install-multiple", "uninstall", "logcat", "bugreport", "get-state",
		"reboot", "start-server", "kill-server",
	}
	names := map[string]bool{}
	for _, doc := range docs {
		if names[doc.Name] {
			t.Fatalf("duplicate tool name: %s", doc.Name)
		}
		names[doc.Name] = true
		if doc.DocOnly {
			continue
		}
		if doc.Command == "" {
			t.Fatalf("empty command for %s", doc.Name)
		}
	}
	for _, command := range want {
		name := toolName(command)
		if !names[name] {
			t.Fatalf("missing catalog tool for %s (%s)", command, name)
		}
	}
	if len(docs) < len(want) {
		t.Fatalf("catalog has %d tools, want at least %d", len(docs), len(want))
	}
	if !names["adb_wait_for_transport_state"] {
		t.Fatalf("missing tool for wait-for[-TRANSPORT]-STATE...")
	}
	if !names["adb_global_options"] {
		t.Fatal("missing tool for global options")
	}
}

func TestCatalogParsesAllFlagForms(t *testing.T) {
	bin := stubADB(t)
	flags := map[string]map[string]bool{}
	kinds := map[string]map[string]string{}
	for _, doc := range loadCatalog(bin) {
		flags[doc.Name] = map[string]bool{}
		kinds[doc.Name] = map[string]string{}
		for _, f := range doc.Flags {
			flags[doc.Name][f.Name] = true
			kinds[doc.Name][f.Name] = f.Kind
		}
	}
	for name, expected := range map[string][]string{
		"adb_shell":                    {"e", "n", "T", "t", "x"},
		"adb_install":                  {"l", "r", "t", "s", "d", "g", "instant"},
		"adb_uninstall":                {"k"},
		"adb_forward":                  {"list", "no-rebind"},
		"adb_global_options":           {"s", "H", "P"},
		"adb_wait_for_transport_state": {"TRANSPORT"},
	} {
		for _, flag := range expected {
			if !flags[name][flag] {
				t.Fatalf("%s is missing flag %s; have %v", name, flag, flags[name])
			}
		}
	}
	if kinds["adb_shell"]["e"] != "string" {
		t.Fatalf("-e must be a value flag, got %s", kinds["adb_shell"]["e"])
	}
	if kinds["adb_install"]["r"] != "bool" {
		t.Fatalf("-r must be a boolean flag, got %s", kinds["adb_install"]["r"])
	}
}

func TestTypedToolMapsFlagsAndArgs(t *testing.T) {
	bin := stubADB(t)
	result := callRespond(t, bin, "adb_install", M{
		"flags": M{"r": true, "abi": "arm64", "instant": true},
		"args":  []any{"PACKAGE_PLACEHOLDER"},
	})
	data := structured(t, result)
	if !strings.Contains(data["stdout"].(string), "<install> <--abi> <arm64> <--instant> <-r> <PACKAGE_PLACEHOLDER>") {
		t.Fatalf("typed flags were not mapped to native argv: %#v", data)
	}
}

func TestTypedToolPassesUnknownFlags(t *testing.T) {
	bin := stubADB(t)
	result := callRespond(t, bin, "adb_shell", M{
		"flags": M{"was-never-in-help": "value"},
		"args":  []any{"echo", "ok"},
	})
	data := structured(t, result)
	if !strings.Contains(data["stdout"].(string), "<--was-never-in-help> <value> <echo> <ok>") {
		t.Fatalf("unknown flag was narrowed: %#v", data)
	}
}

func TestToolsListIncludesRawAndGeneratedTools(t *testing.T) {
	bin := stubADB(t)
	params, _ := json.Marshal(M{})
	raw, code, message := respond(context.Background(), bin, request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/list", Params: params})
	if code != 0 {
		t.Fatalf("tools/list returned %d: %s", code, message)
	}
	list := raw.(M)["tools"].([]M)
	found := map[string]bool{}
	for _, tool := range list {
		found[tool["name"].(string)] = true
	}
	for _, name := range []string{rawTool, helpTool, versionTool, devicesTool, "adb_shell", "adb_install", "adb_global_options"} {
		if !found[name] {
			t.Fatalf("tools/list is missing %s", name)
		}
	}
	if len(list) < 20 {
		t.Fatalf("tools/list has only %d tools", len(list))
	}
}

func TestStdioServeRoundTrip(t *testing.T) {
	bin := stubADB(t)
	in := bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"adb_version","arguments":{}}}
`)
	var out bytes.Buffer
	if err := serve(context.Background(), bin, in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d: %s", len(lines), out.String())
	}
	var first, second map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("protocol negotiation failed: %#v", first)
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatal(err)
	}
	content := second["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "Android Debug Bridge version TEST") {
		t.Fatalf("unexpected stdio result: %s", content)
	}
}

func TestSecretValuesAreRedacted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "adb")
	script := "#!/bin/sh\nprintf '%s\\n' \"$ADB_MCP_HTTP_TOKEN\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADB_MCP_HTTP_TOKEN", "secret-test-value-1234")
	catalogCache.Delete(path)
	result := invokeNative(context.Background(), path, []string{"version"}, nil, M{})
	data := structured(t, result)
	if strings.Contains(data["stdout"].(string), "secret-test-value-1234") {
		t.Fatalf("secret leaked into output: %#v", data)
	}
	if !strings.Contains(data["stdout"].(string), "[REDACTED]") {
		t.Fatalf("redaction marker missing: %#v", data)
	}
}

func TestBinaryOutputUsesBase64(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "adb")
	script := "#!/bin/sh\nprintf '\\377\\376'\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	catalogCache.Delete(path)
	result := invokeNative(context.Background(), path, []string{"version"}, nil, M{})
	data := structured(t, result)
	if data["stdout_encoding"] != "base64" {
		t.Fatalf("expected base64 encoding: %#v", data)
	}
}

func TestGlobalOptionsArePassedThrough(t *testing.T) {
	bin := stubADB(t)
	result := callRespond(t, bin, "adb_global_options", M{"args": []any{"-s", "SERIAL_PLACEHOLDER", "devices"}})
	data := structured(t, result)
	if !strings.Contains(data["stdout"].(string), "<-s> <SERIAL_PLACEHOLDER> <devices>") {
		t.Fatalf("global options tool altered argv: %#v", data)
	}
}
