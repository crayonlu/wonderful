package wfprovider

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// ProviderSpec is one configured provider/model pair. It never contains a
// plaintext secret; only a CredentialRef or an env-var name.
type ProviderSpec struct {
	Name       string               `json:"name"`
	Kind       string               `json:"kind"`
	BaseURL    string               `json:"base_url,omitempty"`
	Wire       message.WireFormat   `json:"wire"`
	Model      string               `json:"model"`
	Credential wfcore.CredentialRef `json:"credential,omitempty"`
	APIKeyEnv  string               `json:"api_key_env,omitempty"`
	// Secrets maps a named secret slot (e.g. bedrock access_key) to a
	// credential ref or "env:NAME". Values never appear here.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Options holds non-secret, kind-specific knobs (region, project, ...).
	Options map[string]any `json:"options,omitempty"`
	// Headers are extra HTTP headers sent with every request.
	Headers map[string]string `json:"headers,omitempty"`
}

// ProviderConfig is the provider.goai slice of the config.
type ProviderConfig struct {
	DefaultWire  message.WireFormat      `json:"default_wire"`
	DefaultModel string                  `json:"default_model,omitempty"`
	Providers    map[string]ProviderSpec `json:"providers"`
	// ExtraModels maps a provider name to additional model IDs sharing its wire
	// and credentials (remote gateway catalogue and WF_MODEL, 0861). Never holds
	// secrets.
	ExtraModels map[string][]string `json:"extra_models,omitempty"`
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Provider struct {
				GoAI rawGoAI `toml:"goai"`
			} `toml:"provider"`
		} `toml:"options"`
	} `toml:"plugins"`
}

type rawGoAI struct {
	DefaultWire  string             `toml:"default_wire"`
	DefaultModel string             `toml:"default_model"`
	Providers    map[string]rawSpec `toml:"providers"`
}

type rawSpec struct {
	Kind      string            `toml:"kind"`
	BaseURL   string            `toml:"base_url"`
	Wire      string            `toml:"wire"`
	Model     string            `toml:"model"`
	APIKey    any               `toml:"api_key"`
	APIKeyEnv string            `toml:"api_key_env"`
	Secrets   map[string]string `toml:"secrets"`
	Options   map[string]any    `toml:"options"`
	Headers   map[string]string `toml:"headers"`
}

// LoadProviderConfig reads the [plugins.options.provider.goai] section.
func LoadProviderConfig(path string) (*ProviderConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	g := raw.Plugins.Options.Provider.GoAI
	cfg := &ProviderConfig{
		DefaultWire:  message.WireFormat(g.DefaultWire),
		DefaultModel: g.DefaultModel,
		Providers:    map[string]ProviderSpec{},
	}
	for name, rs := range g.Providers {
		spec := ProviderSpec{
			Name: name, Kind: rs.Kind, BaseURL: rs.BaseURL, Model: rs.Model,
			Wire: message.WireFormat(rs.Wire), APIKeyEnv: rs.APIKeyEnv,
			Secrets: rs.Secrets, Options: rs.Options, Headers: rs.Headers,
		}
		if spec.Kind == "" {
			spec.Kind = "openai"
		}
		if _, ok := LookupKind(spec.Kind); !ok {
			return nil, &wfcore.WFError{Code: wfcore.WF2006, Op: "unknown_provider_kind",
				Msg:  "unknown provider kind " + spec.Kind,
				Hint: "supported: " + strings.Join(Kinds(), ", ")}
		}
		// An explicit wire is authoritative; otherwise Configure resolves the
		// kind default (with default_wire as an accepted fallback).
		if spec.Wire != "" && !WireSupported(spec.Wire) {
			return nil, errProvider(wfcore.WF2006, "unknown wire_format "+string(spec.Wire))
		}
		if spec.Model == "" {
			spec.Model = cfg.DefaultModel
		}
		switch v := rs.APIKey.(type) {
		case nil:
			// api_key_env or an empty key (e.g. local Ollama) is allowed.
		case string:
			return nil, &wfcore.WFError{Code: wfcore.WF6303, Op: "literal_secret_in_config",
				Msg:  "api_key must be a credential ref or api_key_env, never a literal",
				Hint: "use api_key = { credential = \"provider/main\" }"}
		case map[string]any:
			ref, _ := v["credential"].(string)
			if ref == "" {
				return nil, &wfcore.WFError{Code: wfcore.WF6303, Op: "invalid_api_key_ref",
					Msg:  "api_key table must contain credential = \"<ref>\"",
					Hint: "use api_key = { credential = \"provider/main\" }"}
			}
			spec.Credential = wfcore.CredentialRef(ref)
		default:
			return nil, &wfcore.WFError{Code: wfcore.WF6303, Op: "invalid_api_key_ref",
				Msg: "api_key must be a credential ref table", Hint: "use { credential = \"...\" }"}
		}
		if spec.Credential != "" && spec.APIKeyEnv != "" {
			return nil, &wfcore.WFError{Code: wfcore.WF6303, Op: "ambiguous_secret_source",
				Msg:  "set either api_key.credential or api_key_env, not both",
				Hint: "remove one of them"}
		}
		cfg.Providers[name] = spec
	}
	return cfg, nil
}

// DumpRedacted returns a config safe to paste into an issue. ProviderSpec only
// holds refs/env names, so no secret bytes are present by construction.
func (c *ProviderConfig) DumpRedacted() *ProviderConfig {
	out := &ProviderConfig{
		DefaultWire: c.DefaultWire, DefaultModel: c.DefaultModel,
		Providers: map[string]ProviderSpec{}, ExtraModels: map[string][]string{},
	}
	names := make([]string, 0, len(c.Providers))
	for n := range c.Providers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out.Providers[n] = c.Providers[n]
	}
	extraNames := make([]string, 0, len(c.ExtraModels))
	for n := range c.ExtraModels {
		extraNames = append(extraNames, n)
	}
	sort.Strings(extraNames)
	for _, n := range extraNames {
		out.ExtraModels[n] = append([]string(nil), c.ExtraModels[n]...)
	}
	return out
}

