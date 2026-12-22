package tokens

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is the context.tokens configuration (issue 0201).
type Config struct {
	// Calibrate turns provider-usage calibration of the estimator on.
	Calibrate bool `toml:"calibrate"`
	// DefaultRatio is tokens per weighted byte before the first sample.
	DefaultRatio float64 `toml:"default_ratio"`
	// ImageTokens is the fixed estimate for one image attachment (grok parity).
	ImageTokens int `toml:"image_tokens"`
	// WarnPct lists the context waterlines (percent of window).
	WarnPct []int `toml:"warn_pct"`
	// CacheTTLSecs is the idle threshold that attributes a cache miss to Idle.
	CacheTTLSecs int `toml:"cache_ttl_secs"`
	// MissNoiseFloor suppresses misses smaller than this many tokens.
	MissNoiseFloor int `toml:"miss_noise_floor"`
	// ContextWindow is the window used when the model catalog has no entry.
	ContextWindow int `toml:"context_window"`
	// CountTokens enables the provider's exact count endpoint near the window:
	// "auto" (default) or "off".
	CountTokens string `toml:"count_tokens"`
	// CountTokensThresholdPct is the projected occupancy (percent of window)
	// above which an exact count is requested.
	CountTokensThresholdPct int `toml:"count_tokens_threshold_pct"`
	// LedgerPath is the usage ledger. Empty disables persistence.
	LedgerPath string `toml:"ledger"`
	// Budget caps how much a session may spend or consume.
	Budget BudgetConfig `toml:"budget"`
}

// BudgetConfig is the optional hard cap. Zero means "not set".
type BudgetConfig struct {
	MaxSpendUSD      float64 `toml:"max_spend_usd"`
	MaxSessionInput  uint64  `toml:"max_session_input"`
	MaxSessionOutput uint64  `toml:"max_session_output"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	return Config{
		Calibrate:               true,
		DefaultRatio:            0.25,
		ImageTokens:             765,
		WarnPct:                 []int{70, 90},
		CacheTTLSecs:            300,
		MissNoiseFloor:          1024,
		ContextWindow:           200_000,
		CountTokens:             "auto",
		CountTokensThresholdPct: 60,
		LedgerPath:              defaultLedgerPath(),
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.DefaultRatio <= 0 {
		c.DefaultRatio = d.DefaultRatio
	}
	if c.ImageTokens <= 0 {
		c.ImageTokens = d.ImageTokens
	}
	if len(c.WarnPct) == 0 {
		c.WarnPct = d.WarnPct
	}
	if c.CacheTTLSecs <= 0 {
		c.CacheTTLSecs = d.CacheTTLSecs
	}
	if c.MissNoiseFloor <= 0 {
		c.MissNoiseFloor = d.MissNoiseFloor
	}
	if c.ContextWindow <= 0 {
		c.ContextWindow = d.ContextWindow
	}
	if c.CountTokens == "" {
		c.CountTokens = d.CountTokens
	}
	if c.CountTokensThresholdPct <= 0 {
		c.CountTokensThresholdPct = d.CountTokensThresholdPct
	}
	if c.LedgerPath == "" {
		c.LedgerPath = d.LedgerPath
	}
	return c
}

// Validate rejects values that would make the meter silently wrong.
func (c Config) Validate() error {
	if c.DefaultRatio <= 0 || c.DefaultRatio > 1 {
		return &wfcore.WFError{Code: wfcore.WF4113, Op: "meter_config",
			Msg: fmt.Sprintf("default_ratio %.3f must be in (0,1]", c.DefaultRatio)}
	}
	for _, p := range c.WarnPct {
		if p <= 0 || p > 100 {
			return &wfcore.WFError{Code: wfcore.WF4113, Op: "meter_config",
				Msg: fmt.Sprintf("warn_pct %d must be in 1..100", p)}
		}
	}
	if c.Budget.MaxSpendUSD < 0 {
		return &wfcore.WFError{Code: wfcore.WF4113, Op: "meter_config",
			Msg: "budget.max_spend_usd must not be negative"}
	}
	if c.CountTokens != "auto" && c.CountTokens != "off" {
		return &wfcore.WFError{Code: wfcore.WF4113, Op: "meter_config",
			Msg: "count_tokens must be auto or off"}
	}
	if c.CountTokensThresholdPct <= 0 || c.CountTokensThresholdPct > 100 {
		return &wfcore.WFError{Code: wfcore.WF4113, Op: "meter_config",
			Msg: "count_tokens_threshold_pct must be in 1..100"}
	}
	return nil
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Context struct {
				Tokens Config `toml:"tokens"`
			} `toml:"context"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadConfig reads [plugins.options.context.tokens] from path.
func LoadConfig(path string) (Config, error) {
	if path == "" {
		cfg := DefaultConfig()
		if env := os.Getenv("WF_USAGE_LEDGER"); env != "" {
			cfg.LedgerPath = env
		}
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		// A missing config keeps the defaults; the runner already validated it.
		if os.IsNotExist(err) {
			cfg := DefaultConfig()
			if env := os.Getenv("WF_USAGE_LEDGER"); env != "" {
				cfg.LedgerPath = env
			}
			return cfg, nil
		}
		return Config{}, err
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg := raw.Plugins.Options.Context.Tokens.withDefaults()
	// The environment override lets tests and sandboxes redirect the ledger
	// without editing the config file.
	if env := os.Getenv("WF_USAGE_LEDGER"); env != "" {
		cfg.LedgerPath = env
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func defaultLedgerPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".wonderful", "usage.sqlite")
}

// expandHome turns a leading ~ into the user's home directory.
func expandHome(p string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}
