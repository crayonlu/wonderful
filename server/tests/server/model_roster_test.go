package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/store"
	"github.com/crayonlu/wonderful/server/transport"
)

func writeHomeConfig(t *testing.T, home, baseURL, defaultModel, extraProvider string) string {
	t.Helper()
	dir := filepath.Join(home, ".wonderful")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	body := `[plugins]
preset = "headless"
enable = ["approval.policy", "subagent.inproc"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "` + defaultModel + `"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = "` + baseURL + `"
model = "` + defaultModel + `"
api_key_env = "WF_FAKE_KEY"

[approval]
mode = "yolo"
` + extraProvider
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// startCustomHarness is newHarness without forcing ConfigPath/DefaultModel, so
// tests can exercise the empty-config fallback to ~/.wonderful/config.toml.
func startCustomHarness(t *testing.T, opts app.Options) *harness {
	t.Helper()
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
	opts.SessionDir = sessions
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
		socket: socket, sessions: sessions, store: ws, cfg: opts.ConfigPath, cancel: cancel}
	t.Cleanup(func() {
		cancel()
		ts.Close()
		ts.Wait()
		_ = ws.Close()
	})
	return h
}

func rosterModelID(t *testing.T, h *harness, sid string) string {
	t.Helper()
	e, ok := findRosterEntry(t, h.srv, sid)
	if !ok {
		t.Fatalf("roster missing session %s", sid)
	}
	return e.ModelID
}

func TestSessionNewRosterCarriesResolvedDefaultModel(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "model-default")
	if got := rosterModelID(t, h, sid); got != "fake/model" {
		t.Fatalf("session/new roster modelId = %q, want fake/model", got)
	}
}

func TestSessionNewUsesHomeConfigWhenServerHasNoConfigFlag(t *testing.T) {
	sandbox(t)
	p := wftestkit.StartFakeProvider(t)
	home := os.Getenv("HOME")
	writeHomeConfig(t, home, p.BaseURL(), "home/conatus-free", "")
	h := startCustomHarness(t, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "home-cfg")
	if got := rosterModelID(t, h, sid); got != "home/conatus-free" {
		t.Fatalf("session/new roster modelId = %q, want home/conatus-free", got)
	}

	raw, perr := opCall(c, "", "model.list", map[string]any{})
	if perr != nil {
		t.Fatalf("model.list: %+v", perr)
	}
	if !containsJSONString(raw, "home/conatus-free") {
		t.Fatalf("model.list without session missed home config models: %s", raw)
	}
}

func TestExplicitConfigPathWinsOverHomeConfig(t *testing.T) {
	sandbox(t)
	p := wftestkit.StartFakeProvider(t)
	home := os.Getenv("HOME")
	writeHomeConfig(t, home, p.BaseURL(), "home/ignored", "")
	explicit := writeServerConfig(t, p.BaseURL(), "")
	h := startCustomHarness(t, app.Options{ConfigPath: explicit, DefaultModel: "fake/model"})
	c := h.dial(nil)
	sid := h.newSession(c, "explicit-cfg")
	if got := rosterModelID(t, h, sid); got != "fake/model" {
		t.Fatalf("explicit config roster modelId = %q, want fake/model", got)
	}
	raw, perr := opCall(c, sid, "model.list", map[string]any{})
	if perr != nil {
		t.Fatalf("model.list: %+v", perr)
	}
	if containsJSONString(raw, "home/ignored") {
		t.Fatalf("explicit ConfigPath leaked home config models: %s", raw)
	}
}

func TestEmptyHomeDoesNotInventUserConfig(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	raw, perr := opCall(c, "", "model.list", map[string]any{})
	if perr != nil {
		t.Fatalf("model.list: %+v", perr)
	}
	if containsJSONString(raw, "home/conatus-free") {
		t.Fatalf("empty temp HOME picked up a user config model: %s", raw)
	}
	if !containsJSONString(raw, "fake/model") {
		t.Fatalf("model.list missing harness default fake/model: %s", raw)
	}
}

