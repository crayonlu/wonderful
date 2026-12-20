package wfoutput

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is the tool.output slice of the config.
type Config struct {
	MaxInlineBytes     int
	HeadBytes          int
	MaxInlineLines     int
	SpillDir           string
	RetentionDays      int
	SpillBudgetBytes   int64
	RecallDefaultLimit int
	RecallMaxLimit     int
	DenoiseMinBytes    int
}

// DefaultConfig returns the defaults from issue 0308.
func DefaultConfig() Config {
	return Config{
		MaxInlineBytes:     24 * 1024,
		HeadBytes:          6 * 1024,
		MaxInlineLines:     2000,
		RetentionDays:      7,
		SpillBudgetBytes:   256 << 20,
		RecallDefaultLimit: 8 * 1024,
		RecallMaxLimit:     64 * 1024,
		DenoiseMinBytes:    512,
	}
}

// DefaultSpillDir resolves $XDG_STATE_HOME/wonderful/spill (or the XDG default).
func DefaultSpillDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "wonderful", "spill")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "wonderful-spill")
	}
	return filepath.Join(home, ".local", "state", "wonderful", "spill")
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Tool struct {
				Output rawOutput `toml:"output"`
			} `toml:"tool"`
		} `toml:"options"`
	} `toml:"plugins"`
}

type rawOutput struct {
	MaxInlineBytes     int    `toml:"max_inline_bytes"`
	HeadBytes          int    `toml:"head_bytes"`
	MaxInlineLines     int    `toml:"max_inline_lines"`
	SpillDir           string `toml:"spill_dir"`
	RetentionDays      *int   `toml:"retention_days"`
	SpillBudgetBytes   int64  `toml:"spill_budget_bytes"`
	RecallDefaultLimit int    `toml:"recall_default_limit"`
	RecallMaxLimit     int    `toml:"recall_max_limit"`
	DenoiseMinBytes    int    `toml:"denoise_min_bytes"`
}

// LoadConfig reads [plugins.options.tool.output]. An empty path yields defaults.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfg, &wfcore.WFError{Code: wfcore.WF1006, Op: "output_config_read",
				Msg: fmt.Sprintf("read config %s: %v", path, err)}
		}
		var raw rawConfig
		if err := toml.Unmarshal(b, &raw); err != nil {
			return cfg, &wfcore.WFError{Code: wfcore.WF1006, Op: "output_config_parse",
				Msg: fmt.Sprintf("parse config %s: %v", path, err)}
		}
		if err := cfg.apply(raw.Plugins.Options.Tool.Output); err != nil {
			return cfg, err
		}
	}
	if cfg.SpillDir == "" {
		cfg.SpillDir = DefaultSpillDir()
	}
	abs, err := filepath.Abs(cfg.SpillDir)
	if err != nil {
		return cfg, &wfcore.WFError{Code: wfcore.WF1006, Op: "output_config_invalid",
			Msg: fmt.Sprintf("resolve spill_dir: %v", err)}
	}
	cfg.SpillDir = abs
	return cfg, nil
}

func (c *Config) apply(r rawOutput) error {
	if r.MaxInlineBytes > 0 {
		c.MaxInlineBytes = r.MaxInlineBytes
	}
	if r.HeadBytes > 0 {
		c.HeadBytes = r.HeadBytes
	}
	if r.MaxInlineLines > 0 {
		c.MaxInlineLines = r.MaxInlineLines
	}
	if r.SpillDir != "" {
		c.SpillDir = r.SpillDir
	}
	if r.RetentionDays != nil {
		if *r.RetentionDays < 0 {
			return configErr("retention_days must be >= 0")
		}
		c.RetentionDays = *r.RetentionDays
	}
	if r.SpillBudgetBytes > 0 {
		c.SpillBudgetBytes = r.SpillBudgetBytes
	}
	if r.RecallDefaultLimit > 0 {
		c.RecallDefaultLimit = r.RecallDefaultLimit
	}
	if r.RecallMaxLimit > 0 {
		c.RecallMaxLimit = r.RecallMaxLimit
	}
	if r.DenoiseMinBytes > 0 {
		c.DenoiseMinBytes = r.DenoiseMinBytes
	}
	if c.HeadBytes >= c.MaxInlineBytes {
		return configErr("head_bytes (%d) must be smaller than max_inline_bytes (%d)",
			c.HeadBytes, c.MaxInlineBytes)
	}
	if c.RecallDefaultLimit > c.RecallMaxLimit {
		return configErr("recall_default_limit must be <= recall_max_limit")
	}
	return nil
}

func configErr(format string, args ...any) error {
	return &wfcore.WFError{Code: wfcore.WF1006, Op: "output_config_invalid", Msg: fmt.Sprintf(format, args...)}
}

// Retention returns the cleanup age as a duration.
func (c Config) Retention() time.Duration {
	return time.Duration(c.RetentionDays) * 24 * time.Hour
}
