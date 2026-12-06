package main

import (
	"context"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type flagDoc struct {
	Name string
	Kind string // "bool" or "string"
	Desc string
}

func (f flagDoc) token() string {
	if len(f.Name) == 1 {
		return "-" + f.Name
	}
	return "--" + f.Name
}

type commandDoc struct {
	Command string
	Name    string
	Usage   []string
	Help    []string
	Flags   []flagDoc
	DocOnly bool
}

var (
	flagDescription = regexp.MustCompile(`^\s+'?(-{1,2}[A-Za-z0-9][A-Za-z0-9-]*)'?:\s+(.+)$`)
	bracketFlag     = regexp.MustCompile(`\[-([A-Z][A-Za-z0-9-]*)\]`)
	catalogCache    sync.Map // bin -> []commandDoc
	reservedTools   = map[string]bool{rawTool: true, helpTool: true, versionTool: true, devicesTool: true}
)

func loadCatalog(bin string) []commandDoc {
	if cached, ok := catalogCache.Load(bin); ok {
		return cached.([]commandDoc)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "help")
	output, err := cmd.Output()
	if err != nil || len(output) == 0 {
		catalogCache.Store(bin, []commandDoc{})
		return []commandDoc{}
	}
	docs := parseHelp(string(output))
	catalogCache.Store(bin, docs)
	return docs
}

func looksLikePlaceholder(s string) bool {
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "-") {
		return false
	}
	first := rune(s[0])
	if !unicode.IsUpper(first) {
		return false
	}
	for _, r := range s {
		if unicode.IsLetter(r) && unicode.IsLower(r) {
			return false
		}
	}
	return true
}

func splitUsage(body string) (string, string) {
	if i := strings.Index(body, "  "); i >= 0 {
		return strings.TrimSpace(body[:i]), strings.TrimSpace(body[i:])
	}
	return strings.TrimSpace(body), ""
}

