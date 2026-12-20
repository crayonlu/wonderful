package wfweb

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is the fetch half of tool.web.
type Config struct {
	SSRFPolicy        string
	AllowLocal        bool
	AllowedDomains    []string
	MaxURLLength      int
	MaxRedirects      int
	Timeout           time.Duration
	MaxContentLength  int64
	MaxMarkdownLength int
	ContextPct        float64
	CacheTTL          time.Duration
	MaxCacheEntries   int
	UserAgent         string
	Search            SearchConfig
}

// SearchConfig holds the generic provider table. Providers are keyed by name;
// Default selects one when several are configured.
type SearchConfig struct {
	Default   string
	Providers map[string]SearchProviderSpec
}

// SearchProviderSpec is a fully normalized, vendor-neutral HTTP search adapter.
type SearchProviderSpec struct {
	Name         string
	Endpoint     string
	Method       string
	Mode         string // query | json | form
	QueryField   string
	LimitField   string
	DomainsField string
	Static       map[string]string
	AuthIn       string // "" | header | bearer | query | body
	AuthName     string
	AuthPrefix   string
	Credential   wfcore.CredentialRef
	APIKeyEnv    string
	ResultsPath  string
	TitlePath    []string
	URLPath      []string
	SnippetPath  []string
	AnswerPath   string
	AllowLocal   bool
	Timeout      time.Duration
	MaxResults   int
}

// DefaultConfig returns the fail-closed defaults from issue 0307.
func DefaultConfig() Config {
	return Config{
		SSRFPolicy:        "block_non_public",
		MaxURLLength:      2000,
		MaxRedirects:      10,
		Timeout:           60 * time.Second,
		MaxContentLength:  10 << 20,
		MaxMarkdownLength: 100_000,
		ContextPct:        0.03,
		CacheTTL:          15 * time.Minute,
		MaxCacheEntries:   128,
		UserAgent:         fmt.Sprintf("wonderful/%d (+https://github.com/crayonlu/wonderful)", wfcore.PluginABI),
		Search:            SearchConfig{Providers: map[string]SearchProviderSpec{}},
	}
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Tool struct {
				Web rawWeb `toml:"web"`
			} `toml:"tool"`
		} `toml:"options"`
	} `toml:"plugins"`
}

type rawWeb struct {
	SSRFPolicy        string    `toml:"ssrf_policy"`
	AllowLocal        bool      `toml:"allow_local"`
	AllowedDomains    []string  `toml:"allowed_domains"`
	MaxURLLength      int       `toml:"max_url_length"`
	MaxRedirects      int       `toml:"max_redirects"`
	TimeoutMS         int       `toml:"timeout_ms"`
	MaxContentLength  int64     `toml:"max_content_length"`
	MaxMarkdownLength int       `toml:"max_markdown_length"`
	ContextPct        float64   `toml:"context_pct"`
	CacheTTLSeconds   int       `toml:"cache_ttl_secs"`
	MaxCacheEntries   int       `toml:"max_cache_entries"`
	UserAgent         string    `toml:"user_agent"`
	Search            rawSearch `toml:"search"`
}

type rawSearch struct {
	Default   string                 `toml:"default"`
	Providers map[string]rawProvider `toml:"providers"`
}

type rawProvider struct {
	Endpoint    string     `toml:"endpoint"`
	Method      string     `toml:"method"`
	Request     rawRequest `toml:"request"`
	Auth        rawAuth    `toml:"auth"`
	ResultsPath string     `toml:"results_path"`
	TitlePath   any        `toml:"title_path"`
	URLPath     any        `toml:"url_path"`
	SnippetPath any        `toml:"snippet_path"`
	AnswerPath  string     `toml:"answer_path"`
	AllowLocal  bool       `toml:"allow_local"`
	TimeoutMS   int        `toml:"timeout_ms"`
	MaxResults  int        `toml:"max_results"`
}