func TestLoadAndResumeRestoreRosterModelID(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "reload-model")
	if _, perr := opCall(c, sid, "model.set", map[string]any{"model": "picked/model"}); perr != nil {
		t.Fatalf("model.set: %+v", perr)
	}
	if got := rosterModelID(t, h, sid); got != "picked/model" {
		t.Fatalf("roster modelId after model.set = %q, want picked/model", got)
	}

	c.mustCall("session/close", map[string]any{"sessionId": sid})
	c.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	if got := rosterModelID(t, h, sid); got != "picked/model" {
		t.Fatalf("session/load roster modelId = %q, want picked/model", got)
	}

	c.mustCall("session/close", map[string]any{"sessionId": sid})
	c.mustCall("session/resume", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	if got := rosterModelID(t, h, sid); got != "picked/model" {
		t.Fatalf("session/resume roster modelId = %q, want picked/model", got)
	}
}

func TestWFConfigWinsOverDeepSeekEnvOnSessionNew(t *testing.T) {
	sandbox(t)
	p := wftestkit.StartFakeProvider(t)
	t.Setenv("DEEPSEEK_API_KEY", "sk-deepseek-should-not-win")
	cfg := filepath.Join(t.TempDir(), "wf-int.toml")
	body := `[plugins]
preset = "headless"
enable = ["approval.policy", "subagent.inproc"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "qiniu/qiniu/conatus-free"

[plugins.options.provider.goai.providers.magpie]
kind = "compat"
wire = "openai-completions"
base_url = "` + p.BaseURL() + `"
model = "qiniu/qiniu/conatus-free"
api_key_env = "WF_FAKE_KEY"

[approval]
mode = "yolo"
`
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfg)
	// Spawn-style: no --config / --model flags. Server must still read WF_CONFIG.
	h := startCustomHarness(t, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "wf-config-wins")
	if got := rosterModelID(t, h, sid); got != "qiniu/qiniu/conatus-free" {
		t.Fatalf("session/new roster modelId = %q, want qiniu/qiniu/conatus-free (WF_CONFIG must beat DEEPSEEK_API_KEY)", got)
	}
}

func TestHomeConfigWinsOverDeepSeekEnvWhenWFConfigUnset(t *testing.T) {
	sandbox(t)
	p := wftestkit.StartFakeProvider(t)
	t.Setenv("DEEPSEEK_API_KEY", "sk-deepseek-should-not-win")
	t.Setenv("WF_CONFIG", "")
	home := os.Getenv("HOME")
	writeHomeConfig(t, home, p.BaseURL(), "qiniu/qiniu/conatus-free", "")
	h := startCustomHarness(t, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "home-beats-deepseek")
	if got := rosterModelID(t, h, sid); got != "qiniu/qiniu/conatus-free" {
		t.Fatalf("session/new roster modelId = %q, want qiniu/qiniu/conatus-free (home config must beat DEEPSEEK_API_KEY)", got)
	}
}

func TestWFHomeConfigFallbackForModelList(t *testing.T) {
	sandbox(t)
	p := wftestkit.StartFakeProvider(t)
	wfHome := t.TempDir()
	body := `[plugins.options.provider.goai]
default_model = "wfhome/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = "` + p.BaseURL() + `"
model = "wfhome/model"
api_key_env = "WF_FAKE_KEY"
`
	if err := os.WriteFile(filepath.Join(wfHome, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_HOME", wfHome)
	h := startCustomHarness(t, app.Options{DefaultModel: ""})
	c := h.dial(nil)
	raw, perr := opCall(c, "", "model.list", map[string]any{})
	if perr != nil {
		t.Fatalf("model.list: %+v", perr)
	}
	if !containsJSONString(raw, "wfhome/model") {
		t.Fatalf("model.list missed $WF_HOME/config.toml models: %s", raw)
	}
}

func containsJSONString(raw json.RawMessage, want string) bool {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	return jsonContains(v, want)
}

func jsonContains(v any, want string) bool {
	switch x := v.(type) {
	case string:
		return x == want
	case []any:
		for _, item := range x {
			if jsonContains(item, want) {
				return true
			}
		}
	case map[string]any:
		for _, item := range x {
			if jsonContains(item, want) {
				return true
			}
		}
	}
	return false
}