// InitFromEnv loads WF_CONFIG (if set) and configures the provider plugin using
// the CredentialStore supplied by the credential plugin (never a concrete store).
// Explicit config is authoritative: DiscoverFromEnv only runs when the loaded
// config has zero providers, and WF_NO_AUTODISCOVER=1 disables that fallback.
func InitFromEnv(ctx context.Context, store wfcore.CredentialStore) error {
	path := wfcore.ScopeString(ctx, wfcore.ScopeConfigPath, "WF_CONFIG")
	var cfg *ProviderConfig
	if path != "" {
		loaded, err := LoadProviderConfig(path)
		if err != nil {
			return err
		}
		cfg = loaded
	} else {
		cfg = &ProviderConfig{Providers: map[string]ProviderSpec{}}
	}
	if len(cfg.Providers) == 0 {
		cfg = DiscoverFromEnv(os.Getenv)
	}
	if cfg == nil || len(cfg.Providers) == 0 {
		return nil
	}
	if store == nil {
		return &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_store_missing",
			Msg:  "provider config needs a CredentialStore but none is enabled",
			Hint: "enable credentials.file (and provide WF_CREDENTIALS_PATH if needed)"}
	}
	return Configure(ctx, cfg, store)
}

// Configure resolves credentials through the store and builds the goai model
// registry. It never logs or returns the secret.
func Configure(ctx context.Context, cfg *ProviderConfig, store wfcore.CredentialStore) error {
	if cfg == nil {
		return nil
	}
	names := make([]string, 0, len(cfg.Providers))
	for n := range cfg.Providers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		spec := cfg.Providers[name]
		info, ok := LookupKind(spec.Kind)
		if !ok {
			return &wfcore.WFError{Code: wfcore.WF2006, Op: "unknown_provider_kind",
				Msg:  "unknown provider kind " + spec.Kind,
				Hint: "supported: " + strings.Join(Kinds(), ", ")}
		}
		wire, err := info.resolveWireWithDefault(spec, cfg.DefaultWire)
		if err != nil {
			return err
		}
		primary := spec.Credential
		if primary == "" && spec.APIKeyEnv != "" {
			primary = wfcore.CredentialRef("env:" + spec.APIKeyEnv)
		}
		key, err := resolveCredential(ctx, store, primary)
		if err != nil {
			return err
		}
		secrets := make(map[string]string, len(spec.Secrets))
		for slot, ref := range spec.Secrets {
			v, err := resolveCredential(ctx, store, wfcore.CredentialRef(ref))
			if err != nil {
				return err
			}
			secrets[slot] = v
		}
		// Pass the resolved wire to the builder so a kind can choose its
		// adapter (e.g. google-generative-ai vs google-interactions).
		spec.Wire = wire
		if err := info.Validate(BuildInput{Spec: spec, Key: key, Secrets: secrets}); err != nil {
			return err
		}
		if err := registerOneModel(spec.Model, spec, info, key, secrets, wire); err != nil {
			return err
		}
		// Remote catalogue IDs and WF_MODEL share this provider's wire and key.
		for _, id := range cfg.ExtraModels[name] {
			if id == "" || id == spec.Model {
				continue
			}
			if err := registerOneModel(id, spec, info, key, secrets, wire); err != nil {
				// Untrusted remote IDs must not abort startup.
				continue
			}
		}
	}
	return nil
}

func registerOneModel(id string, spec ProviderSpec, info *KindInfo, key string, secrets map[string]string, wire message.WireFormat) error {
	inSpec := spec
	inSpec.Model = id
	lm, err := info.Build(BuildInput{Spec: inSpec, Key: key, Secrets: secrets})
	if err != nil {
		return err
	}
	RegisterModel(id, lm, wire)
	// Prompt caching is on by default on the Anthropic wire; a vendor gateway
	// that rejects cache_control can turn the breakpoints off explicitly.
	if v, _ := spec.Options["prompt_cache"].(string); v == "off" {
		SetPromptCacheDisabled(id, true)
	}
	// Anthropic-wire endpoints expose POST /v1/messages/count_tokens.
	if info.AcceptsWire(message.WireAnthropicMessages) && wire == message.WireAnthropicMessages {
		registerCountEndpoint(id, spec.BaseURL, key)
	}
	return nil
}

// resolveCredential returns the secret for a ref, or "" when there is no ref.
func resolveCredential(ctx context.Context, store wfcore.CredentialStore, ref wfcore.CredentialRef) (string, error) {
	if ref == "" {
		return "", nil
	}
	if store == nil {
		return "", &wfcore.WFError{Code: wfcore.WF6300, Op: "credential_store_missing",
			Msg:  "provider config needs a CredentialStore but none is enabled",
			Hint: "enable credentials.file (and provide WF_CREDENTIALS_PATH if needed)"}
	}
	h, err := store.Resolve(ctx, ref)
	if err != nil {
		return "", err
	}
	return h.Reveal(), nil
}

// resolveWireWithDefault applies the config-wide default_wire only when the
// kind can speak it, so a global default cannot force an incompatible wire.
func (k *KindInfo) resolveWireWithDefault(spec ProviderSpec, fallback message.WireFormat) (message.WireFormat, error) {
	if spec.Wire == "" && fallback != "" && k.AcceptsWire(fallback) {
		spec.Wire = fallback
	}
	return k.ResolveWire(spec)
}