type rawRequest struct {
	Mode         string         `toml:"mode"`
	QueryField   string         `toml:"query_field"`
	LimitField   string         `toml:"limit_field"`
	DomainsField string         `toml:"domains_field"`
	Static       map[string]any `toml:"static"`
}

type rawAuth struct {
	In         string `toml:"in"`
	Name       string `toml:"name"`
	Prefix     string `toml:"prefix"`
	Credential string `toml:"credential"`
	APIKeyEnv  string `toml:"api_key_env"`
	APIKey     any    `toml:"api_key"`
}

// LoadConfig reads [plugins.options.tool.web] from path. An empty path yields
// defaults (fetch enabled, no search providers).
func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	if path == "" {
		return &cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF1006, Op: "web_config_read",
			Msg: fmt.Sprintf("read config %s: %v", path, err)}
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF1006, Op: "web_config_parse",
			Msg: fmt.Sprintf("parse config %s: %v", path, err)}
	}
	if err := cfg.apply(raw.Plugins.Options.Tool.Web); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) apply(r rawWeb) error {
	if r.SSRFPolicy != "" {
		c.SSRFPolicy = r.SSRFPolicy
	}
	if c.SSRFPolicy != "block_non_public" && c.SSRFPolicy != "allow_local_only" {
		return configErr("unknown ssrf_policy %q", c.SSRFPolicy)
	}
	c.AllowLocal = r.AllowLocal || c.SSRFPolicy == "allow_local_only"
	c.AllowedDomains = normalizeDomains(r.AllowedDomains)
	if r.MaxURLLength > 0 {
		c.MaxURLLength = r.MaxURLLength
	}
	if r.MaxRedirects > 0 {
		c.MaxRedirects = r.MaxRedirects
	}
	if r.TimeoutMS > 0 {
		c.Timeout = time.Duration(r.TimeoutMS) * time.Millisecond
	}
	if r.MaxContentLength > 0 {
		c.MaxContentLength = r.MaxContentLength
	}
	if r.MaxMarkdownLength > 0 {
		c.MaxMarkdownLength = r.MaxMarkdownLength
	}
	if r.ContextPct > 0 {
		c.ContextPct = r.ContextPct
	}
	if r.CacheTTLSeconds > 0 {
		c.CacheTTL = time.Duration(r.CacheTTLSeconds) * time.Second
	}
	if r.MaxCacheEntries > 0 {
		c.MaxCacheEntries = r.MaxCacheEntries
	}
	if r.UserAgent != "" {
		c.UserAgent = r.UserAgent
	}
	return c.applySearch(r.Search)
}

func (c *Config) applySearch(r rawSearch) error {
	for name, rp := range r.Providers {
		spec, err := normalizeProvider(name, rp)
		if err != nil {
			return err
		}
		c.Search.Providers[name] = spec
	}
	if r.Default != "" {
		if _, ok := c.Search.Providers[r.Default]; !ok {
			return configErr("search.default %q has no provider block", r.Default)
		}
		c.Search.Default = r.Default
	}
	return nil
}

