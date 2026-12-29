package wfprovider

import (
	"context"
	"os"
	"strings"
)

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
// A custom OPENAI_BASE_URL also probes GET {base}/models and registers the
// remote model ids plus WF_MODEL (0861); a failed probe is non-fatal.
func DiscoverFromEnv(getenv func(string) string) *ProviderConfig {
	if getenv == nil {
		getenv = os.Getenv
	}
	if getenv("WF_NO_AUTODISCOVER") == "1" {
		return nil
	}
	cfg := &ProviderConfig{
		Providers:   map[string]ProviderSpec{},
		ExtraModels: map[string][]string{},
	}
	defaultModel := ""
	firstVendor := ""
	for _, v := range envVendors {
		spec, ok := discoverVendor(v, getenv)
		if !ok {
			continue
		}
		if firstVendor == "" {
			firstVendor = v.name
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
	wfModel := strings.TrimSpace(getenv("WF_MODEL"))
	if wfModel != "" {
		target := wfModelProvider(cfg, firstVendor)
		cfg.DefaultModel = wfModel
		spec := cfg.Providers[target]
		spec.Model = wfModel
		cfg.Providers[target] = spec
		cfg.ExtraModels[target] = appendUnique(nil, wfModel)
	}

	// Only a custom OpenAI-compatible gateway offers a model catalogue worth
	// probing; the official OpenAI default has no base URL override.
	if spec, ok := cfg.Providers["openai"]; ok && spec.BaseURL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), remoteModelsTimeout)
		ids, err := DiscoverRemoteOpenAIModels(ctx, spec.BaseURL, getenv("OPENAI_API_KEY"))
		cancel()
		if err == nil && len(ids) > 0 {
			cfg.ExtraModels["openai"] = appendUnique(cfg.ExtraModels["openai"], ids...)
			// Only override the priority vendor's default when OpenAI leads and
			// its vendor default (gpt-4o) is absent from the gateway catalogue.
			if wfModel == "" && firstVendor == "openai" {
				hasDefault := false
				for _, id := range ids {
					if id == spec.Model {
						hasDefault = true
						break
					}
				}
				if !hasDefault {
					openaiSpec := cfg.Providers["openai"]
					openaiSpec.Model = ids[0]
					cfg.Providers["openai"] = openaiSpec
					cfg.DefaultModel = ids[0]
				}
			}
		}
	}
	return cfg
}

// wfModelProvider picks the provider that should own a WF_MODEL override: a
// custom OpenAI gateway if present, otherwise the highest-priority vendor.
func wfModelProvider(cfg *ProviderConfig, firstVendor string) string {
	if spec, ok := cfg.Providers["openai"]; ok && spec.BaseURL != "" {
		return "openai"
	}
	if firstVendor != "" {
		if _, ok := cfg.Providers[firstVendor]; ok {
			return firstVendor
		}
	}
	for _, v := range envVendors {
		if _, ok := cfg.Providers[v.name]; ok {
			return v.name
		}
	}
	return firstVendor
}

func appendUnique(dst []string, ids ...string) []string {
	seen := make(map[string]bool, len(dst))
	for _, id := range dst {
		seen[id] = true
	}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		dst = append(dst, id)
	}
	return dst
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
