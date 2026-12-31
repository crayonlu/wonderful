package wfprovider_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

func TestDiscoverFromEnvPrecedenceAndOverrides(t *testing.T) {
	env := map[string]string{
		"ANTHROPIC_API_KEY":  "sk-anthropic-secret",
		"ANTHROPIC_BASE_URL": "https://anthropic.example.test",
		"OPENAI_API_KEY":     "sk-openai-secret",
		"OPENAI_BASE_URL":    "https://openai.example.test/v1",
		"DEEPSEEK_API_KEY":   "sk-deepseek-secret",
		"GEMINI_API_KEY":     "sk-gemini-secret",
		"OPENROUTER_API_KEY": "sk-openrouter-secret",
		"XAI_API_KEY":        "sk-xai-secret",
		"OLLAMA_HOST":        "http://127.0.0.1:11434",
	}
	getenv := func(k string) string { return env[k] }

	cfg := wfprovider.DiscoverFromEnv(getenv)
	if cfg == nil {
		t.Fatal("expected discovered config")
	}
	if len(cfg.Providers) != 7 {
		t.Fatalf("providers = %d, want 7: %+v", len(cfg.Providers), cfg.Providers)
	}
	// Fixed priority: Anthropic first.
	if cfg.DefaultModel != "claude-sonnet-4-5" {
		t.Fatalf("default_model = %q, want claude-sonnet-4-5", cfg.DefaultModel)
	}
	want := map[string]struct{ kind, model, keyEnv, baseURL string }{
		"anthropic":  {"anthropic", "claude-sonnet-4-5", "ANTHROPIC_API_KEY", "https://anthropic.example.test"},
		"openai":     {"openai", "gpt-4o", "OPENAI_API_KEY", "https://openai.example.test/v1"},
		"deepseek":   {"deepseek", "deepseek-chat", "DEEPSEEK_API_KEY", ""},
		"google":     {"google", "gemini-2.5-pro", "GEMINI_API_KEY", ""},
		"openrouter": {"openrouter", "anthropic/claude-sonnet-4.5", "OPENROUTER_API_KEY", ""},
		"xai":        {"xai", "grok-3", "XAI_API_KEY", ""},
		"ollama":     {"ollama", "qwen2.5-coder", "", "http://127.0.0.1:11434"},
	}
	for name, w := range want {
		spec, ok := cfg.Providers[name]
		if !ok {
			t.Fatalf("missing provider %q", name)
		}
		if spec.Kind != w.kind || spec.Model != w.model || spec.APIKeyEnv != w.keyEnv || spec.BaseURL != w.baseURL {
			t.Fatalf("provider %s = %+v, want %+v", name, spec, w)
		}
		if _, ok := wfprovider.LookupKind(spec.Kind); !ok {
			t.Fatalf("kind %q is not registered", spec.Kind)
		}
	}
	// Zero plaintext secrets: only env var names may appear in the serialized config.
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range env {
		if strings.HasSuffix(k, "_API_KEY") && strings.Contains(string(b), v) {
			t.Fatalf("config leaked plaintext secret from %s", k)
		}
	}
	// Every discovered kind must build cleanly through the real Configure path.
	store := mapStore{m: map[wfcore.CredentialRef]string{}}
	for k, v := range env {
		if strings.HasSuffix(k, "_API_KEY") {
			store.m[wfcore.CredentialRef("env:"+k)] = v
		}
	}
	wfprovider.ResetModelsForTest()
	defer wfprovider.ResetModelsForTest()
	if err := wfprovider.Configure(context.Background(), cfg, store); err != nil {
		t.Fatalf("Configure(discovered) = %v", err)
	}

	// WF_MODEL overrides DefaultModel; GOOGLE_API_KEY is a Gemini fallback.
	env = map[string]string{
		"WF_MODEL":        "custom/model",
		"GOOGLE_API_KEY":  "sk-google-secret",
		"GOOGLE_BASE_URL": "https://google.example.test",
	}
	cfg = wfprovider.DiscoverFromEnv(getenv)
	if cfg == nil || cfg.DefaultModel != "custom/model" || len(cfg.Providers) != 1 {
		t.Fatalf("WF_MODEL/GOOGLE_API_KEY override = %+v", cfg)
	}
	if g := cfg.Providers["google"]; g.APIKeyEnv != "GOOGLE_API_KEY" || g.BaseURL != "https://google.example.test" {
		t.Fatalf("google fallback = %+v", g)
	}

	// Opt-out and empty environment.
	env["WF_NO_AUTODISCOVER"] = "1"
	if got := wfprovider.DiscoverFromEnv(getenv); got != nil {
		t.Fatalf("WF_NO_AUTODISCOVER=1 returned %+v", got)
	}
	env = map[string]string{"WF_NO_AUTODISCOVER": "1"}
	if got := wfprovider.DiscoverFromEnv(getenv); got != nil {
		t.Fatalf("empty env returned %+v", got)
	}
}

