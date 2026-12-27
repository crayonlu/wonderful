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

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/view"
)

type step struct{ body string }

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

// prepareSpawnEnv isolates HOME, config and sessions so an on-demand spawned
// wf-server never touches the developer's real state.
func prepareSpawnEnv(t *testing.T, modelURL string) string {
	t.Helper()
	// Unix socket paths are limited to ~104 bytes on macOS; keep the temp dir
	// short (t.TempDir embeds the full test name and can exceed the limit).
	dir, err := os.MkdirTemp("/tmp", "wfasp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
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
	t.Setenv("HOME", home)
	t.Setenv("WF_CONFIG", cfg)
	t.Setenv("WF_SESSION_DIR", filepath.Join(dir, "sessions"))
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(home, "credentials.toml"))
	t.Setenv("WF_USAGE_LEDGER", filepath.Join(home, "usage.sqlite"))
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	t.Setenv("WF_HOOKS_CONFIG", "")
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("WF_SERVER_TOKEN", "")
	return filepath.Join(dir, "s.sock")
}

// killSpawnedServer reads server.json (written by wf-server on Listen) and
// terminates the detached process started by ConnectOrSpawn.
func killSpawnedServer(t *testing.T, sock string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(sock), "server.json"))
	if err != nil {
		return
	}
	var info struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(b, &info); err == nil && info.PID > 0 {
		_ = exec.Command("kill", "-TERM", strconv.Itoa(info.PID)).Run()
	}
}

func dialReal(t *testing.T, sock, token string) *client.Transport {
	t.Helper()
	tr := client.New(client.Config{SocketPath: sock, Token: token})
	t.Cleanup(func() { _ = tr.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	return tr
}

func screen(m *app.Model) string { return ansi.Strip(m.View().Content) }

func waitScreen(t *testing.T, m *app.Model, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		// Drive both status and inbound notifications from the live transport.
		select {
		case ev, ok := <-m.Transport().Status():
			if ok {
				m.RunCmd(m.ApplyStatus(ev))
			}
		default:
		}
		for {
			select {
			case in, ok := <-m.Transport().Inbound():
				if !ok {
					goto done
				}
				m.RunCmd(m.ApplyInbound(in))
			default:
				goto done
			}
		}
	done:
		if strings.Contains(screen(m), substr) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen never contained %q:\n%s", substr, screen(m))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAppDashboardSessionPromptRoundTrip(t *testing.T) {
	fm := &fakeModel{steps: []step{{body: sseText("pong")}}}
	sse := httptest.NewServer(fm)
	defer sse.Close()
	sock := prepareSpawnEnv(t, sse.URL)
	bin := serverBinary(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sock, tok, err := app.ConnectOrSpawn(ctx, sock, bin)
	if err != nil {
		t.Fatalf("ConnectOrSpawn: %v", err)
	}
	t.Cleanup(func() { killSpawnedServer(t, sock) })

	ws := t.TempDir()
	tr := dialReal(t, sock, tok)
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := tr.Call(ctx, "session/new", map[string]any{"cwd": ws}, &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new: %v", err)
	}

	m := app.New(app.Config{SocketPath: sock, Token: tok, Size: view.Size{Width: 100, Height: 30}})
	defer m.Close()
	waitScreen(t, m, created.SessionID, 10*time.Second)

	// Enter on the dashboard opens the first entry, then type and submit.
	m.RunCmd(m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter}))
	waitScreen(t, m, "wonderful / "+created.SessionID, 10*time.Second)
	for _, r := range "hi" {
		m.RunCmd(m.ApplyKey(tea.KeyPressMsg{Text: string(r)}))
	}
	m.RunCmd(m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyEnter}))
	waitScreen(t, m, "pong", 20*time.Second)
}

func TestAppConnectOrSpawnRealServer(t *testing.T) {
	sock := prepareSpawnEnv(t, "")
	bin := serverBinary(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	gotSock, tok, err := app.ConnectOrSpawn(ctx, sock, bin)
	if err != nil {
		t.Fatalf("ConnectOrSpawn: %v", err)
	}
	t.Cleanup(func() { killSpawnedServer(t, gotSock) })
	if gotSock != sock || tok == "" {
		t.Fatalf("ConnectOrSpawn = (%q, %q), want sock %q and non-empty token", gotSock, tok, sock)
	}
	tr := dialReal(t, gotSock, tok)
	var out struct {
		Sessions []any `json:"sessions"`
	}
	if err := tr.Call(ctx, "session/list", map[string]any{}, &out); err != nil {
		t.Fatalf("session/list on spawned server: %v", err)
	}
	// Second call must dial the existing server and return the same token.
	sock2, tok2, err := app.ConnectOrSpawn(ctx, sock, bin)
	if err != nil {
		t.Fatalf("ConnectOrSpawn (existing): %v", err)
	}
	if sock2 != sock || tok2 != tok {
		t.Fatalf("existing server = (%q, %q), want (%q, %q)", sock2, tok2, sock, tok)
	}
}

func TestAppConnectOrSpawnNoBinary(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "none.sock")
	t.Setenv("WF_SERVER_BIN", "")
	t.Setenv("PATH", "")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, _, err := app.ConnectOrSpawn(ctx, sock, "")
	if err == nil {
		t.Fatal("ConnectOrSpawn succeeded without a wf-server binary")
	}
	if !strings.Contains(err.Error(), "WF0002") {
		t.Fatalf("error = %v, want WF0002", err)
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("ConnectOrSpawn hung for %v without a binary", time.Since(start))
	}
}

func TestAppConnectOrSpawnWiredIntoTransport(t *testing.T) {
	sock := prepareSpawnEnv(t, "")
	bin := serverBinary(t)
	m := app.New(app.Config{SocketPath: sock, ServerBin: bin, Size: view.Size{Width: 80, Height: 24}})
	defer m.Close()
	t.Cleanup(func() { killSpawnedServer(t, sock) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.Transport().WaitReady(ctx); err != nil {
		t.Fatalf("app.New did not auto-spawn wf-server: %v", err)
	}
}
