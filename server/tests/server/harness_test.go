package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/roster"
	"github.com/crayonlu/wonderful/server/store"
	"github.com/crayonlu/wonderful/server/transport"
)

func init() { wfcli.HeadlessRun = wfrun.Run }

// shortDir returns a short /tmp directory: macOS caps Unix socket paths at 104 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "wfsrv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func writeServerConfig(t *testing.T, baseURL, extra string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "wf.toml")
	body := `[plugins]
preset = "headless"
enable = ["approval.policy", "subagent.inproc"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = "` + baseURL + `"
model = "fake/model"
api_key_env = "WF_FAKE_KEY"

[approval]
mode = "yolo"
` + extra
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// sandbox isolates the whole process environment for one server instance.
func sandbox(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(dir, "credentials.toml"))
	t.Setenv("WF_USAGE_LEDGER", filepath.Join(dir, "usage.sqlite"))
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	t.Setenv("WF_HOOKS_CONFIG", "")
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
}

type harness struct {
	t        *testing.T
	srv      *app.Server
	ln       *transport.Listener
	ts       *transport.Server
	token    string
	socket   string
	sessions string
	store    *store.Store
	cfg      string
	cancel   context.CancelFunc
	mu       sync.Mutex
	conns    []*transport.Conn
}

// newHarness starts a real server over a real Unix socket with an isolated
// session dir and dashboard store.
func newHarness(t *testing.T, p *wftestkit.FakeProvider, opts app.Options) *harness {
	t.Helper()
	sandbox(t)
	dir := shortDir(t)
	socket := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	ws, err := store.Open(filepath.Join(dir, "dashboard.db"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := ""
	if p != nil {
		cfg = writeServerConfig(t, p.BaseURL(), "")
	}
	opts.SessionDir = sessions
	opts.ConfigPath = cfg
	opts.DefaultModel = "fake/model"
	opts.BinaryVersion = "0.1.0"
	opts.Store = ws
	if opts.InteractionTimeout == 0 {
		opts.InteractionTimeout = 5 * time.Second
	}
	opts.DrainTimeout = 2 * time.Second
	srv, err := app.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := transport.Listen(socket, "0.1.0", "harness-token")
	if err != nil {
		t.Fatal(err)
	}
	ts := transport.NewServer(ln, srv.Handle)
	ts.OnConnOpen = srv.HandleConnOpen
	ts.OnConnClose = srv.HandleConnClose
	ctx, cancel := context.WithCancel(context.Background())
	go ts.Serve(ctx)
	h := &harness{t: t, srv: srv, ln: ln, ts: ts, token: "harness-token",
		socket: socket, sessions: sessions, store: ws, cfg: cfg, cancel: cancel}
	t.Cleanup(func() {
		cancel()
		ts.Close()
		ts.Wait()
		_ = ws.Close()
	})
	return h
}

type client struct {
	t       *testing.T
	conn    *transport.Conn
	mu      sync.Mutex
	notes   []map[string]any
	waiters []*noteWaiter
	revs    []json.RawMessage
}

type noteWaiter struct {
	pred func(map[string]any) bool
	ch   chan map[string]any
}

func (h *harness) dial(caps map[string]any) *client {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := transport.Dial(ctx, h.socket, h.token, caps)
	if err != nil {
		h.t.Fatal(err)
	}
	cl := &client{t: h.t, conn: c}
	c.OnNotification(func(_ *transport.Conn, m proto.Message) {
		cl.push(m)
	})
	h.mu.Lock()
	h.conns = append(h.conns, c)
	h.mu.Unlock()
	h.t.Cleanup(func() { c.Close() })
	return cl
}

func (c *client) push(m proto.Message) {
	var params map[string]any
	_ = json.Unmarshal(m.Params, &params)
	entry := map[string]any{"method": m.Method, "params": params}
	c.mu.Lock()
	c.notes = append(c.notes, entry)
	waiters := append([]*noteWaiter(nil), c.waiters...)
	c.mu.Unlock()
	for _, w := range waiters {
		if w.pred(entry) {
			select {
			case w.ch <- entry:
			default:
			}
		}
	}
}

// waitFor blocks until a notification matching pred arrives (or timeout).
func (c *client) waitFor(timeout time.Duration, pred func(map[string]any) bool) map[string]any {
	c.mu.Lock()
	for _, n := range c.notes {
		if pred(n) {
			c.mu.Unlock()
			return n
		}
	}
	w := &noteWaiter{pred: pred, ch: make(chan map[string]any, 1)}
	c.waiters = append(c.waiters, w)
	c.mu.Unlock()
	select {
	case n := <-w.ch:
		return n
	case <-time.After(timeout):
		c.t.Logf("timeout waiting for notification; seen=%d", len(c.all()))
		return nil
	}
}

func (c *client) all() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.notes...)
}

