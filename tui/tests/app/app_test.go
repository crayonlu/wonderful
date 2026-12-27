package app_test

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
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
)

type step struct {
	body string
}

type fakeModel struct {
	mu    sync.Mutex
	steps []step
	hits  int
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	f.mu.Lock()
	idx := f.hits
	f.hits++
	if idx >= len(f.steps) {
		idx = len(f.steps) - 1
	}
	var st step
	if len(f.steps) > 0 {
		st = f.steps[idx]
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	for _, part := range strings.SplitAfter(st.body, "\n\n") {
		if part == "" {
			continue
		}
		_, _ = io.WriteString(w, part)
		if fl != nil {
			fl.Flush()
		}
	}
}

func chunk(delta, finish string) string {
	return "data: " + `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,` + delta + `,"finish_reason":` + finish + `}]}` + "\n\n"
}

func sseText(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(chunk(`"delta":{"content":`+strconv.Quote(p)+`}`, "null"))
	}
	b.WriteString(chunk(`"delta":{}`, `"stop"`))
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

var (
	binOnce sync.Once
	binPath string
	binErr  error
)

func serverBinary(t *testing.T) string {
	t.Helper()
	binOnce.Do(func() {
		dir, err := os.MkdirTemp("/tmp", "wfappbin")
		if err != nil {
			binErr = err
			return
		}
		out := filepath.Join(dir, "wf-server")
		cmd := exec.Command("go", "build", "-o", out, "./cmd/wf-server")
		cmd.Dir = filepath.Join("..", "..", "..", "server")
		if b, err := cmd.CombinedOutput(); err != nil {
			binErr = fmt.Errorf("build wf-server: %v\n%s", err, b)
			return
		}
		binPath = out
	})
	if binErr != nil {
		t.Fatal(binErr)
	}
	return binPath
}

type srv struct {
	dir  string
	sock string
}

func startServer(t *testing.T, modelURL string) *srv {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wfapp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(serverBinary(t), "--socket", filepath.Join(dir, "s.sock"),
		"--session-dir", filepath.Join(dir, "sessions"), "--config", cfg, "--binary-version", "0.1.0")
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"WF_FAKE_KEY=test-key",
		"WF_CREDENTIALS_PATH="+filepath.Join(home, "credentials.toml"),
		"WF_USAGE_LEDGER="+filepath.Join(home, "usage.sqlite"),
		"WF_ASK_HEADLESS_POLICY=no_response",
		"WF_HOOKS_CONFIG=",
	)
	var logBuf strings.Builder
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start wf-server: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	s := &srv{dir: dir, sock: filepath.Join(dir, "s.sock")}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(dir, "auth-token")); err == nil && len(b) > 0 {
			return s
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server not ready: %s", logBuf.String())
	return nil
}

func (s *srv) token(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, "auth-token"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func dial(t *testing.T, s *srv) *client.Transport {
	t.Helper()
	tr := client.New(client.Config{SocketPath: s.sock, Token: s.token(t)})
	t.Cleanup(func() { tr.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestAppDashboardSessionPromptRoundTrip(t *testing.T) {
	fm := &fakeModel{steps: []step{{body: sseText("pong")}}}
	sse := httptest.NewServer(fm)
	defer sse.Close()
	s := startServer(t, sse.URL)

	ws, err := os.MkdirTemp("/tmp", "wfappws")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(ws)
	tr := dial(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := tr.Call(ctx, "session/new", map[string]any{"cwd": ws}, &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new: %v", err)
	}

	a, err := app.New(app.Config{SocketPath: s.sock, Token: s.token(t)})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer a.Close()
	a.Resize(100, 30)

	// The dashboard shows the externally-created session.
	waitFrame(t, a, created.SessionID, 10*time.Second)

	// Select it and open the session view.
	a.HandleKey("down", 0)
	a.HandleKey("enter", 0)
	waitFrame(t, a, "esc dashboard", 10*time.Second)

	// Type and submit a prompt; the fake model answers "pong".
	t.Logf("session child=%v", a.SessionIsChild(created.SessionID))
	for _, r := range "hi" {
		a.HandleKey("", r)
	}
	a.HandleKey("enter", 0)
	waitFrame(t, a, "pong", 20*time.Second)
}

func waitFrame(t *testing.T, a *app.App, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		a.Drain()
		if strings.Contains(a.Frame(), substr) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("frame never contained %q:\n%s", substr, a.Frame())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var _ = json.Marshal
