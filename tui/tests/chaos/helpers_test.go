package chaos_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
)

// ---- scripted fake model (OpenAI-compatible SSE) ----

type modelStep struct {
	body  string
	delay time.Duration
}

type fakeModel struct {
	mu     sync.Mutex
	steps  []modelStep
	hits   int
	bodies []string
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.hits++
	f.bodies = append(f.bodies, string(body))
	idx := f.hits - 1
	if idx >= len(f.steps) {
		idx = len(f.steps) - 1
	}
	var step modelStep
	if len(f.steps) > 0 {
		step = f.steps[idx]
	}
	f.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	for _, part := range strings.SplitAfter(step.body, "\n\n") {
		if part == "" {
			continue
		}
		if _, err := io.WriteString(w, part); err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
		if step.delay > 0 {
			time.Sleep(step.delay)
		}
	}
}

func (f *fakeModel) Hits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *fakeModel) LastBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) == 0 {
		return ""
	}
	return f.bodies[len(f.bodies)-1]
}

func chunk(delta, finish string) string {
	return "data: " + `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,` + delta + `,"finish_reason":` + finish + `}]}` + "\n\n"
}

func sseText(chunks ...string) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(chunk(`"delta":{"content":`+strconv.Quote(c)+`}`, "null"))
	}
	b.WriteString(chunk(`"delta":{}`, `"stop"`))
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func sseToolCall(id, name, args string) string {
	head, tail := args[:len(args)/2], args[len(args)/2:]
	var b strings.Builder
	b.WriteString("data: " + `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":` +
		strconv.Quote(id) + `,"type":"function","function":{"name":` + strconv.Quote(name) + `,"arguments":` + strconv.Quote(head) + `}}]},"finish_reason":null}]}` + "\n\n")
	b.WriteString("data: " + `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":` +
		strconv.Quote(tail) + `}}]},"finish_reason":null}]}` + "\n\n")
	b.WriteString(chunk(`"delta":{}`, `"tool_calls"`))
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// ---- wf-server process harness ----

var (
	serverBinOnce sync.Once
	serverBinPath string
	serverBinErr  error
)

func wfServerBinary(t *testing.T) string {
	t.Helper()
	serverBinOnce.Do(func() {
		dir, err := os.MkdirTemp("/tmp", "wfchaosbin")
		if err != nil {
			serverBinErr = err
			return
		}
		out := filepath.Join(dir, "wf-server")
		cmd := exec.Command("go", "build", "-o", out, "./cmd/wf-server")
		cmd.Dir = filepath.Join("..", "..", "..", "server")
		if b, err := cmd.CombinedOutput(); err != nil {
			serverBinErr = fmt.Errorf("build wf-server: %v\n%s", err, b)
			return
		}
		serverBinPath = out
	})
	if serverBinErr != nil {
		t.Fatal(serverBinErr)
	}
	return serverBinPath
}

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "wfchaos")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

type serverProc struct {
	t        *testing.T
	cmd      *exec.Cmd
	dir      string
	sock     string
	sessions string
	cfg      string
	log      strings.Builder
}

