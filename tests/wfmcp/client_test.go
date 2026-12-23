package wfmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmcp"
)

// fakeConn is an in-memory transport implementing wfmcp.Conn.
type fakeConn struct {
	mu      sync.Mutex
	calls   []string
	handler func(method string, params any) (json.RawMessage, error)
}

func (f *fakeConn) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, method)
	f.mu.Unlock()
	return f.handler(method, params)
}

func (f *fakeConn) Close() error { return nil }

func (f *fakeConn) seen(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == method {
			n++
		}
	}
	return n
}

const initOK = `{"protocolVersion":"2024-11-05","serverInfo":{"name":"fake","version":"1"},"capabilities":{}}`

func toolsPayload(desc string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"tools": []any{map[string]any{
		"name":        "echo",
		"description": desc,
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	}}})
	return b
}

// AC-02: a failed handshake stops the call with WF6601 and tools/list is never
// sent.
func TestConformanceHandshakeBeforeList(t *testing.T) {
	conn := &fakeConn{handler: func(method string, _ any) (json.RawMessage, error) {
		if method == "initialize" {
			return nil, fmt.Errorf("mcp rpc -32000: unsupported protocol")
		}
		return nil, fmt.Errorf("unexpected %s", method)
	}}
	srv := wfmcp.NewServerWithConn(wfmcp.Spec{Name: "s", Kind: wfmcp.KindStdio, Command: "x"},
		wfmcp.DefaultConfig(), conn)
	_, err := srv.ListTools(context.Background())
	if wfcore.CodeOf(err) != wfcore.WF6601 {
		t.Fatalf("error = %v, want WF6601", err)
	}
	if n := conn.seen("tools/list"); n != 0 {
		t.Fatalf("tools/list was sent %d times before a handshake", n)
	}
	if n := conn.seen("initialize"); n != 1 {
		t.Fatalf("initialize ran %d times, want 1", n)
	}
}

// AC-02: stdio and http produce the same schema for the same server payload.
func TestConformanceStdioHttpSameToolSchema(t *testing.T) {
	handler := func(method string, _ any) (json.RawMessage, error) {
		switch method {
		case "initialize":
			return json.RawMessage(initOK), nil
		case "tools/list":
			return toolsPayload("echoes text"), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}
	stdio := wfmcp.NewServerWithConn(wfmcp.Spec{Name: "same", Kind: wfmcp.KindStdio, Command: "x"},
		wfmcp.DefaultConfig(), &fakeConn{handler: handler})
	httpSrv := wfmcp.NewServerWithConn(wfmcp.Spec{Name: "same", Kind: wfmcp.KindHttp, URL: "http://x"},
		wfmcp.DefaultConfig(), &fakeConn{handler: handler})

	a, err := stdio.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := httpSrv.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 1 || len(b) != 1 {
		t.Fatalf("tools = %d/%d", len(a), len(b))
	}
	if a[0].Name != b[0].Name || a[0].Description != b[0].Description ||
		string(a[0].InputSchema) != string(b[0].InputSchema) || a[0].ID != b[0].ID {
		t.Fatalf("schema differs:\n%+v\n%+v", a[0], b[0])
	}
}

// AC-04: long descriptions are capped before they reach the prompt.
func TestDescriptionCap(t *testing.T) {
	huge := make([]byte, 3000)
	for i := range huge {
		huge[i] = 'd'
	}
	conn := &fakeConn{handler: func(method string, _ any) (json.RawMessage, error) {
		switch method {
		case "initialize":
			return json.RawMessage(initOK), nil
		case "tools/list":
			return toolsPayload(string(huge)), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}}
	cfg := wfmcp.DefaultConfig()
	cfg.DescriptionMax = 100
	srv := wfmcp.NewServerWithConn(wfmcp.Spec{Name: "s", Kind: wfmcp.KindStdio, Command: "x"}, cfg, conn)
	tools, err := srv.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools[0].Description) > 102 {
		t.Fatalf("description length = %d", len(tools[0].Description))
	}
}

// AC-04: one server never runs more calls than its budget.
func TestScriptedPerServerConcurrency(t *testing.T) {
	var inFlight, maxSeen atomic.Int32
	conn := &fakeConn{handler: func(method string, _ any) (json.RawMessage, error) {
		switch method {
		case "initialize":
			return json.RawMessage(initOK), nil
		case "tools/list":
			return toolsPayload("echo"), nil
		default:
			n := inFlight.Add(1)
			for {
				m := maxSeen.Load()
				if n <= m || maxSeen.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(30 * time.Millisecond)
			inFlight.Add(-1)
			return json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`), nil
		}
	}}
	cfg := wfmcp.DefaultConfig()
	cfg.StdioConcurrency = 2
	srv := wfmcp.NewServerWithConn(wfmcp.Spec{Name: "s", Kind: wfmcp.KindStdio, Command: "x"}, cfg, conn)
	tools, err := srv.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := srv.Call(context.Background(), tools[0].ID, json.RawMessage(`{"text":"x"}`)); err != nil {
				t.Errorf("call: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := maxSeen.Load(); got > 2 {
		t.Fatalf("in-flight = %d, budget is 2", got)
	}
}

func BenchmarkToolInjection(b *testing.B) {
	payload := make([]any, 0, 100)
	for i := 0; i < 100; i++ {
		payload = append(payload, map[string]any{
			"name":        fmt.Sprintf("tool_%03d", i),
			"description": "a tool",
			"inputSchema": map[string]any{"type": "object"},
		})
	}
	raw, _ := json.Marshal(map[string]any{"tools": payload})
	conn := &fakeConn{handler: func(method string, _ any) (json.RawMessage, error) {
		switch method {
		case "initialize":
			return json.RawMessage(initOK), nil
		default:
			return raw, nil
		}
	}}
	srv := wfmcp.NewServerWithConn(wfmcp.Spec{Name: "bench", Kind: wfmcp.KindStdio, Command: "x"},
		wfmcp.DefaultConfig(), conn)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := srv.ListTools(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
