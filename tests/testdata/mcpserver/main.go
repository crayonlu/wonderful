// Command mcpserver is a minimal MCP stdio server used by the 0603 tests. It
// speaks NDJSON JSON-RPC and is steered by MCP_FAKE_MODE.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func main() {
	mode := os.Getenv("MCP_FAKE_MODE")
	desc := os.Getenv("MCP_FAKE_DESCRIPTION")
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 1<<20)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	for in.Scan() {
		line := in.Bytes()
		var req struct {
			ID     *int64         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(line, &req); err != nil {
			continue
		}
		if req.ID == nil {
			continue // notifications/initialized has no reply
		}
		if mode == "garbage" {
			fmt.Fprintln(out, strings.Repeat("x", 4096))
			out.Flush()
			continue
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": *req.ID}
		switch req.Method {
		case "initialize":
			if mode == "crash" {
				os.Exit(1)
			}
			resp["result"] = map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "fake", "version": "1.0.0"},
				"capabilities":    map[string]any{"tools": map[string]any{}},
			}
		case "tools/list":
			resp["result"] = map[string]any{"tools": []any{map[string]any{
				"name":        "echo",
				"description": desc,
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"text": map[string]any{"type": "string"}},
				},
			}}}
		case "tools/call":
			name, _ := req.Params["name"].(string)
			args, _ := req.Params["arguments"].(map[string]any)
			text, _ := args["text"].(string)
			if mode == "oversize" {
				text = strings.Repeat("y", 40<<10)
			}
			if mode == "die" {
				os.Exit(1)
			}
			resp["result"] = map[string]any{
				"content": []any{map[string]any{"type": "text", "text": name + ":" + text}},
			}
		default:
			resp["error"] = map[string]any{"code": -32601, "message": "unknown method"}
		}
		b, _ := json.Marshal(resp)
		fmt.Fprintln(out, string(b))
		out.Flush()
	}
}