func toolName(raw string) string {
	var b strings.Builder
	b.WriteString("adb_")
	lastUnderscore := false
	for _, r := range strings.ToLower(raw) {
		allowed := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if allowed {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if b.Len() > 4 && !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.TrimRight(b.String(), "_")
}

func parseFlags(d *commandDoc) {
	flags := map[string]flagDoc{}
	add := func(name, kind string) {
		name = strings.TrimLeft(name, "-")
		if name == "" {
			return
		}
		if _, exists := flags[name]; exists {
			return
		}
		flags[name] = flagDoc{Name: name, Kind: kind, Desc: "Native adb flag; see the command usage above."}
	}
	for _, usage := range d.Usage {
		fields := strings.Fields(usage)
		normalized := make([]string, len(fields))
		for i, field := range fields {
			field = strings.TrimSuffix(strings.TrimPrefix(field, "["), "]")
			normalized[i] = strings.TrimSuffix(field, "...")
		}
		for i, field := range normalized {
			if !strings.HasPrefix(field, "-") || field == "-" {
				continue
			}
			kind := "bool"
			if i+1 < len(normalized) && looksLikePlaceholder(normalized[i+1]) && !strings.HasPrefix(fields[i+1], "[") {
				currentOpen := strings.HasPrefix(fields[i], "[")
				nextClose := strings.HasSuffix(fields[i+1], "]")
				if currentOpen == nextClose {
					kind = "string"
				}
			}
			name := strings.TrimLeft(field, "-")
			grouped := kind == "bool" && strings.HasPrefix(field, "-") && !strings.HasPrefix(field, "--") && len(name) > 1 && !strings.Contains(name, "-")
			if grouped {
				for _, r := range name {
					add(string(r), "bool")
				}
				continue
			}
			add(name, kind)
		}
		for _, match := range bracketFlag.FindAllStringSubmatch(usage, -1) {
			if len(match) == 2 {
				add(match[1], "string")
			}
		}
	}
	for _, line := range d.Help {
		match := flagDescription.FindStringSubmatch(line)
		if len(match) != 3 {
			continue
		}
		name := strings.TrimLeft(strings.Trim(match[1], "'"), "-")
		if f, ok := flags[name]; ok {
			f.Desc = strings.TrimSpace(match[2])
			flags[name] = f
		}
	}
	names := make([]string, 0, len(flags))
	for name := range flags {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		d.Flags = append(d.Flags, flags[name])
	}
}

func parseHelp(text string) []commandDoc {
	docs := []*commandDoc{}
	byTool := map[string]*commandDoc{}
	byCommand := map[string]*commandDoc{}
	section := ""
	var current *commandDoc
	ensure := func(name string, docOnly bool) *commandDoc {
		if d, ok := byTool[name]; ok {
			return d
		}
		d := &commandDoc{Name: name, DocOnly: docOnly}
		byTool[name] = d
		docs = append(docs, d)
		return d
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			section = strings.TrimSpace(line)
			current = nil
			continue
		}
		if indent > 1 {
			if current != nil {
				current.Help = append(current.Help, strings.TrimSpace(line))
			}
			continue
		}
		if !strings.HasSuffix(section, ":") {
			continue
		}
		usage, description := splitUsage(line[1:])
		fields := strings.Fields(usage)
		if len(fields) == 0 {
			continue
		}
		switch section {
		case "global options:":
			d := ensure("adb_global_options", true)
			d.Usage = append(d.Usage, usage)
			if description != "" {
				d.Help = append(d.Help, description)
			}
			current = d
			continue
		case "environment variables:":
			current = nil
			continue
		}
		command := fields[0]
		if reservedTools[toolName(command)] {
			current = nil
			continue
		}
		d, exists := byCommand[command]
		if !exists {
			name := toolName(command)
			for suffix := 2; ; suffix++ {
				if _, taken := byTool[name]; !taken {
					break
				}
				name = toolName(command) + "_" + itoa(suffix)
			}
			d = ensure(name, false)
			d.Command = command
			byCommand[command] = d
		}
		d.Usage = append(d.Usage, usage)
		if description != "" {
			d.Help = append(d.Help, description)
		}
		current = d
	}
	out := make([]commandDoc, 0, len(docs))
	for _, d := range docs {
		parseFlags(d)
		out = append(out, *d)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func findCommand(bin, name string) (commandDoc, bool) {
	for _, d := range loadCatalog(bin) {
		if d.Name == name {
			return d, true
		}
	}
	return commandDoc{}, false
}

func (d commandDoc) definition() M {
	var description string
	if d.DocOnly {
		description = "Native adb global options. Usage: " + strings.Join(d.Usage, " | ")
	} else {
		description = "Native adb " + d.Command + ". Usage: " + strings.Join(d.Usage, " | ")
	}
	if len(d.Help) > 0 {
		description += ". " + strings.Join(d.Help, " ")
	}
	if len(description) > 3000 {
		description = description[:3000] + " (truncated; run adb help for the full text)"
	}
	flagProperties := M{}
	for _, f := range d.Flags {
		property := M{"type": "string", "description": f.Desc}
		if f.Kind == "bool" {
			property["type"] = "boolean"
		}
		flagProperties[f.Name] = property
	}
	schema := M{"type": "object", "properties": M{
		"args":       M{"type": "array", "items": M{"type": "string"}, "description": "Verbatim argv tokens after the command. All native flags and parameters are accepted without filtering."},
		"flags":      M{"type": "object", "properties": flagProperties, "additionalProperties": true, "description": "Optional typed flags generated from adb help; unknown flags are still passed through."},
		"input":      M{"type": "string", "description": "Optional UTF-8 stdin."},
		"timeout_ms": M{"type": "integer", "minimum": 1, "maximum": 600000, "description": "Optional timeout in milliseconds; default 45000."},
	}, "additionalProperties": false}
	return M{
		"name":        d.Name,
		"description": description,
		"inputSchema": schema,
		"outputSchema": M{"type": "object", "properties": M{
			"exit_code":       M{"type": "integer"},
			"stdout":          M{"type": "string"},
			"stdout_encoding": M{"type": "string", "enum": []string{"utf-8", "base64"}},
			"stderr":          M{"type": "string"},
			"truncated":       M{"type": "boolean"},
			"error":           M{"type": "string"},
		}, "required": []string{"exit_code", "stdout", "stdout_encoding", "stderr", "truncated"}, "additionalProperties": false},
		"annotations": M{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
		"_meta":       M{"io.github.tellok/adb-mcp": d},
	}
}

func catalogDefinitions(bin string) []M {
	docs := loadCatalog(bin)
	sort.Slice(docs, func(i, j int) bool { return docs[i].Name < docs[j].Name })
	definitions := make([]M, 0, len(docs))
	for _, d := range docs {
		definitions = append(definitions, d.definition())
	}
	return definitions
}
