package commands_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/commands"
)

func TestBuiltinCommandsMapOnlyToExistingControlOps(t *testing.T) {
	// The TUI module cannot import internal/wfcontrol, so it validates its
	// table against the catalogue snapshot the control package publishes.
	snapPath := filepath.Join("..", "..", "..", "internal", "wfcontrol", "ops.snapshot")
	b, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("read ops snapshot: %v", err)
	}
	ops := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) > 0 && fields[0] != "" {
			ops[fields[0]] = true
		}
	}
	if len(ops) < 20 {
		t.Fatalf("snapshot parsed only %d ops", len(ops))
	}
	cmds := commands.Builtin()
	if len(cmds) == 0 {
		t.Fatal("no builtin commands")
	}
	seen := map[string]bool{}
	for _, c := range cmds {
		if c.Name == "" || c.Description == "" {
			t.Fatalf("incomplete command: %+v", c)
		}
		if seen[c.Name] {
			t.Fatalf("duplicate command %q", c.Name)
		}
		seen[c.Name] = true
		hasOp := c.Action.OpID != ""
		hasUI := c.Action.UIKind != ""
		if hasOp == hasUI {
			t.Fatalf("command %q must have exactly one action target: %+v", c.Name, c.Action)
		}
		if hasOp && !ops[c.Action.OpID] {
			t.Fatalf("command %q maps to unknown control op %q", c.Name, c.Action.OpID)
		}
		if hasUI && !commands.UIKindValid(c.Action.UIKind) {
			t.Fatalf("command %q has unknown UI action %q", c.Name, c.Action.UIKind)
		}
	}
}

func TestResolveSlashOpArgsAndAliases(t *testing.T) {
	cmds := commands.Builtin()

	res := commands.ResolveSlashInput("/compact focus on tests", cmds, nil)
	if !res.Handled || res.OpID != "context.compact" || res.UIAction != "" {
		t.Fatalf("/compact resolution = %+v", res)
	}
	var args map[string]string
	if err := json.Unmarshal(res.OpArgs, &args); err != nil || args["hint"] != "focus on tests" {
		t.Fatalf("/compact args = %s", res.OpArgs)
	}

	res = commands.ResolveSlashInput("/model qiniu/conatus-free", cmds, nil)
	if !res.Handled || res.OpID != "model.set" {
		t.Fatalf("/model resolution = %+v", res)
	}
	_ = json.Unmarshal(res.OpArgs, &args)
	if args["model"] != "qiniu/conatus-free" {
		t.Fatalf("/model args = %s", res.OpArgs)
	}

	// Alias resolves to the same op.
	res = commands.ResolveSlashInput("/c", cmds, nil)
	if !res.Handled || res.OpID != "context.compact" || string(res.OpArgs) != "{}" {
		t.Fatalf("/c alias resolution = %+v (args=%s)", res, res.OpArgs)
	}

	// No-argument op gets an empty JSON object.
	res = commands.ResolveSlashInput("/status", cmds, nil)
	if !res.Handled || res.OpID != "context.status" || string(res.OpArgs) != "{}" {
		t.Fatalf("/status resolution = %+v", res)
	}

	// UI-only commands never produce an op.
	for _, input := range []string{"/dashboard", "/vim-mode", "/theme", "/rewind", "/clear", "/new"} {
		r := commands.ResolveSlashInput(input, cmds, nil)
		if !r.Handled || r.UIAction == "" || r.OpID != "" {
			t.Fatalf("%s resolution = %+v", input, r)
		}
	}

	// Server gating: an op missing from op.list is reported unavailable.
	res = commands.ResolveSlashInput("/compact", cmds, map[string]bool{"context.status": true})
	if !res.Handled || !res.Unavailable || res.OpID != "context.compact" {
		t.Fatalf("unavailable resolution = %+v", res)
	}
}

func TestResolveSlashDoesNotInterceptPaths(t *testing.T) {
	cmds := commands.Builtin()
	for _, raw := range []string{"/usr/local/bin", "/usr/bin/env", "/hello-world-not-exist", "plain text", "/", "  ", ""} {
		if res := commands.ResolveSlashInput(raw, cmds, nil); res.Handled {
			t.Fatalf("%q was intercepted as a command: %+v", raw, res)
		}
	}
	// Leading whitespace is tolerated for real commands.
	if res := commands.ResolveSlashInput("   /compact  ", cmds, nil); !res.Handled {
		t.Fatal("leading whitespace broke command resolution")
	}
}

func TestResolveSlashResumeAndQuit(t *testing.T) {
	cmds := commands.Builtin()
	if !commands.UIKindValid(commands.UIKindOpenResume) || !commands.UIKindValid(commands.UIKindQuitUI) {
		t.Fatal("open_resume and quit_ui must be in the closed UI action set")
	}
	for _, tc := range []struct {
		raw, command, uiKind string
	}{
		{"/resume", "resume", commands.UIKindOpenResume},
		{"/quit", "quit", commands.UIKindQuitUI},
		{"/exit", "quit", commands.UIKindQuitUI},
	} {
		res := commands.ResolveSlashInput(tc.raw, cmds, nil)
		if !res.Handled || res.Command != tc.command || res.UIAction != tc.uiKind || res.OpID != "" {
			t.Fatalf("%q resolution = %+v, want uiKind %q and no op", tc.raw, res, tc.uiKind)
		}
	}
	if res := commands.ResolveSlashInput("/usr/bin", cmds, nil); res.Handled {
		t.Fatalf("/usr/bin was intercepted as a command: %+v", res)
	}
}

