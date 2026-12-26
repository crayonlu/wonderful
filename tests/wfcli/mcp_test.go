package wfcli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
)

// mcpListFakeHandler is a minimal Streamable HTTP MCP server: just enough of
// initialize/tools/list for `wf mcp list` to report a protocol version and a
// tool name.
func mcpListFakeHandler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		ID     *int64 `json:"id"`
		Method string `json:"method"`
	}
	_ = json.Unmarshal(body, &req)
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{"jsonrpc": "2.0", "id": *req.ID}
	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "sess-mcplist")
		resp["result"] = map[string]any{
			"protocolVersion": "2025-06-18",
			"serverInfo":      map[string]any{"name": "fake", "version": "0.0.1"},
			"capabilities":    map[string]any{},
		}
	case "tools/list":
		resp["result"] = map[string]any{"tools": []any{
			map[string]any{"name": "ping", "description": "pings", "inputSchema": map[string]any{"type": "object"}},
		}}
	default:
		resp["error"] = map[string]any{"code": -32601, "message": "unknown method"}
	}
	b, _ := json.Marshal(resp)
	_, _ = w.Write(b)
}

func writeMcpConfig(t *testing.T, toml string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "wf.toml")
	if err := os.WriteFile(path, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// BF-0603-INSPECT: `wf mcp list` surfaces the protocol version and real tool
// names that were previously only visible in the McpServerReady event.
func TestMcpListReportsProtocolAndTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(mcpListFakeHandler))
	defer srv.Close()
	cfgPath := writeMcpConfig(t, "[[mcp.servers]]\nname = \"fake\"\nurl = \""+srv.URL+"\"\n")
	t.Setenv("WF_CONFIG", cfgPath)
	t.Setenv("WF_CREDENTIALS_PATH", "")

	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"mcp", "list", "--json"}, &out, &errb)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	var rows []struct {
		Server   string   `json:"server"`
		Protocol string   `json:"protocol"`
		Status   string   `json:"status"`
		Tools    []string `json:"tools"`
	}
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatalf("bad json %v: %s", err, out.String())
	}
	if len(rows) != 1 || rows[0].Server != "fake" || rows[0].Status != "ok" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Protocol != "2025-06-18" {
		t.Fatalf("protocol = %q", rows[0].Protocol)
	}
	if len(rows[0].Tools) != 1 || rows[0].Tools[0] != "ping" {
		t.Fatalf("tools = %+v", rows[0].Tools)
	}
}

// A server with no reachable transport is reported per-row, not fatal.
func TestMcpListReportsUnreachableServer(t *testing.T) {
	cfgPath := writeMcpConfig(t, "[[mcp.servers]]\nname = \"dead\"\nurl = \"http://127.0.0.1:1\"\n")
	t.Setenv("WF_CONFIG", cfgPath)
	t.Setenv("WF_CREDENTIALS_PATH", "")

	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"mcp", "list"}, &out, &errb)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "dead:") {
		t.Fatalf("out = %q", out.String())
	}
}

func TestMcpListNoServers(t *testing.T) {
	cfgPath := writeMcpConfig(t, "")
	t.Setenv("WF_CONFIG", cfgPath)
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"mcp", "list"}, &out, &errb); code != 0 {
		t.Fatalf("code = %d stderr=%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "no MCP servers") {
		t.Fatalf("out = %q", out.String())
	}
}

// BF-0604-CLI: `wf mcp auth` on a server that does not use oauth fails fast
// with a clear message instead of trying to drive a flow that was never
// configured.
func TestMcpAuthRejectsNonOAuthServer(t *testing.T) {
	cfgPath := writeMcpConfig(t, "[[mcp.servers]]\nname = \"plain\"\nurl = \"http://127.0.0.1:1\"\n")
	t.Setenv("WF_CONFIG", cfgPath)
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"mcp", "auth", "plain"}, &out, &errb)
	if code != 2 {
		t.Fatalf("code = %d, stdout=%s stderr=%s", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "does not use oauth") {
		t.Fatalf("stderr = %q", errb.String())
	}
}

func TestMcpAuthUnknownServer(t *testing.T) {
	cfgPath := writeMcpConfig(t, "")
	t.Setenv("WF_CONFIG", cfgPath)
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"mcp", "auth", "ghost"}, &out, &errb)
	if code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errb.String(), "no server named") {
		t.Fatalf("stderr = %q", errb.String())
	}
}

func TestMcpUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"mcp"}, &out, &errb); code != 2 {
		t.Fatalf("code = %d", code)
	}
}
