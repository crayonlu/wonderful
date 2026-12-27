package wfrun_test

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

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmemory"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func scopeBaseEnv(t *testing.T, sessionDir string) {
	t.Helper()
	t.Setenv("WF_SESSION_DIR", sessionDir)
	t.Setenv("WF_FAKE_KEY", "test-key")
	home := filepath.Join(t.TempDir(), "home")
	_ = os.MkdirAll(home, 0o700)
	t.Setenv("HOME", home)
	t.Setenv("WF_HOOKS_CONFIG", "")
	t.Setenv("WF_CONFIG", "")
	t.Setenv("WF_WORKSPACE", "")
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
}

func scopeConfig(t *testing.T, baseURL, extra string) string {
	t.Helper()
	body := `[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = "` + baseURL + `"
model = "fake/model"
api_key_env = "WF_FAKE_KEY"
` + extra
	p := filepath.Join(t.TempDir(), "wf.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScopeOverridesEnvPerContext(t *testing.T) {
	sessDir := t.TempDir()
	scopeBaseEnv(t, sessDir)
	envWS := t.TempDir()
	t.Setenv("WF_SESSION_ID", "env-session")
	t.Setenv("WF_WORKSPACE", envWS)

	scopeWS := t.TempDir()
	scopeSess := "scope-session"
	cfg := scopeConfig(t, "http://127.0.0.1:1", `
[approval]
mode = "yolo"

[[hooks.PreToolUse]]
matcher = "write"
command = "cat > `+filepath.Join(scopeWS, "hook.json")+`"
`)
	cfg = enableHooksPlugin(t, cfg)

	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeSessionID, scopeSess)
	ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeWorkspace, scopeWS)
	ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeConfigPath, cfg)

	g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Enable: []wfcore.PluginID{"hooks.claude-compat"}})
	if err != nil {
		t.Fatal(err)
	}
	running, err := g.InstantiateContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Shutdown()

	reg, ok := wfcore.Get[wfcore.ToolRegistry](running.Ctx("tool.registry"))
	if !ok {
		t.Fatal("tool registry missing")
	}
	ctx2, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := reg.ExecuteBatch(ctx2, []wfcore.ToolCall{{
		ID: "c1", Name: "write", Args: json.RawMessage(`{"path":"out.txt","content":"ok"}`),
	}})
	_ = out
	if err != nil {
		t.Fatalf("ExecuteBatch error: %v", err)
	}
	// Tool registry ExecuteBatch returns results (may carry approval denial inside ToolResult).
	for _, r := range out {
		if r.IsError {
			t.Fatalf("write failed (check approval yolo config): %s", r.Content)
		}
	}
	if _, err := os.Stat(filepath.Join(scopeWS, "out.txt")); err != nil {
		t.Fatalf("file not written in scope workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(envWS, "out.txt")); err == nil {
		t.Fatal("file leaked into env workspace")
	}
	if _, err := os.Stat(filepath.Join(sessDir, scopeSess+".db")); err != nil {
		t.Fatalf("session DB root id did not use Scope: %v", err)
	}
	hb, err := os.ReadFile(filepath.Join(scopeWS, "hook.json"))
	if err != nil {
		t.Fatalf("hook payload not written: %v", err)
	}
	var payload map[string]any
	_ = json.Unmarshal(hb, &payload)
	if payload["session_id"] != scopeSess {
		t.Fatalf("hook session_id = %v, want %s", payload["session_id"], scopeSess)
	}

	// Instantiate() without Scope still works and falls back to env.
	r2, err := g.Instantiate()
	if err != nil {
		t.Fatalf("Instantiate() compatibility broken: %v", err)
	}
	r2.Shutdown()
}

func enableHooksPlugin(t *testing.T, path string) string {
	t.Helper()
	s := strings.Replace(string(mustRead(t, path)), `preset = "headless"`, "preset = \"headless\"\nenable = [\"hooks.claude-compat\"]", 1)
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScopeFallsBackToEnvWhenUnset(t *testing.T) {
	t.Setenv("WF_SESSION_ID", "env-fallback")
	if got := wfcore.ScopeString(context.Background(), wfcore.ScopeSessionID, "WF_SESSION_ID"); got != "env-fallback" {
		t.Fatalf("fallback got %q, want env-fallback", got)
	}
	ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeSessionID, "scope-wins")
	if got := wfcore.ScopeString(ctx, wfcore.ScopeSessionID, "WF_SESSION_ID"); got != "scope-wins" {
		t.Fatalf("scope override got %q, want scope-wins", got)
	}
}

