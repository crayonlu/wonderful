package wfredact

import (
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is [plugins.options.redact].
type Config struct {
	// Enabled defaults to true; a pointer distinguishes "unset" from false.
	Enabled *bool `toml:"enabled"`
	// ExtraEnv lists environment variables whose exact values are redacted.
	ExtraEnv []string `toml:"extra_env"`
	// VaultPath persists placeholder origins (never secrets) for cross-process
	// restore.
	VaultPath string `toml:"vault_path"`
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Redact Config `toml:"redact"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadConfig reads the redact section and resolves extra env values.
func LoadConfig(path string) (Config, []string, error) {
	cfg := Config{}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var raw rawConfig
			if err := toml.Unmarshal(b, &raw); err != nil {
				return Config{}, nil, &wfcore.WFError{Code: wfcore.WF6200, Op: "redact_config",
					Msg: fmt.Sprintf("parse %s: %v", path, err)}
			}
			cfg = raw.Plugins.Options.Redact
		}
	}
	var extra []string
	for _, name := range cfg.ExtraEnv {
		if v := os.Getenv(name); len(v) >= 8 {
			extra = append(extra, v)
		}
	}
	return cfg, extra, nil
}

// Enabled reports the effective switch (default true).
func (c Config) enabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// Warning returns WF6201 when redaction was explicitly disabled, so a caller
// can surface it without failing the run.
func (c Config) Warning() error {
	if c.enabled() {
		return nil
	}
	return &wfcore.WFError{Code: wfcore.WF6201, Op: "redact_disabled",
		Msg:  "secret redaction is disabled",
		Hint: "set plugins.options.redact.enabled = true"}
}
