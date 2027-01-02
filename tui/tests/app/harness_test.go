package app_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/view"
)

// rpcFailure lets a test handler emit a JSON-RPC error frame instead of a result.
type rpcFailure struct {
	Code    int              `json:"code"`
	Message string           `json:"message"`
	Data    client.ErrorData `json:"data,omitempty"`
}

type rpcCall struct {
	Method string
	Params map[string]any
}

// fakeRPC speaks the real wf.server.v1 length-prefixed JSON-RPC frame protocol
// so app.Model's JSON-RPC calls can be asserted end-to-end.
type fakeRPC struct {
	t        *testing.T
	ln       net.Listener
	mu       sync.Mutex
	calls    []rpcCall
	handler  map[string]func(map[string]any) any
	sessions []map[string]any
	roster   []map[string]any
	ops      []string
	skills   []map[string]any
}

func startFakeRPC(t *testing.T) *fakeRPC {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wfapp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRPC{
		t: t, ln: ln, handler: map[string]func(map[string]any) any{},
		ops: []string{"op.list", "context.compact", "context.status", "usage.get", "skill.list", "session.rename", "plan.enter"},
	}
	t.Cleanup(func() { _ = ln.Close() })
	go f.serve()
	return f
}

func (f *fakeRPC) sock() string { return f.ln.Addr().String() }

func (f *fakeRPC) serve() {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handleConn(conn)
	}
}

func (f *fakeRPC) handleConn(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	for {
		var hdr [4]byte
		if _, err := br.Read(hdr[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(hdr[:])
		buf := make([]byte, n)
		if _, err := br.Read(buf); err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if json.Unmarshal(buf, &msg) != nil {
			return
		}
		if len(msg.ID) == 0 {
			continue
		}
		f.mu.Lock()
		f.calls = append(f.calls, rpcCall{Method: msg.Method, Params: msg.Params})
		custom := f.handler[msg.Method]
		sessions := append([]map[string]any(nil), f.sessions...)
		roster := append([]map[string]any(nil), f.roster...)
		ops := append([]string(nil), f.ops...)
		skills := append([]map[string]any(nil), f.skills...)
		f.mu.Unlock()

		var result any
		switch {
		case custom != nil:
			result = custom(msg.Params)
		case msg.Method == "initialize":
			result = map[string]any{
				"protocolVersion": 1,
				"serverInfo":      map[string]any{"binaryVersion": "0.1.0", "pid": 1},
			}
		case msg.Method == "session/list":
			result = map[string]any{"sessions": sessions}
		case msg.Method == "_com.wonderful/roster/subscribe":
			result = map[string]any{"entries": roster}
		case msg.Method == "_com.wonderful/session/fork":
			result = map[string]any{"sessionId": "s-forked"}
		case msg.Method == "_com.wonderful/op/call":
			op, _ := msg.Params["op"].(string)
			switch op {
			case "op.list":
				list := make([]map[string]any, 0, len(ops))
				for _, id := range ops {
					list = append(list, map[string]any{"id": id})
				}
				result = map[string]any{"ok": true, "result": list}
			case "skill.list":
				result = map[string]any{"ok": true, "result": skills}
			default:
				result = map[string]any{"ok": true, "result": map[string]any{}}
			}
		default:
			result = map[string]any{}
		}
		var respBody any
		if fail, ok := result.(rpcFailure); ok {
			respBody = map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": fail}
		} else {
			respBody = map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result}
		}
		resp, _ := json.Marshal(respBody)
		var out [4]byte
		binary.BigEndian.PutUint32(out[:], uint32(len(resp)))
		if _, err := conn.Write(append(out[:], resp...)); err != nil {
			return
		}
	}
}

func (f *fakeRPC) callsOf(method string) []rpcCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rpcCall
	for _, c := range f.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeRPC) callCount(method string) int { return len(f.callsOf(method)) }

func (f *fakeRPC) opCalls(op string) []rpcCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []rpcCall
	for _, c := range f.calls {
		if c.Method == "_com.wonderful/op/call" {
			if name, _ := c.Params["op"].(string); name == op {
				out = append(out, c)
			}
		}
	}
	return out
}

func (f *fakeRPC) setHandler(method string, fn func(map[string]any) any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handler[method] = fn
}

type harness struct {
	t      *testing.T
	rpc    *fakeRPC
	m      *app.Model
	clock  time.Time
	cfgDir string
}

func newHarness(t *testing.T, configure func(*fakeRPC)) *harness {
	return newHarnessWithConfig(t, configure, nil)
}

func newHarnessWithConfig(t *testing.T, configure func(*fakeRPC), tune func(*app.Config)) *harness {
	t.Helper()
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "tui.toml")
	if err := os.WriteFile(cfgPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_TUI_CONFIG", cfgPath)
	t.Setenv("WF_TUI_DEBUG_LOG", "")
	rpc := startFakeRPC(t)
	if configure != nil {
		configure(rpc)
	}
	h := &harness{
		t: t, rpc: rpc, cfgDir: cfgDir,
		clock: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC),
	}
	h.m = app.New(h.config(tune))
	t.Cleanup(func() { _ = h.m.Close() })
	return h
}

func (h *harness) config(tune func(*app.Config)) app.Config {
	cfg := app.Config{
		SocketPath: h.rpc.sock(),
		Size:       view.Size{Width: 100, Height: 30},
		Clock:      func() time.Time { return h.clock },
	}
	if tune != nil {
		tune(&cfg)
	}
	return cfg
}

func (h *harness) rebuild() {
	h.t.Helper()
	_ = h.m.Close()
	h.m = app.New(h.config(nil))
	h.t.Cleanup(func() { _ = h.m.Close() })
}

func (h *harness) ready() {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.m.Transport().WaitReady(ctx); err != nil {
		h.t.Fatalf("transport handshake: %v", err)
	}
	h.m.RunCmd(h.m.ApplyStatus(client.StatusEvent{State: client.ConnReady, Generation: 1}))
}

func (h *harness) selectDashboardRow(title string) {
	h.t.Helper()
	for i := 0; i < 12; i++ {
		if strings.Contains(h.screen(), "▌ "+title) {
			return
		}
		h.key("down")
	}
	h.t.Fatalf("dashboard row %q never selected:\n%s", title, h.screen())
}

func (h *harness) key(s string) { h.m.RunCmd(h.m.ApplyKey(keyMsg(s))) }

func (h *harness) runes(s string) {
	for _, r := range s {
		h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Text: string(r)}))
	}
}

func (h *harness) notify(method string, params any) {
	h.t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		h.t.Fatal(err)
	}
	h.m.RunCmd(h.m.ApplyInbound(client.Inbound{
		Kind: client.InboundNotification, Method: method, Params: raw,
	}))
}

func (h *harness) screen() string {
	v := h.m.View()
	return ansi.Strip(v.Content)
}

func (h *harness) writeConfig(body string) {
	h.t.Helper()
	p := filepath.Join(h.cfgDir, "tui.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	default:
		if strings.HasPrefix(s, "ctrl+") && len([]rune(strings.TrimPrefix(s, "ctrl+"))) == 1 {
			r := []rune(strings.TrimPrefix(s, "ctrl+"))[0]
			return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl}
		}
		if len(s) == 1 {
			return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
		}
		return tea.KeyPressMsg{Text: s}
	}
}
