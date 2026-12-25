package wfmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// AC-03: a 401 triggers exactly one token refresh, not an auth avalanche.
func TestAuth401RefreshOnce(t *testing.T) {
	var listAttempts atomic.Int32
	authCalls := new(atomic.Int32)
	var mu sync.Mutex
	var headers []string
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
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + fmt.Sprint(*req.ID) + `,"result":` + initOK + `}`))
		case "tools/list":
			mu.Lock()
			headers = append(headers, r.Header.Get("Authorization"))
			mu.Unlock()
			if listAttempts.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + fmt.Sprint(*req.ID) + `,"result":` + string(toolsPayload("echo")) + `}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer srv.Close()

	server, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "auth", Kind: wfmcp.KindHttp, URL: srv.URL,
		Auth: func(context.Context) (string, error) {
			n := authCalls.Add(1)
			return "token-" + string(rune('0'+n)), nil
		},
	}, shortConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if _, err := server.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	tools, err := server.ListTools(context.Background())
	if err != nil {
		t.Fatalf("list after refresh: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("tools = %d", len(tools))
	}
	if got := listAttempts.Load(); got != 2 {
		t.Fatalf("tools/list attempts = %d, want 2 (401 then retry)", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(headers) != 2 || headers[0] == headers[1] {
		t.Fatalf("tools/list auth headers = %v; the retry must use a refreshed token", headers)
	}
}
