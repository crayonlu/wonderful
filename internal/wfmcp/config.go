package wfmcp

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfoauth"
)

// PoolConfig is the `[mcp]` table plus its `[[mcp.servers]]` entries.
type PoolConfig struct {
	Settings
	Servers []ServerSpec
	// Store persists OAuth tokens (issue 0604). Nil means OAuth servers fail
	// closed with WF6600 rather than silently running unauthenticated.
	Store wfcore.CredentialStore
	// OAuth supplies the interactive hooks. A headless host leaves them nil and
	// the flow fails with WF6605 telling the user to run `wf mcp auth`.
	OAuth OAuthHooks
}

// OAuthHooks are the interactive parts of the authorization-code flow.
type OAuthHooks struct {
	OpenURL  func(string) error
	ReadCode func(ctx context.Context, authURL string) (string, error)
}

// Settings are the tunable knobs of the `[mcp]` table. Zero means "default".
type Settings struct {
	ReconnectInitialMS  int
	ReconnectMaxMS      int
	ReconnectRetries    int
	StdioConcurrency    int
	HTTPConcurrency     int
	DescriptionMaxChars int
	OutputShapingBytes  int
}

// toConfig fills the zero values of Settings from DefaultConfig.
func (s Settings) toConfig() Config {
	c := DefaultConfig()
	if s.ReconnectInitialMS > 0 {
		c.ReconnectInitial = time.Duration(s.ReconnectInitialMS) * time.Millisecond
	}
	if s.ReconnectMaxMS > 0 {
		c.ReconnectMax = time.Duration(s.ReconnectMaxMS) * time.Millisecond
	}
	if s.ReconnectRetries > 0 {
		c.ReconnectRetries = s.ReconnectRetries
	}
	if s.StdioConcurrency > 0 {
		c.StdioConcurrency = s.StdioConcurrency
	}
	if s.HTTPConcurrency > 0 {
		c.HTTPConcurrency = s.HTTPConcurrency
	}
	if s.DescriptionMaxChars > 0 {
		c.DescriptionMax = s.DescriptionMaxChars
	}
	if s.OutputShapingBytes > 0 {
		c.OutputShaping = s.OutputShapingBytes
	}
	return c
}

// ServerSpec is one `[[mcp.servers]]` entry.
type ServerSpec struct {
	Name    string
	Command string
	Args    []string
	Env     []string
	URL     string
	// BearerEnv names an environment variable holding the token. The value is
	// never written to config, only read at use time.
	BearerEnv string
	// Headers are static request headers (non-secret values).
	Headers map[string]string
	// HeaderEnv maps a header name to an environment variable holding its value.
	HeaderEnv map[string]string
	// OAuthCredential, when set, enables the OAuth 2.1 flow and names the
	// credential slot the token blob is stored in (issue 0604).
	OAuthCredential string
}

// Spec turns a ServerSpec into a transport Spec. OAuth is not wired here; a
// caller that has a credential store uses SpecWithStore.
func (s ServerSpec) Spec() (Spec, error) {
	return s.SpecWithStore(nil, OAuthHooks{})
}

// SpecWithStore is Spec plus OAuth credential resolution.
func (s ServerSpec) SpecWithStore(store wfcore.CredentialStore, hooks OAuthHooks) (Spec, error) {
	if s.Name == "" {
		return Spec{}, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config", Msg: "a server needs a name"}
	}
	if s.Command == "" && s.URL == "" {
		return Spec{}, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config",
			Msg: s.Name + " needs a command or a url"}
	}
	spec := Spec{Name: s.Name, Kind: KindStdio, Command: s.Command, Args: s.Args, Env: s.Env, URL: s.URL,
		Headers: s.Headers, HeaderEnv: s.HeaderEnv}
	if s.URL != "" {
		spec.Kind = KindHttp
	}
	if s.BearerEnv != "" {
		name := s.BearerEnv
		spec.Auth = func(context.Context) (string, error) {
			v := os.Getenv(name)
			if v == "" {
				return "", fmt.Errorf("bearer env %s is unset", name)
			}
			return v, nil
		}
	}
	if s.OAuthCredential != "" {
		if s.BearerEnv != "" {
			return Spec{}, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config",
				Msg:  s.Name + " sets both bearer_env and oauth",
				Hint: "use one auth mode per server"}
		}
		if store == nil {
			return Spec{}, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config",
				Msg:  s.Name + " uses oauth but no credential store is enabled",
				Hint: "enable credentials.file"}
		}
		auth, err := wfoauth.Source(context.Background(), wfoauth.Config{
			ServerURL:  s.URL,
			ClientName: "wonderful",
			OpenURL:    hooks.OpenURL,
			ReadCode:   hooks.ReadCode,
			Store:      store,
			Ref:        wfcore.CredentialRef(s.OAuthCredential),
		})
		if err != nil {
			return Spec{}, err
		}
		spec.Auth = auth
	}
	return spec, nil
}

// LoadConfig reads the `[mcp]` section of a TOML file. A missing file is an
// empty configuration, so the plugin can always be enabled.
func LoadConfig(path string) (PoolConfig, error) {
	settings := Settings{}
	cfg := PoolConfig{Settings: settings}
	if path == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	var root map[string]any
	if err := toml.Unmarshal(b, &root); err != nil {
		return cfg, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config",
			Msg: "parse " + path + ": invalid TOML"}
	}
	section, ok := root["mcp"].(map[string]any)
	if !ok {
		return cfg, nil
	}
	applySettings(&settings, section)
	cfg.Settings = settings
	raw, ok := section["servers"].([]any)
	if !ok {
		return cfg, nil
	}
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cfg.Servers = append(cfg.Servers, ServerSpec{
			Name:      stringOf(entry, "name"),
			Command:   stringOf(entry, "command"),
			URL:       stringOf(entry, "url"),
			BearerEnv: stringOf(entry, "bearer_env"),
			Args:      stringSlice(entry["args"]),
			Env:       stringSlice(entry["env"]),
			Headers:   stringMap(entry["headers"]),
			HeaderEnv: stringMap(entry["header_env"]),

			OAuthCredential: oauthRef(entry["oauth"]),
		})
	}
	return cfg, nil
}

func applySettings(cfg *Settings, section map[string]any) {
	for key, dst := range map[string]*int{
		"reconnect_initial_ms":  &cfg.ReconnectInitialMS,
		"reconnect_max_ms":      &cfg.ReconnectMaxMS,
		"reconnect_max_retries": &cfg.ReconnectRetries,
		"stdio_concurrency":     &cfg.StdioConcurrency,
		"http_concurrency":      &cfg.HTTPConcurrency,
		"description_max_chars": &cfg.DescriptionMaxChars,
		"output_shaping_bytes":  &cfg.OutputShapingBytes,
	} {
		if n, ok := asInt(section[key]); ok {
			*dst = n
		}
	}
}

func stringOf(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func stringSlice(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// stringMap accepts a TOML subtable as header name -> value. Non-string
// entries are dropped: a header value is either text or a secret reference,
// and a secret goes through header_env or bearer_env, never a literal.
func stringMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, val := range m {
		s, ok := val.(string)
		if !ok || s == "" {
			continue
		}
		out[k] = s
	}
	return out
}

// oauthRef reads `oauth = { credential = "..." }`.
func oauthRef(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	s, _ := m["credential"].(string)
	return s
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int64:
		return int(n), true
	case int:
		return n, true
	case float64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		return i, err == nil
	}
	return 0, false
}