func writeConfig(t *testing.T, dir, modelURL string) string {
	t.Helper()
	cfg := filepath.Join(dir, "wf.toml")
	body := fmt.Sprintf(`[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = %q
model = "fake/model"
api_key_env = "WF_FAKE_KEY"

[approval]
mode = "yolo"
`, modelURL)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func startServer(t *testing.T, dir, cfg string) *serverProc {
	t.Helper()
	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	sp := &serverProc{t: t, dir: dir, sock: sock, sessions: sessions, cfg: cfg}
	sp.start()
	t.Cleanup(func() { sp.stop() })
	return sp
}

func (sp *serverProc) start() {
	// A previous incarnation may have left an auth token; never let the client
	// read the stale one before the new server rewrites it.
	_ = os.Remove(filepath.Join(sp.dir, "auth-token"))
	sp.cmd = exec.Command(wfServerBinary(sp.t), "--socket", sp.sock, "--session-dir", sp.sessions,
		"--config", sp.cfg, "--binary-version", "0.1.0")
	sp.cmd.Env = append(os.Environ(),
		"HOME="+filepath.Join(sp.dir, "home"),
		"WF_FAKE_KEY=test-key",
		"WF_CREDENTIALS_PATH="+filepath.Join(sp.dir, "home", "credentials.toml"),
		"WF_USAGE_LEDGER="+filepath.Join(sp.dir, "home", "usage.sqlite"),
		"WF_ASK_HEADLESS_POLICY=no_response",
		"WF_HOOKS_CONFIG=",
	)
	sp.cmd.Stdout = &sp.log
	sp.cmd.Stderr = &sp.log
	if err := sp.cmd.Start(); err != nil {
		sp.t.Fatalf("start wf-server: %v", err)
	}
}

func (sp *serverProc) stop() {
	if sp.cmd != nil && sp.cmd.Process != nil {
		_ = sp.cmd.Process.Kill()
		_, _ = sp.cmd.Process.Wait()
	}
}

func (sp *serverProc) pid() int {
	if sp.cmd == nil || sp.cmd.Process == nil {
		return 0
	}
	return sp.cmd.Process.Pid
}

func (sp *serverProc) token(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(sp.dir, "auth-token")); err == nil && len(b) > 0 {
			return strings.TrimSpace(string(b))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server never wrote auth-token: %s", sp.log.String())
	return ""
}

func (sp *serverProc) dial(t *testing.T) *client.Transport {
	t.Helper()
	tok := sp.token(t)
	tr := client.New(client.Config{SocketPath: sp.sock, Token: tok})
	t.Cleanup(func() { tr.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("client not ready: %v\n%s", err, sp.log.String())
	}
	return tr
}

func mustCall(t *testing.T, tr *client.Transport, method string, params, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := tr.Call(ctx, method, params, out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func shortWS(t *testing.T, prefix string) string {
	t.Helper()
	ws, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	return ws
}

func newSession(t *testing.T, tr *client.Transport, ws string) string {
	t.Helper()
	var out struct {
		SessionID string `json:"sessionId"`
	}
	mustCall(t, tr, "session/new", map[string]any{"cwd": ws}, &out)
	if out.SessionID == "" {
		t.Fatal("session/new returned no id")
	}
	return out.SessionID
}

func prompt(t *testing.T, tr *client.Transport, sid, text string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_ = tr.Call(ctx, "session/prompt", map[string]any{
		"sessionId": sid, "prompt": []map[string]any{{"type": "text", "text": text}},
	}, nil)
}

// waitRosterActivity polls _com.wonderful/roster/list until the session's
// activity matches want.
func waitRosterActivity(t *testing.T, tr *client.Transport, sid, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var out struct {
			Entries []struct {
				SessionID string `json:"sessionId"`
				Activity  string `json:"activity"`
			} `json:"entries"`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := tr.Call(ctx, "_com.wonderful/roster/list", nil, &out)
		cancel()
		if err == nil {
			for _, e := range out.Entries {
				if e.SessionID == sid && e.Activity == want {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s never reached activity %q", sid, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitInbound reads the client's inbound stream until pred matches.
func waitInbound(t *testing.T, tr *client.Transport, pred func(client.Inbound) bool, timeout time.Duration) client.Inbound {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case in, ok := <-tr.Inbound():
			if !ok {
				t.Fatal("inbound channel closed")
			}
			if pred(in) {
				return in
			}
		case <-deadline:
			t.Fatal("timed out waiting for inbound message")
		}
	}
}

func textFromUpdates(updates []json.RawMessage) string {
	var b strings.Builder
	for _, u := range updates {
		var m map[string]any
		if json.Unmarshal(u, &m) != nil {
			continue
		}
		upd, _ := m["update"].(map[string]any)
		if upd == nil || upd["sessionUpdate"] != "agent_message_chunk" {
			continue
		}
		c, _ := upd["content"].(map[string]any)
		if s, ok := c["text"].(string); ok {
			b.WriteString(s)
		}
	}
	return b.String()
}

func httptestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func syscallKill(pid int) error { return syscall.Kill(pid, 0) }