func (c *client) count(pred func(map[string]any) bool) int {
	n := 0
	for _, e := range c.all() {
		if pred(e) {
			n++
		}
	}
	return n
}

func (c *client) call(method string, params any) (json.RawMessage, *proto.Error) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, perr, err := c.conn.Call(ctx, method, params)
	if err != nil {
		c.t.Fatalf("%s transport error: %v", method, err)
	}
	return res, perr
}

func (c *client) mustCall(method string, params any) json.RawMessage {
	c.t.Helper()
	res, perr := c.call(method, params)
	if perr != nil {
		c.t.Fatalf("%s returned error %+v", method, perr)
	}
	return res
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

// subagentUpdate reports whether a notification is a subagent_update session/update.
func subagentUpdate(n map[string]any) bool {
	if n["method"] != "session/update" {
		return false
	}
	p, _ := n["params"].(map[string]any)
	upd, _ := p["update"].(map[string]any)
	return upd != nil && upd["sessionUpdate"] == "subagent_update"
}

// textOf extracts the text carried by an agent_message_chunk notification.
func textOf(n map[string]any) string {
	p, _ := n["params"].(map[string]any)
	upd, _ := p["update"].(map[string]any)
	c, _ := upd["content"].(map[string]any)
	s, _ := c["text"].(string)
	return s
}

func agentChunk(n map[string]any) bool {
	if n["method"] != "session/update" {
		return false
	}
	p, _ := n["params"].(map[string]any)
	upd, _ := p["update"].(map[string]any)
	if upd == nil || upd["sessionUpdate"] != "agent_message_chunk" {
		return false
	}
	meta, _ := p["_meta"].(map[string]any)
	replay, _ := meta["com.wonderful/isReplay"].(bool)
	return !replay
}

func replayChunk(n map[string]any) bool {
	if n["method"] != "session/update" {
		return false
	}
	p, _ := n["params"].(map[string]any)
	meta, _ := p["_meta"].(map[string]any)
	replay, _ := meta["com.wonderful/isReplay"].(bool)
	return replay
}

func rosterChanged(n map[string]any) bool { return n["method"] == "_com.wonderful/roster/changed" }

func interactionRequested(n map[string]any) bool {
	return n["method"] == "_com.wonderful/interaction/requested"
}

func findRosterEntry(t *testing.T, srv *app.Server, id string) (roster.RosterEntry, bool) {
	t.Helper()
	for _, e := range srv.Roster() {
		if e.SessionID == id {
			return e, true
		}
	}
	return roster.RosterEntry{}, false
}

// newSession creates a session whose cwd is a fresh workspace.
func (h *harness) newSession(c *client, name string) string {
	h.t.Helper()
	ws := filepath.Join(h.sessions, "..", "ws-"+name)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		h.t.Fatal(err)
	}
	res := c.mustCall("session/new", map[string]any{"cwd": ws, "_meta": map[string]any{"title": name}})
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil || out.SessionID == "" {
		h.t.Fatalf("session/new response %s", res)
	}
	return out.SessionID
}

func promptText(s string) []map[string]any {
	return []map[string]any{{"type": "text", "text": s}}
}

// spawnViaDriver runs spawn_task then wait_task through the session's
// ToolInvoker seam — the same path a model takes when it calls the tools.
func (h *harness) spawnViaDriver(ctx context.Context, sid, prompt string) error {
	h.t.Helper()
	drv, ok := h.srv.Registry().Driver(sid)
	if !ok {
		return fmt.Errorf("spawnViaDriver: session %s has no driver", sid)
	}
	args, _ := json.Marshal(map[string]any{"prompt": prompt, "parent": sid})
	if err := h.srv.InvokeTool(ctx, drv, "spawn_task", args); err != nil {
		return err
	}
	ids := h.srv.SubagentIDs(sid)
	if len(ids) == 0 {
		return fmt.Errorf("spawnViaDriver: spawn_task produced no subagent announcement")
	}
	waitArgs, _ := json.Marshal(map[string]any{"ids": ids})
	return h.srv.InvokeTool(ctx, drv, "wait_task", waitArgs)
}

func mustAbs(t *testing.T) string {
	t.Helper()
	d, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(d, "\x00") {
		t.Fatal("bad path")
	}
	return d
}

var _ = fmt.Sprintf