func normalizeProvider(name string, rp rawProvider) (SearchProviderSpec, error) {
	spec := SearchProviderSpec{
		Name: name, Endpoint: rp.Endpoint, Method: strings.ToUpper(rp.Method),
		Mode: rp.Request.Mode, QueryField: rp.Request.QueryField,
		LimitField: rp.Request.LimitField, DomainsField: rp.Request.DomainsField,
		AuthIn: rp.Auth.In, AuthName: rp.Auth.Name, AuthPrefix: rp.Auth.Prefix,
		ResultsPath: rp.ResultsPath, AnswerPath: rp.AnswerPath,
		TitlePath: paths(rp.TitlePath), URLPath: paths(rp.URLPath), SnippetPath: paths(rp.SnippetPath),
		AllowLocal: rp.AllowLocal, Timeout: 20 * time.Second, MaxResults: rp.MaxResults,
		Static: map[string]string{},
	}
	if spec.Endpoint == "" {
		return spec, configErr("search provider %q: endpoint is required", name)
	}
	if spec.Mode == "" {
		spec.Mode = "query"
	}
	switch spec.Mode {
	case "query", "json", "form":
	default:
		return spec, configErr("search provider %q: unknown request.mode %q", name, spec.Mode)
	}
	if spec.Method == "" {
		if spec.Mode == "query" {
			spec.Method = "GET"
		} else {
			spec.Method = "POST"
		}
	}
	if spec.QueryField == "" {
		if spec.Mode == "query" {
			spec.QueryField = "q"
		} else {
			spec.QueryField = "query"
		}
	}
	if spec.ResultsPath == "" {
		spec.ResultsPath = "results"
	}
	if len(spec.TitlePath) == 0 {
		spec.TitlePath = []string{"title"}
	}
	if len(spec.URLPath) == 0 {
		spec.URLPath = []string{"url"}
	}
	if len(spec.SnippetPath) == 0 {
		spec.SnippetPath = []string{"snippet"}
	}
	switch spec.AuthIn {
	case "", "header", "bearer", "query", "body":
	default:
		return spec, configErr("search provider %q: unknown auth.in %q", name, spec.AuthIn)
	}
	if spec.AuthIn == "header" && spec.AuthName == "" {
		return spec, configErr("search provider %q: auth.name is required for auth.in = header", name)
	}
	if (spec.AuthIn == "query" || spec.AuthIn == "body") && spec.AuthName == "" {
		return spec, configErr("search provider %q: auth.name is required for auth.in = %s", name, spec.AuthIn)
	}
	if spec.AuthIn != "" {
		if err := resolveSecretConfig(name, rp.Auth, &spec); err != nil {
			return spec, err
		}
	}
	if rp.TimeoutMS > 0 {
		spec.Timeout = time.Duration(rp.TimeoutMS) * time.Millisecond
	}
	if spec.MaxResults <= 0 {
		spec.MaxResults = 10
	}
	if spec.MaxResults > 25 {
		spec.MaxResults = 25
	}
	for k, v := range rp.Request.Static {
		spec.Static[k] = fmt.Sprint(v)
	}
	return spec, nil
}

func resolveSecretConfig(name string, a rawAuth, spec *SearchProviderSpec) error {
	switch v := a.APIKey.(type) {
	case nil:
	case string:
		if v != "" {
			return &wfcore.WFError{Code: wfcore.WF6303, Op: "literal_secret_in_config",
				Msg:  fmt.Sprintf("search provider %q: api_key must be a credential ref", name),
				Hint: `use api_key = { credential = "search/provider" } or api_key_env = "VAR"`}
		}
	case map[string]any:
		ref, _ := v["credential"].(string)
		if ref == "" {
			return configErr("search provider %q: api_key table needs credential", name)
		}
		spec.Credential = wfcore.CredentialRef(ref)
	default:
		return configErr("search provider %q: api_key must be a table", name)
	}
	if a.Credential != "" {
		spec.Credential = wfcore.CredentialRef(a.Credential)
	}
	spec.APIKeyEnv = a.APIKeyEnv
	if spec.Credential != "" && spec.APIKeyEnv != "" {
		return &wfcore.WFError{Code: wfcore.WF6303, Op: "ambiguous_secret_source",
			Msg:  fmt.Sprintf("search provider %q: set credential or api_key_env, not both", name),
			Hint: "remove one of them"}
	}
	return nil
}

func paths(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return append([]string(nil), t...)
	}
	return nil
}

func normalizeDomains(in []string) []string {
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.TrimSpace(strings.ToLower(strings.TrimPrefix(d, ".")))
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

func configErr(format string, args ...any) error {
	return &wfcore.WFError{Code: wfcore.WF1006, Op: "web_config_invalid", Msg: fmt.Sprintf(format, args...)}
}
