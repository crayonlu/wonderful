package wfmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// A server that marks a tool readOnlyHint must be classified read-only, so the
// approval policy and the registry can treat it as safe. A tool that is also
// destructiveHint, or carries no annotations, stays writable.
func TestReadOnlyHintClassification(t *testing.T) {
	tools := []map[string]any{
		{"name": "lookup", "description": "read", "inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true}},
		{"name": "write", "description": "write", "inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": false}},
		{"name": "danger", "description": "both", "inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": true}},
		{"name": "bare", "description": "none", "inputSchema": map[string]any{"type": "object"}},
	}
	payload, _ := json.Marshal(map[string]any{"tools": tools})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     *int64 `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + fmt.Sprint(*req.ID) + `,"result":` + initOK + `}`))
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + fmt.Sprint(*req.ID) + `,"result":` + string(payload) + `}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer srv.Close()

	pool, err := wfmcp.NewPool(wfmcp.PoolConfig{
		Servers: []wfmcp.ServerSpec{{Name: "anno", URL: srv.URL}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	want := map[string]bool{"lookup": true, "write": false, "danger": false, "bare": false}
	got := map[string]bool{}
	for _, def := range pool.Tools() {
		got[def.OriginalName] = def.ReadOnly
		// The registered tool must reflect the same classification.
		if tool := wfmcp.NewTool(pool, def); tool.IsReadOnly() != def.ReadOnly {
			t.Fatalf("%s: tool.IsReadOnly=%v, def.ReadOnly=%v", def.OriginalName, tool.IsReadOnly(), def.ReadOnly)
		}
		// Only a read-only remote tool may run concurrently; an unannotated
		// call may mutate shared state on the server.
		tool := wfmcp.NewTool(pool, def)
		wantSafety := wfcore.ParallelUnsafe
		if def.ReadOnly {
			wantSafety = wfcore.ParallelSafe
		}
		if got := tool.ParallelSafety(nil); got != wantSafety {
			t.Fatalf("%s: ParallelSafety=%v, want %v", def.OriginalName, got, wantSafety)
		}
	}
	for name, w := range want {
		if g, ok := got[name]; !ok {
			t.Fatalf("tool %q missing from pool (%v)", name, got)
		} else if g != w {
			t.Fatalf("%s: ReadOnly=%v, want %v", name, g, w)
		}
	}
}

var _ = context.Background
var _ wfcore.McpTool
