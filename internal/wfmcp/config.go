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
)

// PoolConfig is the `[mcp]` table plus its `[[mcp.servers]]` entries.
type PoolConfig struct {
	Settings
	Servers []ServerSpec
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
}

// Spec turns a ServerSpec into a transport Spec.
func (s ServerSpec) Spec() (Spec, error) {
	if s.Name == "" {
		return Spec{}, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config", Msg: "a server needs a name"}
	}
	if s.Command == "" && s.URL == "" {
		return Spec{}, &wfcore.WFError{Code: wfcore.WF6600, Op: "mcp_config",
			Msg: s.Name + " needs a command or a url"}
	}
	spec := Spec{Name: s.Name, Kind: KindStdio, Command: s.Command, Args: s.Args, Env: s.Env, URL: s.URL}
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
