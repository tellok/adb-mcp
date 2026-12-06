package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

var version = "dev"

const (
	rawTool     = "adb"
	helpTool    = "adb_help"
	versionTool = "adb_version"
	devicesTool = "adb_devices"
)

func respond(ctx context.Context, bin string, r request) (any, int, string) {
	switch r.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(r.Params, &p)
		negotiated := p.ProtocolVersion
		switch negotiated {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			negotiated = "2025-11-25"
		}
		return M{
			"protocolVersion": negotiated,
			"capabilities":    M{"tools": M{}},
			"serverInfo":      M{"name": "adb-mcp", "version": version},
			"instructions":    "adb-mcp exposes every native adb command and parameter. The adb tool passes argv through without filtering. Generated adb_* command tools are discoverability shortcuts built from the installed adb help output; the adb tool remains authoritative for any command, flag or syntax not present in that help text.",
		}, 0, ""
	case "ping":
		return M{}, 0, ""
	case "tools/list":
		tools := []M{rawDefinition(), simpleDefinition(helpTool, "Run native adb help and return its full text.", []string{"help"}), simpleDefinition(versionTool, "Run native adb version.", []string{"version"}), simpleDefinition(devicesTool, "List connected devices with native adb devices -l.", []string{"devices", "-l"})}
		tools = append(tools, catalogDefinitions(bin)...)
		return M{"tools": tools}, 0, ""
	case "tools/call":
		var p toolCall
		if err := json.Unmarshal(r.Params, &p); err != nil || p.Name == "" {
			return nil, -32602, "invalid tool parameters"
		}
		switch p.Name {
		case rawTool:
			return invokeNative(ctx, bin, nil, nil, p.Arguments), 0, ""
		case helpTool:
			return invokeNative(ctx, bin, []string{"help"}, nil, M{}), 0, ""
		case versionTool:
			return invokeNative(ctx, bin, []string{"version"}, nil, M{}), 0, ""
		case devicesTool:
			return invokeNative(ctx, bin, []string{"devices", "-l"}, nil, M{}), 0, ""
		default:
			if doc, ok := findCommand(bin, p.Name); ok {
				var prefix []string
				if !doc.DocOnly {
					prefix = []string{doc.Command}
				}
				return invokeNative(ctx, bin, prefix, &doc, p.Arguments), 0, ""
			}
			return nil, -32602, "unknown tool"
		}
	default:
		return nil, -32601, "method not found"
	}
}

func simpleDefinition(name, description string, _ []string) M {
	return M{
		"name":        name,
		"description": description,
		"inputSchema": M{"type": "object", "properties": M{}, "additionalProperties": false},
		"outputSchema": M{"type": "object", "properties": M{
			"exit_code":       M{"type": "integer"},
			"stdout":          M{"type": "string"},
			"stdout_encoding": M{"type": "string", "enum": []string{"utf-8", "base64"}},
			"stderr":          M{"type": "string"},
			"truncated":       M{"type": "boolean"},
			"error":           M{"type": "string"},
		}, "required": []string{"exit_code", "stdout", "stdout_encoding", "stderr", "truncated"}, "additionalProperties": false},
		"annotations": M{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": true},
	}
}

func rawDefinition() M {
	return M{
		"name":        rawTool,
		"description": "Run any native adb command with its original argv tokens. Every command and parameter supported by the installed adb binary is accepted; nothing is filtered, rewritten or blocked. Include global options such as -s before the command, or pass them through ANDROID_SERIAL / ADB_SERVER_SOCKET. Use [\"help\"] or [\"shell\", \"...\", \"--help\"] for discovery. Commands not listed in adb help still work here.",
		"inputSchema": M{"type": "object", "properties": M{
			"args":       M{"type": "array", "items": M{"type": "string"}, "description": "Verbatim argv tokens after the adb executable. All native flags and parameters are accepted without filtering."},
			"input":      M{"type": "string", "description": "Optional UTF-8 stdin for commands that read from standard input."},
			"timeout_ms": M{"type": "integer", "minimum": 1, "maximum": 600000, "description": "Optional timeout in milliseconds; default 45000."},
		}, "required": []string{"args"}, "additionalProperties": false},
		"outputSchema": M{"type": "object", "properties": M{
			"exit_code":       M{"type": "integer", "description": "Native adb process exit status."},
			"stdout":          M{"type": "string", "description": "Original stdout rendered by adb."},
			"stdout_encoding": M{"type": "string", "enum": []string{"utf-8", "base64"}},
			"stderr":          M{"type": "string"},
			"truncated":       M{"type": "boolean"},
			"error":           M{"type": "string"},
		}, "required": []string{"exit_code", "stdout", "stdout_encoding", "stderr", "truncated"}, "additionalProperties": false},
		"annotations": M{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
	}
}

func binPath() string {
	if path := strings.TrimSpace(os.Getenv("ADB_MCP_BIN")); path != "" {
		return path
	}
	return "adb"
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--http" {
		if err := runHTTP(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "Usage: adb-mcp [--version|--http]")
		os.Exit(2)
	}
	if err := serve(context.Background(), binPath(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
