package wfsessearch

import (
	"os"

	"github.com/pelletier/go-toml/v2"
)

type rawConfig struct {
	Plugins struct {
		Options struct {
			Memory struct {
				Search Config `toml:"search"`
			} `toml:"memory"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadConfig reads [plugins.options.memory.search] and applies the environment
// overrides used by sandboxes and tests.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var raw rawConfig
			if err := toml.Unmarshal(b, &raw); err != nil {
				return Config{}, err
			}
			got := raw.Plugins.Options.Memory.Search
			if got.SessionsDir != "" {
				cfg.SessionsDir = got.SessionsDir
			}
			if got.IndexPath != "" {
				cfg.IndexPath = got.IndexPath
			}
			if got.TitleWeight > 0 {
				cfg.TitleWeight = got.TitleWeight
			}
			if got.LimitDefault > 0 {
				cfg.LimitDefault = got.LimitDefault
			}
			if got.LimitMax > 0 {
				cfg.LimitMax = got.LimitMax
			}
		}
	}
	if v := os.Getenv("WF_SESSION_DIR"); v != "" {
		cfg.SessionsDir = v
	}
	if v := os.Getenv("WF_SESSION_INDEX"); v != "" {
		cfg.IndexPath = v
	}
	return cfg, nil
}
