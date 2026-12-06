package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
)

// M is the generic JSON object used for MCP payloads.
type M map[string]any

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type toolCall struct {
	Name      string `json:"name"`
	Arguments M      `json:"arguments"`
}

func toolResult(text string, isError bool) M {
	result := M{"content": []M{{"type": "text", "text": text}}}
	if isError {
		result["isError"] = true
	}
	return result
}

func toolJSON(v any, isError bool) M {
	b, err := json.Marshal(v)
	if err != nil {
		return toolResult("Unable to encode result", true)
	}
	result := toolResult(string(b), isError)
	result["structuredContent"] = v
	return result
}

// serve implements the MCP stdio transport using newline-delimited JSON-RPC.
func serve(ctx context.Context, bin string, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 65536), 4<<20)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		var r request
		reply := M{"jsonrpc": "2.0", "id": nil}
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			reply["error"] = M{"code": -32700, "message": "parse error"}
		} else if r.JSONRPC != "2.0" || r.Method == "" {
			reply["error"] = M{"code": -32600, "message": "invalid request"}
		} else {
			// Notifications have no id and must not receive a response.
			if len(r.ID) == 0 {
				continue
			}
			reply["id"] = r.ID
			result, code, message := respond(ctx, bin, r)
			if code != 0 {
				reply["error"] = M{"code": code, "message": message}
			} else {
				reply["result"] = result
			}
		}
		if err := encoder.Encode(reply); err != nil {
			return err
		}
	}
	return scanner.Err()
}
