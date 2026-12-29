package app_test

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
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/view"
)

var (
	realBinOnce sync.Once
	realBinDir  string
	realBinPath string
	realBinErr  error
)

// TestMain removes the shared compiled wf-server binary once the test binary ends.
func TestMain(m *testing.M) {
	code := m.Run()
	if realBinDir != "" {
		_ = os.RemoveAll(realBinDir)
	}
	os.Exit(code)
}

// realServerBinary compiles wf-server once per test binary without importing
// root or server packages from the tui module (0804 boundary).
func realServerBinary(t *testing.T) string {
	t.Helper()
	realBinOnce.Do(func() {
		repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
		if err != nil {
			realBinErr = err
			return
		}
		dir, err := os.MkdirTemp("/tmp", "wfrealbin")
		if err != nil {
			realBinErr = err
			return
		}
		realBinDir = dir
		realBinPath = filepath.Join(dir, "wf-server")
		build := exec.Command("go", "build", "-o", realBinPath, "./cmd/wf-server")
		build.Dir = filepath.Join(repoRoot, "server")
		if out, err := build.CombinedOutput(); err != nil {
			realBinErr = fmt.Errorf("build wf-server: %v\n%s", err, out)
		}
	})
	if realBinErr != nil {
		t.Fatal(realBinErr)
	}
	return realBinPath
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startFakeModelSSE wraps a scripted upstream handler with a GET .../models
// route so zero-config gateway discovery (0861) never consumes a scripted chat
// response or hit counter.
func startFakeModelSSE(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && (r.URL.Path == "/models" || r.URL.Path == "/v1/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"object":"list","data":[]}`)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// realServerEnv isolates HOME and clears competing vendor env vars so only
// OPENAI_API_KEY / OPENAI_BASE_URL drive zero-config discovery (0839).
func realServerEnv(home, baseURL string) []string {
	blocked := map[string]bool{
		"ANTHROPIC_API_KEY": true, "ANTHROPIC_BASE_URL": true,
		"DEEPSEEK_API_KEY": true, "DEEPSEEK_BASE_URL": true,
		"GEMINI_API_KEY": true, "GOOGLE_API_KEY": true, "GOOGLE_BASE_URL": true,
		"OPENROUTER_API_KEY": true, "XAI_API_KEY": true, "OLLAMA_HOST": true,
		"WF_MODEL": true, "WF_NO_AUTODISCOVER": true, "WF_CONFIG": true,
		"WF_SERVER_SOCKET": true, "WF_SESSION_DIR": true, "WF_SERVER_TOKEN": true,
	}
	out := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if blocked[key] {
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"HOME="+home,
		"OPENAI_API_KEY=e2e-test-key",
		"OPENAI_BASE_URL="+baseURL,
		"WF_CREDENTIALS_PATH="+filepath.Join(home, "credentials.toml"),
		"WF_USAGE_LEDGER="+filepath.Join(home, "usage.sqlite"),
		"WF_ASK_HEADLESS_POLICY=no_response",
		"WF_HOOKS_CONFIG=",
	)
}

type realServerProc struct {
	sock string
	ws   string
	logs *lockedBuffer
}

// startRealServer launches a real wf-server with zero config.toml, using only
// environment-based provider discovery, and kills it in t.Cleanup.
func startRealServer(t *testing.T, baseURL string) *realServerProc {
	t.Helper()
	return startRealServerWithConfig(t, baseURL, "")
}

// startRealServerWithConfig launches a real wf-server with an optional explicit
// config.toml written into the isolated workspace (0846).
func startRealServerWithConfig(t *testing.T, baseURL, configTOML string) *realServerProc {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wfe2e")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	home := filepath.Join(dir, "home")
	ws := filepath.Join(dir, "ws")
	for _, p := range []string{sessions, home, ws} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--socket", sock, "--session-dir", sessions, "--binary-version", "0.1.0"}
	if configTOML != "" {
		cfgPath := filepath.Join(ws, "config.toml")
		if err := os.WriteFile(cfgPath, []byte(configTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--config", cfgPath)
	}
	logs := &lockedBuffer{}
	cmd := exec.Command(realServerBinary(t), args...)
	cmd.Env = realServerEnv(home, baseURL)
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start wf-server: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
		_ = os.RemoveAll(dir)
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(dir, "auth-token")); err == nil && len(strings.TrimSpace(string(b))) > 0 {
			return &realServerProc{sock: sock, ws: ws, logs: logs}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("wf-server never published auth-token:\n%s", logs.String())
	return nil
}

// realTUI drives a real app.Model connected over a real Unix socket to a real
// wf-server, pumping transport status/inbound events on one goroutine and
// applying all model updates from the test goroutine.
type realTUI struct {
	t       *testing.T
	m       *app.Model
	status  chan client.StatusEvent
	inbound chan client.Inbound
	async   chan tea.Msg
	done    chan struct{}
}

func newRealTUI(t *testing.T, proc *realServerProc) *realTUI {
	t.Helper()
	t.Setenv("WF_TUI_CONFIG", "")
	m := app.New(app.Config{
		SocketPath: proc.sock, Cwd: proc.ws,
		Size: view.Size{Width: 120, Height: 40},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.Transport().WaitReady(ctx); err != nil {
		_ = m.Close()
		t.Fatalf("TUI transport not ready: %v\n%s", err, proc.logs.String())
	}
	h := &realTUI{
		t: t, m: m, status: make(chan client.StatusEvent, 64),
		inbound: make(chan client.Inbound, 512), async: make(chan tea.Msg, 16),
		done: make(chan struct{}),
	}
	go func() {
		for {
			select {
			case <-h.done:
				return
			case in, ok := <-m.Transport().Inbound():
				if !ok {
					return
				}
				select {
				case h.inbound <- in:
				case <-h.done:
					return
				}
			case ev, ok := <-m.Transport().Status():
				if !ok {
					return
				}
				select {
				case h.status <- ev:
				case <-h.done:
					return
				}
			}
		}
	}()
	t.Cleanup(func() { close(h.done) })
	t.Cleanup(func() { _ = m.Close() })
	h.runAsync(m.ApplyStatus(client.StatusEvent{
		State: client.ConnReady, Generation: m.Transport().Generation(),
	}))
	h.drain()
	return h
}

// runAsync executes one tea.Cmd on the model-owning goroutine when it returns
// promptly, and offloads long-running protocol calls (notably session/prompt,
// which blocks until the turn finishes) so the test can keep driving modals.
func (h *realTUI) runAsync(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		h.applyMsg(msg)
	case <-time.After(50 * time.Millisecond):
		go func() { h.async <- <-done }()
	}
}

func (h *realTUI) applyMsg(msg tea.Msg) {
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			h.runAsync(c)
		}
		return
	}
	_, next := h.m.Update(msg)
	h.runAsync(next)
}

func (h *realTUI) applyEvent() bool {
	select {
	case ev := <-h.status:
		h.runAsync(h.m.ApplyStatus(ev))
		return true
	case in := <-h.inbound:
		h.runAsync(h.m.ApplyInbound(in))
		return true
	case msg := <-h.async:
		h.applyMsg(msg)
		return true
	default:
		return false
	}
}

func (h *realTUI) drain() {
	for h.applyEvent() {
	}
}

func (h *realTUI) waitFor(cond func() bool, desc string) {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		h.drain()
		if cond() {
			return
		}
		select {
		case ev := <-h.status:
			h.runAsync(h.m.ApplyStatus(ev))
		case in := <-h.inbound:
			h.runAsync(h.m.ApplyInbound(in))
		case msg := <-h.async:
			h.applyMsg(msg)
		case <-time.After(10 * time.Millisecond):
		}
	}
	h.t.Fatalf("timeout waiting for %s\nscreen:\n%s", desc, h.screen())
}

func (h *realTUI) key(s string) {
	h.runAsync(h.m.ApplyKey(keyMsg(s)))
	h.drain()
}

func (h *realTUI) runes(s string) {
	for _, r := range s {
		h.runAsync(h.m.ApplyKey(tea.KeyPressMsg{Code: r, Text: string(r)}))
	}
	h.drain()
}

func (h *realTUI) screen() string { return ansi.Strip(h.m.View().Content) }

func (h *realTUI) rosterEntry(sid string) (reducer.RosterRow, bool) {
	return h.m.State().Roster[sid], h.m.State().Roster[sid].SessionID != ""
}

// SSE fixtures below speak OpenAI chat-completions streaming without importing
// internal/wftestkit (0804 module boundary).
func openAISSEChunk(delta string, finish any) string {
	body := map[string]any{
		"id": "c1", "object": "chat.completion.chunk", "created": 1, "model": "gpt-4o",
		"choices": []any{map[string]any{
			"index": 0, "delta": json.RawMessage(delta), "finish_reason": finish,
		}},
	}
	b, _ := json.Marshal(body)
	return "data: " + string(b) + "\n\n"
}

func sseOpenAIText(text string) string {
	delta, _ := json.Marshal(map[string]any{"content": text})
	return openAISSEChunk(string(delta), nil) + openAISSEChunk(`{}`, "stop") + "data: [DONE]\n\n"
}

func sseOpenAIToolCall(id, name, args string) string {
	mid := len(args) / 2
	head, tail := args[:mid], args[mid:]
	d1, _ := json.Marshal(map[string]any{"tool_calls": []any{map[string]any{
		"index": 0, "id": id, "type": "function",
		"function": map[string]any{"name": name, "arguments": head},
	}}})
	d2, _ := json.Marshal(map[string]any{"tool_calls": []any{map[string]any{
		"index": 0, "function": map[string]any{"arguments": tail},
	}}})
	return openAISSEChunk(string(d1), nil) + openAISSEChunk(string(d2), nil) +
		openAISSEChunk(`{}`, "tool_calls") + "data: [DONE]\n\n"
}