func TestNoGlobalSessionSetenvInRun(t *testing.T) {
	for _, f := range []string{"run.go", "policy.go", "runtime.go"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "internal", "wfrun", f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "os.Setenv(") {
			t.Errorf("%s still calls os.Setenv(", f)
		}
	}
}

func TestConcurrentGraphsIsolateSessionIDAndWorkspace(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	const N = 32
	sessDir := t.TempDir()
	scopeBaseEnv(t, sessDir)
	t.Setenv("WF_SESSION_ID", "must-not-be-used")
	t.Setenv("WF_WORKSPACE", t.TempDir())

	workspaces := make([]string, N)
	for i := 0; i < N; i++ {
		workspaces[i] = t.TempDir()
	}
	var wg sync.WaitGroup
	errs := make(chan error, N)
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					errs <- fmt.Errorf("panic: %v", r)
				}
			}()
			ws := workspaces[i]
			sid := fmt.Sprintf("sess-%03d", i)
			hookOut := filepath.Join(ws, "hook.json")
			extra := fmt.Sprintf(`
[approval]
mode = "yolo"

[[hooks.PreToolUse]]
matcher = "write"
command = "cat > %s"
`, hookOut)
			cfg := scopeConfig(t, p.BaseURL(), extra)
			cfg = enableHooksPlugin(t, cfg)

			ctx := wfcore.WithScopeValue(context.Background(), wfcore.ScopeSessionID, sid)
			ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeWorkspace, ws)
			ctx = wfcore.WithScopeValue(ctx, wfcore.ScopeConfigPath, cfg)
			ctx = wfcore.WithScopeValue(ctx, wfmemory.ScopeMemoryRoot, filepath.Join(ws, "mem"))
			g, err := wfcore.NewResolvedGraph(&wfcore.EnabledPlugins{Preset: "headless", Enable: []wfcore.PluginID{"hooks.claude-compat"}})
			if err != nil {
				errs <- err
				return
			}
			running, err := g.InstantiateContext(ctx)
			if err != nil {
				errs <- fmt.Errorf("%s instantiate: %w", sid, err)
				return
			}
			defer running.Shutdown()
			reg, ok := wfcore.Get[wfcore.ToolRegistry](running.Ctx("tool.registry"))
			if !ok {
				errs <- fmt.Errorf("no registry")
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			res, err := reg.ExecuteBatch(cctx, []wfcore.ToolCall{{
				ID: "c1", Name: "write",
				Args: json.RawMessage(fmt.Sprintf(`{"path":"%s","content":"%s"}`, filepath.Join(ws, "mine.txt"), sid)),
			}})
			if err != nil {
				errs <- fmt.Errorf("%s execute: %w", sid, err)
				return
			}
			if len(res) == 0 || res[0].IsError {
				msg := ""
				if len(res) > 0 {
					msg = res[0].Content
				}
				errs <- fmt.Errorf("%s write result error: %s", sid, msg)
				return
			}
			content, err := os.ReadFile(filepath.Join(ws, "mine.txt"))
			if err != nil || string(content) != sid {
				errs <- fmt.Errorf("%s file content mismatch: %q %v", sid, content, err)
				return
			}
			hb, err := os.ReadFile(hookOut)
			if err != nil {
				errs <- fmt.Errorf("%s hook payload missing: %v", sid, err)
				return
			}
			var hp map[string]any
			_ = json.Unmarshal(hb, &hp)
			if hp["session_id"] != sid {
				errs <- fmt.Errorf("%s hook session_id = %v", sid, hp["session_id"])
				return
			}
			if _, err := os.Stat(filepath.Join(sessDir, sid+".db")); err != nil {
				errs <- fmt.Errorf("%s db missing: %v", sid, err)
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	// Root id "must-not-be-used" must never have been created by any graph.
	if _, err := os.Stat(filepath.Join(sessDir, "must-not-be-used.db")); err == nil {
		t.Fatal("env session id leaked into a scoped graph")
	}
}
