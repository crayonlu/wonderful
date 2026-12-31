package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/transport"
)

var (
	serverBinOnce sync.Once
	serverBinPath string
	serverBinErr  error
)

// serverBinary builds the real wf-server daemon once and reuses it.
func serverBinary(t *testing.T) string {
	t.Helper()
	serverBinOnce.Do(func() {
		dir, err := os.MkdirTemp("/tmp", "wfsrvbin")
		if err != nil {
			serverBinErr = err
			return
		}
		out := filepath.Join(dir, "wf-server")
		cmd := exec.Command("go", "build", "-o", out, "./cmd/wf-server")
		cmd.Dir = filepath.Join("..", "..")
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

// daemonEnv builds a subprocess environment isolated from the test process.
func daemonEnv(home string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "WF_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+home,
		"WF_FAKE_KEY=test-key",
		"WF_CREDENTIALS_PATH="+filepath.Join(home, "credentials.toml"),
		"WF_USAGE_LEDGER="+filepath.Join(home, "usage.sqlite"),
		"WF_ASK_HEADLESS_POLICY=no_response",
		"WF_HOOKS_CONFIG=",
	)
	return env
}

func writeDaemonConfig(t *testing.T, baseURL string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "wf.toml")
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
`, baseURL)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// dialDaemon retries until the server at sock accepts a token-authenticated dial.
func dialDaemon(t *testing.T, sock, dir string) *transport.Conn {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		if tok, err := transport.ReadToken(dir); err == nil && tok != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			c, derr := transport.Dial(ctx, sock, tok, nil)
			cancel()
			if derr == nil {
				return c
			}
			lastErr = derr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("wf-server did not become reachable on %s: %v", sock, lastErr)
	return nil
}

// TestConnectOrSpawnBringsUpServerAndAutoExits spawns the real daemon through
// ConnectOrSpawn, completes a handshake, and verifies the --relay-on-demand
// process exits cleanly after its idle window once the last client leaves
// (0818 AC-1).
func TestConnectOrSpawnBringsUpServerAndAutoExits(t *testing.T) {
	bin := serverBinary(t)
	dir := shortDir(t)
	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := app.ConnectOrSpawn(ctx, app.SpawnOptions{
		SocketPath: sock,
		BinaryPath: bin,
		Args: []string{
			"--session-dir", sessions,
			"--relay-on-demand",
			"--relay-idle-exit", "300ms",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("ConnectOrSpawn: %v", err)
	}
	res, perr, err := c.Call(ctx, "_com.wonderful/server/info", map[string]any{})
	if err != nil || perr != nil {
		t.Fatalf("server/info: %v %+v", err, perr)
	}
	var info struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(res, &info); err != nil || info.PID == 0 {
		t.Fatalf("server/info response %s", res)
	}
	c.Close()

	// Once the last client is gone the on-demand daemon must exit on its own.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(info.PID, 0); err != nil {
			return // ESRCH: exited cleanly
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(info.PID, syscall.SIGKILL)
	t.Fatalf("--relay-on-demand server (pid %d) did not exit after idle window", info.PID)
}

// TestRelaunchDrainsInFlightTurnAndPersistsBeforeExit drives a real turn,
// triggers a version-checked relaunch, verifies new prompts are refused while
// draining, and checks the turn's result was persisted before shutdown
// (0818 AC-2).
func TestRelaunchDrainsInFlightTurnAndPersistsBeforeExit(t *testing.T) {
	slow := wftestkit.SSEOpenAITextChunks([]string{"drain", "-ok"}, "stop",
		&wftestkit.Usage{Input: 5, Output: 2, Total: 7})
	delay := 300
	p := wftestkit.StartFakeProvider(t, wftestkit.Step{Fixture: &slow, ChunkDelayMS: &delay})
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "drain")

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("long task")})
	waitActivity(t, h, sid, "working", 5*time.Second)

	raw, perr := c.call("_com.wonderful/server/relaunch", map[string]any{"toVersion": "0.2.0"})
	if perr != nil {
		t.Fatalf("relaunch: %+v", perr)
	}
	if !strings.Contains(string(raw), `"draining":true`) {
		t.Fatalf("relaunch response = %s", raw)
	}

	// A new prompt must be refused while draining.
	_, perr = c.call("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("too late")})
	if perr == nil || perr.Data.Code != "WF8103" || !strings.Contains(perr.Message, "draining") {
		t.Fatalf("prompt during drain = %+v, want WF8103 server_draining", perr)
	}

	// The in-flight turn finishes normally instead of being killed.
	select {
	case res := <-resCh:
		if res.err != nil || res.perr != nil {
			t.Fatalf("in-flight prompt failed during drain: err=%v perr=%+v", res.err, res.perr)
		}
		var out struct {
			StopReason string `json:"stopReason"`
		}
		if err := json.Unmarshal(res.res, &out); err != nil || out.StopReason != "end_turn" {
			t.Fatalf("in-flight prompt result = %s (err=%v)", res.res, err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("in-flight prompt never returned during drain")
	}

	// server_shutting_down is broadcast and ShutdownDone closes after draining.
	if n := c.waitFor(5*time.Second, func(m map[string]any) bool {
		return m["method"] == "_com.wonderful/server/shutting_down"
	}); n == nil {
		t.Fatal("server_shutting_down was not broadcast")
	}
	select {
	case <-h.srv.ShutdownDone:
	case <-time.After(5 * time.Second):
		t.Fatal("ShutdownDone never closed after drain")
	}

	// Durable log holds the completed assistant text.
	mgr, err := wfdurable.OpenManager(h.sessions)
	if err != nil {
		t.Fatalf("open manager: %v", err)
	}
	defer mgr.Close()
	sess, err := mgr.OpenDetached(sid)
	if err != nil {
		t.Fatalf("open session %s: %v", sid, err)
	}
	defer sess.Close()
	entries := sess.Entries(wfdurable.RootConversationID)
	found := false
	for _, e := range entries {
		b, _ := json.Marshal(e)
		if strings.Contains(string(b), "drain") {
			found = true
		}
	}
	if !found {
		t.Fatalf("durable session has no persisted assistant text after drain (%d entries)", len(entries))
	}
}

// TestRelaunchVersionComparisonNeverDowngrades covers CompareVersion plus the
// relaunch guard: equal or older targets are refused and the server keeps
// serving (0818 AC-3).
func TestRelaunchVersionComparisonNeverDowngrades(t *testing.T) {
	if app.CompareVersion("0.1.0", "0.2.0") != -1 || app.CompareVersion("0.2.0", "0.2.0") != 0 || app.CompareVersion("0.10.0", "0.9.0") != 1 {
		t.Fatal("CompareVersion ordering is wrong")
	}
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{}) // BinaryVersion 0.1.0
	c := h.dial(nil)
	for _, v := range []string{"0.0.9", "0.1.0", "0.1"} {
		_, perr := c.call("_com.wonderful/server/relaunch", map[string]any{"toVersion": v})
		if perr == nil || perr.Data.Code != "WF8102" {
			t.Fatalf("relaunch to %q = %+v, want WF8102", v, perr)
		}
	}
	// The server still serves normal calls after refused relaunches.
	if _, perr := c.call("_com.wonderful/roster/list", map[string]any{}); perr != nil {
		t.Fatalf("server stopped serving after refused relaunch: %+v", perr)
	}
	// A strictly newer target is accepted.
	if _, perr := c.call("_com.wonderful/server/relaunch", map[string]any{"toVersion": "0.1.1"}); perr != nil {
		t.Fatalf("relaunch to newer version failed: %+v", perr)
	}
}

// TestZombieLeaderRequiresStrictlyOlderVersionBeforeReclaim locks in the safe
// reclaim rule for externally supervised vs on-demand servers (0818 AC-3).
func TestZombieLeaderRequiresStrictlyOlderVersionBeforeReclaim(t *testing.T) {
	cases := []struct {
		relay          bool
		unresponsive   time.Duration
		server, client string
		want           bool
	}{
		{false, time.Hour, "0.1.0", "9.9.9", false}, // externally supervised: never
		{true, 10 * time.Second, "0.1.0", "9.9.9", false},
		{true, 30 * time.Second, "0.1.0", "0.1.0", false}, // equal: never
		{true, 30 * time.Second, "0.2.0", "0.1.0", false}, // newer server: never
		{true, 30 * time.Second, "0.1.0", "0.2.0", true},
	}
	for _, tc := range cases {
		got := app.ShouldReclaimZombie(tc.relay, tc.unresponsive, tc.server, tc.client)
		if got != tc.want {
			t.Errorf("ShouldReclaimZombie(%v,%v,%s,%s) = %v, want %v",
				tc.relay, tc.unresponsive, tc.server, tc.client, got, tc.want)
		}
	}
}

// TestDaemonWFConfigEnvBeatsDeepSeekWithoutConfigFlag starts wf-server the way
// TUI ConnectOrSpawn does (no --config flag) with WF_CONFIG set and
// DEEPSEEK_API_KEY present: session/new must advertise the TOML default model.
func TestDaemonWFConfigEnvBeatsDeepSeekWithoutConfigFlag(t *testing.T) {
	bin := serverBinary(t)
	p := wftestkit.StartFakeProvider(t)
	dir := shortDir(t)
	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cfg := filepath.Join(dir, "wf-int.toml")
	body := fmt.Sprintf(`[plugins]
preset = "headless"
enable = ["approval.policy", "subagent.inproc"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "qiniu/qiniu/conatus-free"

[plugins.options.provider.goai.providers.magpie]
kind = "compat"
wire = "openai-completions"
base_url = %q
model = "qiniu/qiniu/conatus-free"
api_key_env = "WF_FAKE_KEY"

[approval]
mode = "yolo"
`, p.BaseURL())
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "--socket", sock, "--session-dir", sessions, "--binary-version", "0.1.0")
	cmd.Env = append(daemonEnv(home),
		"WF_CONFIG="+cfg,
		"DEEPSEEK_API_KEY=sk-deepseek-should-not-win",
	)
	var logBuf bytes.Buffer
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
	c := dialDaemon(t, sock, dir)
	t.Cleanup(func() { c.Close() })

	ws := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, perr, err := c.Call(ctx, "session/new", map[string]any{"cwd": ws, "_meta": map[string]any{"title": "wf-config"}})
	if err != nil || perr != nil {
		t.Fatalf("session/new: %v %+v (%s)", err, perr, logBuf.String())
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new response %s", res)
	}
	res, perr, err = c.Call(ctx, "_com.wonderful/roster/list", map[string]any{})
	if err != nil || perr != nil {
		t.Fatalf("roster/list: %v %+v", err, perr)
	}
	if !strings.Contains(string(res), "qiniu/qiniu/conatus-free") {
		t.Fatalf("roster = %s, want qiniu/qiniu/conatus-free (%s)", res, logBuf.String())
	}
	if strings.Contains(string(res), "deepseek-chat") {
		t.Fatalf("roster leaked deepseek-chat despite WF_CONFIG: %s", res)
	}
}

// TestSIGKILLServerRestartRecoversSessions kills a real wf-server with SIGKILL
// mid-life, starts a new server on the same session dir, and checks the
// durable history is fully recovered (0818 AC-4).
func TestSIGKILLServerRestartRecoversSessions(t *testing.T) {
	bin := serverBinary(t)
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("persisted answer", "stop", nil)),
	)
	cfg := writeDaemonConfig(t, p.BaseURL())
	dir := shortDir(t)
	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	home := t.TempDir()
	ws := t.TempDir()

	start := func() (*exec.Cmd, *bytes.Buffer) {
		cmd := exec.Command(bin, "--socket", sock, "--session-dir", sessions,
			"--config", cfg, "--binary-version", "0.1.0")
		cmd.Env = daemonEnv(home)
		var logBuf bytes.Buffer
		cmd.Stdout = &logBuf
		cmd.Stderr = &logBuf
		if err := cmd.Start(); err != nil {
			t.Fatalf("start wf-server: %v", err)
		}
		return cmd, &logBuf
	}

	cmd1, log1 := start()
	t.Cleanup(func() {
		if cmd1.Process != nil {
			_ = cmd1.Process.Kill()
			_, _ = cmd1.Process.Wait()
		}
	})
	c1 := dialDaemon(t, sock, dir)
	t.Cleanup(func() { c1.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, perr, err := c1.Call(ctx, "session/new", map[string]any{"cwd": ws, "_meta": map[string]any{"title": "killtest"}})
	if err != nil || perr != nil {
		t.Fatalf("session/new: %v %+v (%s)", err, perr, log1.String())
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new response %s", res)
	}
	res, perr, err = c1.Call(ctx, "session/prompt", map[string]any{
		"sessionId": created.SessionID,
		"prompt":    []map[string]any{{"type": "text", "text": "remember this"}},
	})
	if err != nil || perr != nil {
		t.Fatalf("session/prompt: %v %+v", err, perr)
	}
	c1.Close()

	// Hard kill: no graceful shutdown, lock/socket left behind.
	if err := cmd1.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd1.Process.Wait()

	cmd2, log2 := start()
	t.Cleanup(func() {
		if cmd2.Process != nil {
			_ = cmd2.Process.Kill()
			_, _ = cmd2.Process.Wait()
		}
	})
	c2 := dialDaemon(t, sock, dir)
	t.Cleanup(func() { c2.Close() })

	res, perr, err = c2.Call(ctx, "session/list", map[string]any{})
	if err != nil || perr != nil {
		t.Fatalf("session/list after restart: %v %+v (%s)", err, perr, log2.String())
	}
	if !strings.Contains(string(res), created.SessionID) {
		t.Fatalf("session/list after restart missing %s: %s", created.SessionID, res)
	}

	// session/load must replay the persisted assistant text.
	type note struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	var mu sync.Mutex
	var replayText strings.Builder
	c2.OnNotification(func(_ *transport.Conn, m proto.Message) {
		if m.Method != "session/update" {
			return
		}
		var params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
				Content       struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		}
		if json.Unmarshal(m.Params, &params) == nil && params.Update.SessionUpdate == "agent_message_chunk" {
			mu.Lock()
			replayText.WriteString(params.Update.Content.Text)
			mu.Unlock()
		}
	})
	if _, perr, err := c2.Call(ctx, "session/load", map[string]any{"sessionId": created.SessionID, "cwd": ws}); err != nil || perr != nil {
		t.Fatalf("session/load after restart: %v %+v", err, perr)
	}
	if !strings.Contains(replayText.String(), "persisted answer") {
		t.Fatalf("replayed history = %q, want persisted answer (%s)", replayText.String(), log2.String())
	}
}
