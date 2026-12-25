package wfmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

func nodeAvailable(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
}

// strictMcpJS is a spec-compliant stdio MCP server:
// - responds to initialize with protocolVersion/serverInfo;
// - never replies to notifications/* (even if a buggy client attaches an id);
// - emits a server notification (notifications/message) before tool results;
// - supports concurrent tools/call with a small random-order delay.
const strictMcpJS = `
const readline = require('readline');
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let msg;
  try { msg = JSON.parse(line); } catch { process.exit(2); }
  if (msg.method && msg.method.startsWith('notifications/')) return; // no id: never respond
  if (!msg.id && msg.id !== 0) return;
  if (msg.method === 'initialize') {
    process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result: {
      protocolVersion: '2024-11-05', serverInfo: { name: 'strict-stdio', version: '1.0.0' }, capabilities: { tools: {} }
    } }) + '\n');
  } else if (msg.method === 'tools/list') {
    process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result: { tools: [
      { name: 'echo', description: 'echo input', inputSchema: { type: 'object', properties: { text: { type: 'string' } } } }
    ] } }) + '\n');
  } else if (msg.method === 'tools/call') {
    const text = (msg.params && msg.params.arguments && msg.params.arguments.text) || '';
    const delay = (msg.params.arguments.delay || 0);
    setTimeout(() => {
      // Interleave an unrelated server notification before the response.
      process.stdout.write(JSON.stringify({ jsonrpc: '2.0', method: 'notifications/message', params: { level: 'info', data: 'tick' } }) + '\n');
      process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result: { content: [{ type: 'text', text: 'echo:' + text }], isError: false } }) + '\n');
    }, delay);
  } else {
    process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, error: { code: -32601, message: 'method not found' } }) + '\n');
  }
});
`

func writeMcpServer(t *testing.T, js string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "server.cjs")
	if err := os.WriteFile(p, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func echoToolID(t *testing.T, srv *wfmcp.Server) wfcore.McpToolID {
	t.Helper()
	tools, err := srv.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].OriginalName != "echo" {
		t.Fatalf("tools = %+v", tools)
	}
	return tools[0].ID
}

// A strict MCP server never answers notifications/initialized; handshake must
// not block on it.
func TestStdioHandshakeDoesNotBlockOnInitializedNotification(t *testing.T) {
	nodeAvailable(t)
	srv, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "strict", Kind: wfmcp.KindStdio, Command: "node", Args: []string{writeMcpServer(t, strictMcpJS)},
	}, wfmcp.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := srv.Connect(ctx); err != nil {
		t.Fatalf("Connect blocked or failed on strict MCP server: %v", err)
	}
	id := echoToolID(t, srv)
	res, err := srv.Call(ctx, id, json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "echo:hi") {
		t.Fatalf("content = %q", res.Content)
	}
}

// Concurrent stdio calls with interleaved notifications must all get their own
// response (reader pump or serialized IO), with no race or lost response.
func TestStdioConcurrentCallsWithInterleavedNotifications(t *testing.T) {
	nodeAvailable(t)
	cfg := wfmcp.DefaultConfig()
	cfg.StdioConcurrency = 6
	srv, err := wfmcp.NewServer(wfmcp.Spec{
		Name: "conc", Kind: wfmcp.KindStdio, Command: "node", Args: []string{writeMcpServer(t, strictMcpJS)},
	}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := srv.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	id := echoToolID(t, srv)

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			want := fmt.Sprintf("echo:m%d", i)
			delay := (11 - i%12) * 15
			res, err := srv.Call(ctx, id, json.RawMessage(fmt.Sprintf(`{"text":"m%d","delay":%d}`, i, delay)))
			if err != nil {
				errs <- err
				return
			}
			if res.Content != want {
				errs <- fmt.Errorf("call %d got %q, want %q", i, res.Content, want)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// Streamable HTTP: request ids must be distinct and matched in responses;
// SSE bodies with progress notifications before the result must select the
// matching id's response rather than blindly taking the last data line.
func TestHttpConnUsesUniqueIDsAndMatchesSSEResponse(t *testing.T) {
	var maxIDSeen atomic.Int64
	var count atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "notifications/initialized" || strings.HasPrefix(req.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		count.Add(1)
		if idf, ok := req.ID.(float64); ok {
			for {
				old := maxIDSeen.Load()
				if int64(idf) <= old || maxIDSeen.CompareAndSwap(old, int64(idf)) {
					break
				}
			}
		}
		// Respond over SSE: progress notification with no id, then the result.
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Mcp-Session-Id", "sess-1")
		progress := `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":0.5}}` + "\n\n"
		resultBody := fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":`, req.ID)
		switch req.Method {
		case "initialize":
			resultBody += `{"protocolVersion":"2024-11-05","serverInfo":{"name":"http-mcp","version":"1"},"capabilities":{"tools":{}}}}`
		case "tools/list":
			resultBody += `{"tools":[{"name":"echo","description":"d","inputSchema":{"type":"object"}}]}}`
		default:
			resultBody += `{"content":[{"type":"text","text":"http-echo"}]}}`
		}
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", progress)
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", resultBody)
	}))
	defer s.Close()

	srv, err := wfmcp.NewServer(wfmcp.Spec{Name: "http", Kind: wfmcp.KindHttp, URL: s.URL}, wfmcp.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := srv.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	id := echoToolID(t, srv)
	res, err := srv.Call(ctx, id, json.RawMessage(`{"text":"x"}`))
	if err != nil {
		t.Fatalf("Call failed on SSE progress + result body: %v", err)
	}
	if !strings.Contains(res.Content, "http-echo") {
		t.Fatalf("content = %q", res.Content)
	}
	if maxIDSeen.Load() < 3 {
		t.Fatalf("request ids were not unique (max id %d over %d calls)", maxIDSeen.Load(), count.Load())
	}
}