// registeredModel checks the provider registry without sending a request: a
// cancelled context short-circuits Stream after the model lookup.
func registeredModel(id string) bool {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := wfprovider.New().(wfcore.Provider).Stream(ctx, &wfcore.Request{Model: id})
	return err != nil && !strings.Contains(err.Error(), "unknown model")
}

func isolateDiscoverEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL",
		"OPENAI_API_KEY", "OPENAI_BASE_URL",
		"DEEPSEEK_API_KEY", "DEEPSEEK_BASE_URL",
		"GEMINI_API_KEY", "GEMINI_BASE_URL",
		"GOOGLE_API_KEY", "GOOGLE_BASE_URL",
		"OPENROUTER_API_KEY", "OPENROUTER_BASE_URL",
		"XAI_API_KEY", "XAI_BASE_URL",
		"OLLAMA_HOST", "WF_MODEL",
	} {
		t.Setenv(k, "")
	}
}

func TestExplicitConfigWinsOverAutoDiscover(t *testing.T) {
	isolateDiscoverEnv(t)
	path := writeProviderConfig(t, `
[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "qiniu/conatus-free"

[plugins.options.provider.goai.providers.qiniu]
kind = "openai"
base_url = "https://api.example.test/v1"
model = "qiniu/conatus-free"
api_key_env = "WF_FAKE_KEY"
`)
	t.Setenv("WF_CONFIG", path)
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("ANTHROPIC_API_KEY", "sk-anthropic-secret")
	t.Setenv("OPENAI_API_KEY", "sk-openai-secret")
	t.Setenv("WF_NO_AUTODISCOVER", "")

	store := mapStore{m: map[wfcore.CredentialRef]string{
		"env:WF_FAKE_KEY":       "test-key",
		"env:ANTHROPIC_API_KEY": "sk-anthropic-secret",
		"env:OPENAI_API_KEY":    "sk-openai-secret",
	}}
	wfprovider.ResetModelsForTest()
	defer wfprovider.ResetModelsForTest()
	if err := wfprovider.InitFromEnv(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if !registeredModel("qiniu/conatus-free") {
		t.Fatal("explicit provider was not configured")
	}
	if registeredModel("gpt-4o") || registeredModel("claude-sonnet-4-5") {
		t.Fatal("auto-discovered providers overwrote explicit config")
	}

	// A config with zero providers falls back to env discovery.
	empty := writeProviderConfig(t, "[plugins]\npreset = \"headless\"\n")
	t.Setenv("WF_CONFIG", empty)
	wfprovider.ResetModelsForTest()
	if err := wfprovider.InitFromEnv(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if !registeredModel("claude-sonnet-4-5") || !registeredModel("gpt-4o") {
		t.Fatal("expected env discovery when config has no providers")
	}

	// WF_NO_AUTODISCOVER=1 disables the fallback cleanly.
	t.Setenv("WF_NO_AUTODISCOVER", "1")
	wfprovider.ResetModelsForTest()
	if err := wfprovider.InitFromEnv(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if registeredModel("gpt-4o") {
		t.Fatal("auto-discovery ran despite WF_NO_AUTODISCOVER=1")
	}
}
