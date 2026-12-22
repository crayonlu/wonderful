package wfprovider

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/pelletier/go-toml/v2"
	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/anthropic"
	"github.com/zendev-sh/goai/provider/openai"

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
}

// ProviderConfig is the provider.goai slice of the config.
type ProviderConfig struct {
	DefaultWire  message.WireFormat      `json:"default_wire"`
	DefaultModel string                  `json:"default_model,omitempty"`
	Providers    map[string]ProviderSpec `json:"providers"`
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
	Kind      string `toml:"kind"`
	BaseURL   string `toml:"base_url"`
	Wire      string `toml:"wire"`
	Model     string `toml:"model"`
	APIKey    any    `toml:"api_key"`
	APIKeyEnv string `toml:"api_key_env"`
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
		}
		if spec.Kind == "" {
			spec.Kind = "openai"
		}
		if spec.Wire == "" {
			spec.Wire = cfg.DefaultWire
		}
		if spec.Wire == "" {
			spec.Wire = message.WireOpenAIChatCompletions
		}
		if spec.Model == "" {
			spec.Model = cfg.DefaultModel
		}
		if !WireSupported(spec.Wire) {
			return nil, errProvider(wfcore.WF2006, "unknown wire_format "+string(spec.Wire))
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
	out := &ProviderConfig{DefaultWire: c.DefaultWire, DefaultModel: c.DefaultModel, Providers: map[string]ProviderSpec{}}
	names := make([]string, 0, len(c.Providers))
	for n := range c.Providers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out.Providers[n] = c.Providers[n]
	}
	return out
}

// InitFromEnv loads WF_CONFIG (if set) and configures the provider plugin using
// the CredentialStore supplied by the credential plugin (never a concrete store).
func InitFromEnv(ctx context.Context, store wfcore.CredentialStore) error {
	path := os.Getenv("WF_CONFIG")
	if path == "" {
		return nil
	}
	cfg, err := LoadProviderConfig(path)
	if err != nil {
		return err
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
	for _, spec := range cfg.Providers {
		ref := spec.Credential
		if ref == "" && spec.APIKeyEnv != "" {
			ref = wfcore.CredentialRef("env:" + spec.APIKeyEnv)
		}
		var key string
		if ref != "" {
			h, err := store.Resolve(ctx, ref)
			if err != nil {
				return err
			}
			key = h.Reveal()
		}
		var lm provider.LanguageModel
		switch spec.Kind {
		case "", "openai":
			lm = buildOpenAI(spec, key)
		case "anthropic":
			lm = buildAnthropic(spec, key)
			if spec.Wire != "" && spec.Wire != message.WireAnthropicMessages {
				return errProvider(wfcore.WF2006, "kind anthropic requires wire anthropic-messages")
			}
		default:
			return errProvider(wfcore.WF2006, "provider kind "+spec.Kind+" is not wired yet (BF-0103-LIVE13)")
		}
		RegisterModel(spec.Model, lm, spec.Wire)
		if spec.Kind == "anthropic" || spec.Wire == message.WireAnthropicMessages {
			registerCountEndpoint(spec.Model, spec.BaseURL, key)
		}
	}
	return nil
}

func buildOpenAI(spec ProviderSpec, key string) provider.LanguageModel {
	opts := []openai.Option{}
	if key != "" {
		opts = append(opts, openai.WithAPIKey(key))
	}
	if spec.BaseURL != "" {
		opts = append(opts, openai.WithBaseURL(spec.BaseURL))
	}
	return openai.Chat(spec.Model, opts...)
}

func buildAnthropic(spec ProviderSpec, key string) provider.LanguageModel {
	opts := []anthropic.Option{}
	if key != "" {
		opts = append(opts, anthropic.WithAPIKey(key))
	}
	if spec.BaseURL != "" {
		opts = append(opts, anthropic.WithBaseURL(spec.BaseURL))
	}
	return anthropic.Chat(spec.Model, opts...)
}
