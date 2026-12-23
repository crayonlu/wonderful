package wfmcp_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
)

// httpFake is a Streamable HTTP MCP server for the 0603 tests.
type httpFake struct {
	srv   *httptest.Server
	tools json.RawMessage
	mu    sync.Mutex
	seen  int
	last  []byte
	resp  []byte
}

func newHTTPFake(tools json.RawMessage) *httpFake {
	h := &httpFake{tools: tools}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	return h
}

func (h *httpFake) URL() string   { return h.srv.URL }
func (h *httpFake) Close()        { h.srv.Close() }
func (h *httpFake) sessions() int { h.mu.Lock(); defer h.mu.Unlock(); return h.seen }

func (h *httpFake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		ID     *int64         `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	h.last = append([]byte(nil), body...)
	h.mu.Unlock()
	if r.Header.Get("Mcp-Session-Id") != "" {
		h.mu.Lock()
		h.seen++
		h.mu.Unlock()
	}
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{"jsonrpc": "2.0", "id": *req.ID}
	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "sess-1")
		resp["result"] = json.RawMessage(initOK)
	case "tools/list":
		resp["result"] = h.tools
	case "tools/call":
		args, _ := req.Params["arguments"].(map[string]any)
		text, _ := args["text"].(string)
		resp["result"] = map[string]any{
			"content": []any{map[string]any{"type": "text", "text": "echo:" + text}},
		}
	default:
		resp["error"] = map[string]any{"code": -32601, "message": "unknown method"}
	}
	b, _ := json.Marshal(resp)
	h.mu.Lock()
	h.resp = append([]byte(nil), b...)
	h.mu.Unlock()
	_, _ = w.Write(b)
}
