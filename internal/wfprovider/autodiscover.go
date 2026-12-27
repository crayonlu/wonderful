package wfprovider

import "os"

// envVendor describes one deterministic vendor probe. The order is the fixed
// priority used for DefaultModel; every present vendor is registered so all
// discovered models remain switchable (e.g. via /model).
type envVendor struct {
	name       string
	keyEnv     string
	baseURLEnv string
	kind       string
	model      string
}

var envVendors = []envVendor{
	{name: "anthropic", keyEnv: "ANTHROPIC_API_KEY", baseURLEnv: "ANTHROPIC_BASE_URL",
		kind: "anthropic", model: "claude-sonnet-4-5"},
	{name: "openai", keyEnv: "OPENAI_API_KEY", baseURLEnv: "OPENAI_BASE_URL",
		kind: "openai", model: "gpt-4o"},
	{name: "deepseek", keyEnv: "DEEPSEEK_API_KEY", baseURLEnv: "DEEPSEEK_BASE_URL",
		kind: "deepseek", model: "deepseek-chat"},
	{name: "google", keyEnv: "GEMINI_API_KEY", baseURLEnv: "GEMINI_BASE_URL",
		kind: "google", model: "gemini-2.5-pro"},
	{name: "openrouter", keyEnv: "OPENROUTER_API_KEY", baseURLEnv: "OPENROUTER_BASE_URL",
		kind: "openrouter", model: "anthropic/claude-sonnet-4.5"},
	{name: "xai", keyEnv: "XAI_API_KEY", baseURLEnv: "XAI_BASE_URL",
		kind: "xai", model: "grok-3"},
	{name: "ollama", keyEnv: "OLLAMA_HOST", baseURLEnv: "OLLAMA_HOST",
		kind: "ollama", model: "qwen2.5-coder"},
}

// DiscoverFromEnv derives a zero-config ProviderConfig from standard vendor
// environment variables. It returns nil when no vendor is present or when
// WF_NO_AUTODISCOVER=1 disables discovery. Explicit config.toml always wins:
// callers only invoke this when the explicit config has zero providers.
//
// Generated specs contain only APIKeyEnv (never a plaintext secret), so the
// 0505 credential red line holds. Optional *_BASE_URL overrides a vendor
// endpoint; WF_MODEL overrides DefaultModel; OLLAMA_HOST sets the base URL.
func DiscoverFromEnv(getenv func(string) string) *ProviderConfig {
	if getenv == nil {
		getenv = os.Getenv
	}
	if getenv("WF_NO_AUTODISCOVER") == "1" {
		return nil
	}
	cfg := &ProviderConfig{Providers: map[string]ProviderSpec{}}
	defaultModel := ""
	for _, v := range envVendors {
		spec, ok := discoverVendor(v, getenv)
		if !ok {
			continue
		}
		if defaultModel == "" {
			defaultModel = spec.Model
		}
		cfg.Providers[spec.Name] = spec
	}
	if len(cfg.Providers) == 0 {
		return nil
	}
	cfg.DefaultModel = defaultModel
	if m := getenv("WF_MODEL"); m != "" {
		cfg.DefaultModel = m
	}
	return cfg
}

func discoverVendor(v envVendor, getenv func(string) string) (ProviderSpec, bool) {
	keyEnv, baseURLEnv := v.keyEnv, v.baseURLEnv
	if v.kind == "google" && getenv("GEMINI_API_KEY") == "" {
		keyEnv, baseURLEnv = "GOOGLE_API_KEY", "GOOGLE_BASE_URL"
	}
	if getenv(keyEnv) == "" {
		return ProviderSpec{}, false
	}
	info, ok := LookupKind(v.kind)
	if !ok {
		return ProviderSpec{}, false
	}
	spec := ProviderSpec{
		Name:  v.name,
		Kind:  info.Kind,
		Wire:  info.DefaultWire,
		Model: v.model,
	}
	// Ollama is a local server and its kind does not require a secret.
	if v.kind != "ollama" {
		spec.APIKeyEnv = keyEnv
	}
	base := getenv(baseURLEnv)
	if base == "" && v.kind == "google" {
		base = getenv("GEMINI_BASE_URL")
		if base == "" {
			base = getenv("GOOGLE_BASE_URL")
		}
	}
	if base != "" {
		spec.BaseURL = base
	}
	return spec, true
}
