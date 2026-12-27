package acceptance_test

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

	"github.com/crayonlu/wonderful/tui/client"
)

// ---- fake model ----

type step struct {
	body  string
	delay time.Duration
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
		if _, err := io.WriteString(w, part); err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
		if st.delay > 0 {
			time.Sleep(st.delay)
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

// ---- server process ----

var (
	binOnce sync.Once
	binPath string
	binErr  error
)

func serverBinary(t *testing.T) string {
	t.Helper()
	binOnce.Do(func() {
		dir, err := os.MkdirTemp("/tmp", "wfm7bin")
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

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "wfm7")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

type srvProc struct {
	t   *testing.T
	cmd *exec.Cmd
	dir string
	log strings.Builder
}

func startServer(t *testing.T, dir, modelURL, approvalMode string) *srvProc {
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
mode = %q
`, modelURL, approvalMode)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	sp := &srvProc{t: t, dir: dir}
	sp.cmd = exec.Command(serverBinary(t), "--socket", filepath.Join(dir, "s.sock"),
		"--session-dir", filepath.Join(dir, "sessions"), "--config", cfg, "--binary-version", "0.1.0")
	sp.cmd.Env = append(os.Environ(),
		"HOME="+home,
		"WF_FAKE_KEY=test-key",
		"WF_CREDENTIALS_PATH="+filepath.Join(home, "credentials.toml"),
		"WF_USAGE_LEDGER="+filepath.Join(home, "usage.sqlite"),
		"WF_ASK_HEADLESS_POLICY=no_response",
		"WF_HOOKS_CONFIG=",
	)
	sp.cmd.Stdout = &sp.log
	sp.cmd.Stderr = &sp.log
	if err := sp.cmd.Start(); err != nil {
		t.Fatalf("start wf-server: %v", err)
	}
	t.Cleanup(func() {
		if sp.cmd.Process != nil {
			_ = sp.cmd.Process.Kill()
			_, _ = sp.cmd.Process.Wait()
		}
	})
	return sp
}

func (sp *srvProc) token(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(sp.dir, "auth-token")); err == nil && len(b) > 0 {
			return strings.TrimSpace(string(b))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server wrote no token: %s", sp.log.String())
	return ""
}

func (sp *srvProc) dial(t *testing.T) *client.Transport {
	t.Helper()
	tr := client.New(client.Config{SocketPath: filepath.Join(sp.dir, "s.sock"), Token: sp.token(t)})
	t.Cleanup(func() { tr.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("client not ready: %v\n%s", err, sp.log.String())
	}
	return tr
}

func call(t *testing.T, tr *client.Transport, method string, params, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := tr.Call(ctx, method, params, out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func newSession(t *testing.T, tr *client.Transport, ws string) string {
	t.Helper()
	var out struct {
		SessionID string `json:"sessionId"`
	}
	call(t, tr, "session/new", map[string]any{"cwd": ws}, &out)
	if out.SessionID == "" {
		t.Fatal("no session id")
	}
	return out.SessionID
}

func ws(t *testing.T, prefix string) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func activity(t *testing.T, tr *client.Transport, sid string) string {
	t.Helper()
	var out struct {
		Entries []struct {
			SessionID string `json:"sessionId"`
			Activity  string `json:"activity"`
		} `json:"entries"`
	}
	call(t, tr, "_com.wonderful/roster/list", nil, &out)
	for _, e := range out.Entries {
		if e.SessionID == sid {
			return e.Activity
		}
	}
	return ""
}

func waitActivity(t *testing.T, tr *client.Transport, sid, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if activity(t, tr, sid) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s never reached %q", sid, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitInbound(t *testing.T, tr *client.Transport, pred func(client.Inbound) bool, timeout time.Duration) client.Inbound {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case in, ok := <-tr.Inbound():
			if !ok {
				t.Fatal("inbound closed")
			}
			if pred(in) {
				return in
			}
		case <-deadline:
			t.Fatal("timed out waiting for inbound")
		}
	}
}

func promptAsync(tr *client.Transport, sid, text string) <-chan error {
	ch := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ch <- tr.Call(ctx, "session/prompt", map[string]any{
			"sessionId": sid, "prompt": []map[string]any{{"type": "text", "text": text}},
		}, nil)
	}()
	return ch
}

// TestE2EScriptsS1ToS3 runs the M7 delivery playbook (issue 0833 AC-2).
func TestE2EScriptsS1ToS3(t *testing.T) {
	t.Run("S1_multi_session_approval", func(t *testing.T) {
		fileA := filepath.Join(ws(t, "wfm7a"), "a.txt")
		fm := &fakeModel{steps: []step{
			{body: sseToolCall("c1", "write", fmt.Sprintf(`{"path":%q,"content":"approved"}`, fileA))},
			{body: sseText("A done")},
			{body: sseText("B done")},
		}}
		sse := httptest.NewServer(fm)
		defer sse.Close()
		dir := shortDir(t)
		srv := startServer(t, dir, sse.URL, "ask")
		tr := srv.dial(t)
		sidA := newSession(t, tr, filepath.Dir(fileA))
		sidB := newSession(t, tr, ws(t, "wfm7b"))

		resA := promptAsync(tr, sidA, "write the file")
		waitActivity(t, tr, sidA, "needs_input", 15*time.Second)
		if got := activity(t, tr, sidB); got != "idle" {
			t.Fatalf("session B activity = %q, want idle", got)
		}
		perm := waitInbound(t, tr, func(in client.Inbound) bool {
			return in.Method == "session/request_permission"
		}, 15*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := tr.Respond(ctx, perm.ID, map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": "allow-once"},
		}); err != nil {
			t.Fatalf("respond permission: %v", err)
		}
		select {
		case err := <-resA:
			if err != nil {
				t.Fatalf("prompt A: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("prompt A did not finish")
		}
		waitActivity(t, tr, sidA, "idle", 15*time.Second)
		got, err := os.ReadFile(fileA)
		if err != nil || string(got) != "approved" {
			t.Fatalf("file after approval = %q err=%v", got, err)
		}
		// Session B is independent and still works.
		resB := promptAsync(tr, sidB, "hi")
		select {
		case err := <-resB:
			if err != nil {
				t.Fatalf("prompt B: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("prompt B did not finish")
		}
	})

	t.Run("S2_close_tui_turn_continues_and_resumes", func(t *testing.T) {
		fm := &fakeModel{steps: []step{{body: sseText("slow ", "result"), delay: 200 * time.Millisecond}}}
		sse := httptest.NewServer(fm)
		defer sse.Close()
		dir := shortDir(t)
		srv := startServer(t, dir, sse.URL, "yolo")
		workspace := ws(t, "wfm7s2")
		tr := srv.dial(t)
		sid := newSession(t, tr, workspace)
		obs := srv.dial(t)
		resCh := promptAsync(tr, sid, "long task")
		waitActivity(t, obs, sid, "working", 15*time.Second)
		tr.Close() // the "TUI" goes away
		waitActivity(t, obs, sid, "idle", 30*time.Second)
		<-resCh

		// Reopen and recover the full result.
		tr2 := srv.dial(t)
		call(t, tr2, "session/resume", map[string]any{"sessionId": sid, "cwd": workspace}, nil)
		var since struct {
			Updates []json.RawMessage `json:"updates"`
		}
		call(t, tr2, "_com.wonderful/session/since_seq", map[string]any{"sessionId": sid, "sinceSeq": 0}, &since)
		var text strings.Builder
		for _, u := range since.Updates {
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
				text.WriteString(s)
			}
		}
		if !strings.Contains(text.String(), "slow result") {
			t.Fatalf("recovered text = %q", text.String())
		}
	})

	t.Run("S3_module_boundary", func(t *testing.T) {
		root, err := filepath.Abs(filepath.Join("..", "..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		gomod, err := os.ReadFile(filepath.Join(root, "tui", "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(gomod), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "require") || strings.HasPrefix(trimmed, "replace") {
				if strings.Contains(trimmed, "github.com/crayonlu/wonderful") {
					t.Fatalf("tui/go.mod depends on the root module: %s", trimmed)
				}
			}
		}
		cmd := exec.Command("bash", "scripts/verify-m7.sh", "--boundary-check-only")
		cmd.Dir = root
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("boundary check failed: %v\n%s", err, b)
		}
	})
}

// TestHeadlessStillZeroUIAndCoreGreen: the headless binary carries no UI
// libraries and the core suite still passes (issue 0833 AC-3).
func TestHeadlessStillZeroUIAndCoreGreen(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "wf")
	build := exec.Command("go", "build", "-o", bin, "./cmd/wf")
	build.Dir = root
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build wf: %v\n%s", err, b)
	}
	info, err := exec.Command("go", "version", "-m", bin).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"bubbletea", "lipgloss", "glamour", "charm.land"} {
		if strings.Contains(string(info), banned) {
			t.Fatalf("headless wf binary contains UI dependency %q", banned)
		}
	}
	// Core suite (root module only) stays green.
	core := exec.Command("go", "test", "./...")
	core.Dir = root
	if b, err := core.CombinedOutput(); err != nil {
		t.Fatalf("core suite failed: %v\n%s", err, b)
	}
}

// TestM7ArtifactsReproducibleAndSigned runs the release script twice-checked
// build and signature verification (issue 0833 AC-1).
func TestM7ArtifactsReproducibleAndSigned(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	cmd := exec.Command("bash", "scripts/release-server-tui.sh", "v0.0.1")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "WF_RELEASE_DIST="+dist)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("release script: %v\n%s", err, b)
	}
	for _, name := range []string{"wf-server", "wf-tui", "cs-tui-SHA256SUMS", "cs-tui-SHA256SUMS.sig", "cs-tui.pub"} {
		if _, err := os.Stat(filepath.Join(dist, name)); err != nil {
			t.Fatalf("missing artifact %s: %v", name, err)
		}
	}
	// The signature verifies with the shipped public key.
	verify := exec.Command("go", "run", "./cmd/wfsign", "verify",
		"-pub", filepath.Join(dist, "cs-tui.pub"),
		"-file", filepath.Join(dist, "cs-tui-SHA256SUMS"),
		"-sig", filepath.Join(dist, "cs-tui-SHA256SUMS.sig"))
	verify.Dir = root
	if b, err := verify.CombinedOutput(); err != nil {
		t.Fatalf("signature verify: %v\n%s", err, b)
	}
}

// TestVerifyM7ScriptFailsWhenBoundaryBroken proves the gate is not vacuous.
func TestVerifyM7ScriptFailsWhenBoundaryBroken(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(t.TempDir(), "go.mod")
	body := "module github.com/crayonlu/wonderful/tui\n\ngo 1.27.0\n\nrequire github.com/crayonlu/wonderful v0.0.0\n"
	if err := os.WriteFile(broken, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "scripts/verify-m7.sh", "--boundary-check-only")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "WF_M7_TUI_GOMOD="+broken)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("verify-m7 accepted a broken boundary:\n%s", out)
	}
	if !strings.Contains(string(out), "depends on the root") {
		t.Fatalf("unexpected failure output:\n%s", out)
	}
}

// TestVerifyM7ScriptUsesIsolatedHome proves the gate never touches the real
// ~/.wonderful session store (issue 0833 AC-4).
func TestVerifyM7ScriptUsesIsolatedHome(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "scripts/verify-m7.sh", "--isolation-check")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolation check: %v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "M7-ISOLATION: PASS") {
		t.Fatalf("isolation output:\n%s", text)
	}
	if !strings.Contains(text, os.TempDir()) {
		t.Fatalf("isolation dir is not under the temp dir:\n%s", text)
	}
	home, _ := os.UserHomeDir()
	if home != "" && strings.Contains(text, filepath.Join(home, ".wonderful")) {
		t.Fatalf("gate touched the real ~/.wonderful:\n%s", text)
	}
}