func TestVisibleCommandsFuzzyRanking(t *testing.T) {
	cmds := commands.Builtin()
	got := commands.VisibleCommands("mod", cmds, 15)
	if len(got) == 0 || got[0].Name != "model" {
		t.Fatalf("fuzzy 'mod' ranking = %v", names(got))
	}
	all := commands.VisibleCommands("", cmds, 5)
	if len(all) != 5 {
		t.Fatalf("empty query limit = %d, want 5", len(all))
	}
	none := commands.VisibleCommands("zzzzzz", cmds, 15)
	if len(none) != 0 {
		t.Fatalf("unexpected matches: %v", names(none))
	}
}

func names(cmds []commands.CommandSpec) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.Name
	}
	return out
}

func TestFileAtCompletionReplacesToken(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("README.md", "# readme")
	mustWrite("pkg/main.go", "package main")
	mustWrite("中文文件.txt", "hi")
	mustWrite("node_modules/dep/index.js", "//")
	mustWrite("refs/clone/README.md", "# refs")

	// Token boundary detection.
	text := "帮我看 @re"
	tok, start, ok := commands.CompletionToken(text, len(text))
	if !ok || tok != "@re" || start != len("帮我看 ") {
		t.Fatalf("CompletionToken = (%q,%d,%v)", tok, start, ok)
	}
	if _, _, ok := commands.CompletionToken("email@re", len("email@re")); ok {
		t.Fatal("@ inside a word triggered completion")
	}
	if _, _, ok := commands.CompletionToken("no trigger here", 5); ok {
		t.Fatal("plain text triggered completion")
	}

	cands, err := commands.FileCandidates(root, "re", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) == 0 || cands[0].Path != "README.md" {
		t.Fatalf("candidates = %+v, want README.md first", cands)
	}
	joined := ""
	for _, c := range cands {
		joined += c.Path + "\n"
		if strings.HasPrefix(c.Path, "node_modules") || strings.HasPrefix(c.Path, "refs/") {
			t.Fatalf("skipped directory leaked into candidates: %s", c.Path)
		}
	}
	cjk, err := commands.FileCandidates(root, "中文", 50)
	if err != nil || len(cjk) == 0 || cjk[0].Path != "中文文件.txt" {
		t.Fatalf("CJK fuzzy candidates = %+v err=%v", cjk, err)
	}

	// Directory candidates end with "/".
	dirs, err := commands.FileCandidates(root, "pk", 50)
	if err != nil || len(dirs) == 0 || dirs[0].Path != "pkg/" || !dirs[0].IsDir {
		t.Fatalf("directory candidates = %+v err=%v", dirs, err)
	}

	// Replacement removes the whole old token (no residue).
	out, cursor := commands.ApplyFileCompletion(text, len(text), "README.md", false)
	if out != "帮我看 @README.md" {
		t.Fatalf("completion result = %q", out)
	}
	if cursor != len(out) {
		t.Fatalf("cursor = %d, want %d", cursor, len(out))
	}
	out, _ = commands.ApplyFileCompletion(text, len(text), "pkg", true)
	if out != "帮我看 @pkg/" {
		t.Fatalf("directory completion result = %q", out)
	}
}

// TestSlashCommandRoundTripsThroughServerOpBridge runs the real wf-server
// binary, connects with the TUI client, resolves /compact locally and sends it
// through _com.wonderful/op/call: the fake model endpoint must never be hit.
func TestSlashCommandRoundTripsThroughServerOpBridge(t *testing.T) {
	var modelHits atomic.Int64
	sse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer sse.Close()

	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "wfcmds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	bin := filepath.Join(dir, "wf-server")
	build := exec.Command("go", "build", "-o", bin, "./cmd/wf-server")
	build.Dir = filepath.Join(repoRoot, "server")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build wf-server: %v\n%s", err, out)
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
`, sse.URL)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := os.MkdirTemp("/tmp", "wfcmdws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })

	sock := filepath.Join(dir, "s.sock")
	sessions := filepath.Join(dir, "sessions")
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--socket", sock, "--session-dir", sessions, "--config", cfg, "--binary-version", "0.1.0")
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

	// Wait for the server token file.
	var token string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(dir, "auth-token")); err == nil && len(b) > 0 {
			token = strings.TrimSpace(string(b))
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if token == "" {
		t.Fatalf("server never wrote auth-token: %s", logBuf.String())
	}

	tr := client.New(client.Config{SocketPath: sock, Token: token})
	defer tr.Close()
	ctx := t.Context()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("client not ready: %v\n%s", err, logBuf.String())
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := tr.Call(ctx, "session/new", map[string]any{"cwd": ws}, &created); err != nil || created.SessionID == "" {
		t.Fatalf("session/new: %v (%+v)\n%s", err, created, logBuf.String())
	}

	res := commands.ResolveSlashInput("/compact", commands.Builtin(), nil)
	if !res.Handled || res.OpID != "context.compact" {
		t.Fatalf("resolved /compact = %+v", res)
	}
	var opOut struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := tr.Call(ctx, "_com.wonderful/op/call", map[string]any{
		"sessionId": created.SessionID, "op": res.OpID, "args": res.OpArgs,
	}, &opOut); err != nil || !opOut.OK {
		t.Fatalf("op call: %v (%+v)\n%s", err, opOut, logBuf.String())
	}
	if got := modelHits.Load(); got != 0 {
		t.Fatalf("slash command reached the model endpoint %d times", got)
	}
}
