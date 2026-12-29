package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/pty"
)

const (
	ptyCols = 120
	ptyRows = 36
)

var (
	binOnce sync.Once
	binDir  string
	binErr  error
	srvBin  string
	tuiBin  string
)

// TestMain compiles the sibling wf-server and wf-tui binaries once so each
// individual test stays within its own timeout budget (issue 0857 §10).
func TestMain(m *testing.M) {
	binOnce.Do(func() {
		root, err := filepath.Abs(filepath.Join("..", "..", ".."))
		if err != nil {
			binErr = err
			return
		}
		dir, err := os.MkdirTemp("", "wfe2e-bin")
		if err != nil {
			binErr = err
			return
		}
		binDir = dir
		srvBin = filepath.Join(dir, "wf-server")
		tuiBin = filepath.Join(dir, "wf-tui")
		builds := []struct{ dir, out, pkg string }{
			{filepath.Join(root, "server"), srvBin, "./cmd/wf-server"},
			{filepath.Join(root, "tui"), tuiBin, "./cmd/wf-tui"},
		}
		for _, b := range builds {
			cmd := exec.Command("go", "build", "-o", b.out, b.pkg)
			cmd.Dir = b.dir
			if out, err := cmd.CombinedOutput(); err != nil {
				binErr = fmt.Errorf("build %s: %v\n%s", b.pkg, err, out)
				return
			}
		}
	})
	code := m.Run()
	if binDir != "" {
		_ = os.RemoveAll(binDir)
	}
	os.Exit(code)
}

func requireBinaries(t *testing.T) {
	t.Helper()
	if binErr != nil {
		t.Fatal(binErr)
	}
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

var blockedEnv = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL",
	"DEEPSEEK_API_KEY", "DEEPSEEK_BASE_URL",
	"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_BASE_URL",
	"OPENROUTER_API_KEY", "XAI_API_KEY", "OLLAMA_HOST",
	"OPENAI_API_KEY", "OPENAI_BASE_URL",
	"WF_MODEL", "WF_NO_AUTODISCOVER", "WF_CONFIG",
	"WF_SERVER_SOCKET", "WF_SESSION_DIR", "WF_SERVER_TOKEN",
	"WF_TUI_CONFIG", "WF_CREDENTIALS_PATH", "WF_USAGE_LEDGER",
	"WF_ASK_HEADLESS_POLICY", "WF_HOOKS_CONFIG",
}

// isolatedEnvMap strips host credentials and competing server vars so provider
// discovery is driven solely by our fake OpenAI base URL. pty.StartTuiPTY
// inherits os.Environ(), so blocked keys are explicitly overridden to "".
func isolatedEnvMap(home, baseURL string) map[string]string {
	// Real terminals render colour; clear inherited NO_COLOR/TERM=dumb so PTY
	// e2e exercises styled Markdown and themed overlays (issue 0862).
	env := map[string]string{
		"HOME": home, "TERM": "xterm-256color", "COLORTERM": "truecolor",
		"NO_COLOR": "", "WF_TUI_CONFIG": "",
	}
	for _, k := range blockedEnv {
		env[k] = ""
	}
	if baseURL != "" {
		env["OPENAI_API_KEY"] = "e2e-test-key"
		env["OPENAI_BASE_URL"] = baseURL
		env["WF_CREDENTIALS_PATH"] = filepath.Join(home, "credentials.toml")
		env["WF_USAGE_LEDGER"] = filepath.Join(home, "usage.sqlite")
		env["WF_ASK_HEADLESS_POLICY"] = "no_response"
		env["WF_HOOKS_CONFIG"] = ""
	}
	return env
}

func envSlice(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

type e2eServer struct {
	sock string
	ws   string
	home string
	logs *lockedBuffer
}

func startServer(t *testing.T, sseURL string) *e2eServer {
	t.Helper()
	return startServerWithEnv(t, func(home string) map[string]string {
		return isolatedEnvMap(home, sseURL)
	})
}

// startServerWithEnv launches wf-server with an explicit environment map
// computed from its temp home directory, allowing live gateway credentials to
// be injected without writing them to disk (issue 0862).
func startServerWithEnv(t *testing.T, envForHome func(home string) map[string]string) *e2eServer {
	t.Helper()
	requireBinaries(t)
	// macOS caps sun_path at 104 bytes; t.TempDir() paths are too long.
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
	logs := &lockedBuffer{}
	cmd := exec.Command(srvBin, "--socket", sock, "--session-dir", sessions, "--binary-version", "0.1.0")
	cmd.Env = envSlice(envForHome(home))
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
		if b, err := os.ReadFile(filepath.Join(dir, "auth-token")); err == nil && strings.TrimSpace(string(b)) != "" {
			return &e2eServer{sock: sock, ws: ws, home: home, logs: logs}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("wf-server never published auth-token:\n%s", logs.String())
	return nil
}

// startTUI launches wf-tui on a cols x rows PTY. Existing 0857 tests pass
// ptyCols/ptyRows (120x36) to keep their original viewport.
func startTUI(t *testing.T, cols, rows int, srv *e2eServer, extra ...string) pty.Session {
	t.Helper()
	requireBinaries(t)
	args := append([]string{"--socket", srv.sock, "--cwd", srv.ws}, extra...)
	return pty.StartTuiPTY(t, tuiBin, args, isolatedEnvMap(srv.home, ""), cols, rows)
}

func sendKeys(t *testing.T, s pty.Session, keys string) {
	t.Helper()
	if err := s.Send(keys); err != nil {
		t.Fatalf("send %q: %v\nscreen:\n%s", keys, err, s.Screen())
	}
}

func waitScreen(t *testing.T, s pty.Session, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(s.Screen(), substr) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout %v waiting for %q on PTY screen:\n%s", timeout, substr, s.Screen())
}

func waitGone(t *testing.T, s pty.Session, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !strings.Contains(s.Screen(), substr) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout %v waiting for %q to disappear from PTY screen:\n%s", timeout, substr, s.Screen())
}

// waitStable polls a condition until it holds continuously for settle, so a
// late duplicate or stale banner is caught without a fixed long Sleep.
func waitStable(t *testing.T, s pty.Session, cond func() bool, settle, timeout time.Duration, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var since time.Time
	for time.Now().Before(deadline) {
		if !cond() {
			since = time.Time{}
		} else if since.IsZero() {
			since = time.Now()
		} else if time.Since(since) >= settle {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout %v waiting for stable %s:\n%s", timeout, desc, s.Screen())
}

func waitExit(t *testing.T, s pty.Session, timeout time.Duration) {
	t.Helper()
	if err := s.WaitExit(timeout); err != nil {
		t.Fatalf("%v (screen:\n%s)", err, s.Screen())
	}
}

func countOccurrences(s pty.Session, substr string) int {
	return strings.Count(s.Screen(), substr)
}
