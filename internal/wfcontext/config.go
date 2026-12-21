package wfcontext

import (
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"
)

// Config is the context.compact configuration (issue 0202).
type Config struct {
	// WindowTokens is the model context window the budget is computed from.
	WindowTokens int `toml:"window_tokens"`
	// TailKeep is the token budget kept verbatim at the end.
	TailKeep int `toml:"tail_keep"`
	// ReserveTokens is headroom for the next request and output.
	ReserveTokens int `toml:"reserve_tokens"`
	// CompactRatio is the fraction of the window that triggers compaction.
	CompactRatio float64 `toml:"compact_ratio"`
	// MaxTriggerTokens caps the trigger for very large windows (0 = off).
	MaxTriggerTokens int `toml:"max_trigger_tokens"`

	PruneStartRatio   float64  `toml:"prune_start_ratio"`
	PruneProtectToken int      `toml:"prune_protect_tokens"`
	PruneProtectTurns int      `toml:"prune_protect_turns"`
	PruneMinReclaim   int      `toml:"prune_min_reclaim"`
	PruneBatch        int      `toml:"prune_batch"`
	ProtectedTools    []string `toml:"protected_tools"`

	SpillBytes int `toml:"spill_bytes"`

	Precompute          bool `toml:"precompute"`
	PrecomputeLeadToken int  `toml:"precompute_lead_tokens"`

	// DisableExtractive turns level 5 off, so a failed LLM summary falls
	// straight to prune-only (level 6). Tests use it to pin the ladder.
	DisableExtractive bool `toml:"disable_extractive_fallback"`

	// SummaryModel overrides the model used for L2. Empty means the provider
	// config's default_model.
	SummaryModel string `toml:"summary_model"`
	// HandoffDir, when set, receives a handoff-<n>.md copy of every compaction.
	HandoffDir string `toml:"handoff_dir"`

	MaxConsecutiveFailures int `toml:"max_consecutive_failures"`
	SummaryTimeoutSecs     int `toml:"summary_timeout_secs"`
	MaxSummaryTokens       int `toml:"max_summary_tokens"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	return Config{
		WindowTokens:           200_000,
		TailKeep:               20_000,
		ReserveTokens:          16_384,
		CompactRatio:           0.85,
		MaxTriggerTokens:       480_000,
		PruneStartRatio:        0.60,
		PruneProtectToken:      40_960,
		PruneProtectTurns:      2,
		PruneMinReclaim:        20_480,
		PruneBatch:             20_480,
		ProtectedTools:         []string{"todo", "ask", "memory", "subagent"},
		SpillBytes:             8_192,
		Precompute:             true,
		PrecomputeLeadToken:    60_000,
		MaxConsecutiveFailures: 3,
		SummaryTimeoutSecs:     300,
		MaxSummaryTokens:       8_192,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.WindowTokens <= 0 {
		c.WindowTokens = d.WindowTokens
	}
	if c.TailKeep <= 0 {
		c.TailKeep = d.TailKeep
	}
	if c.ReserveTokens <= 0 {
		c.ReserveTokens = d.ReserveTokens
	}
	if c.CompactRatio <= 0 || c.CompactRatio > 1 {
		c.CompactRatio = d.CompactRatio
	}
	if c.PruneStartRatio <= 0 || c.PruneStartRatio > 1 {
		c.PruneStartRatio = d.PruneStartRatio
	}
	if c.PruneProtectToken <= 0 {
		c.PruneProtectToken = d.PruneProtectToken
	}
	if c.PruneProtectTurns < 0 {
		c.PruneProtectTurns = d.PruneProtectTurns
	}
	if c.PruneMinReclaim <= 0 {
		c.PruneMinReclaim = d.PruneMinReclaim
	}
	if c.PruneBatch <= 0 {
		c.PruneBatch = d.PruneBatch
	}
	if len(c.ProtectedTools) == 0 {
		c.ProtectedTools = d.ProtectedTools
	}
	if c.SpillBytes <= 0 {
		c.SpillBytes = d.SpillBytes
	}
	if c.MaxConsecutiveFailures <= 0 {
		c.MaxConsecutiveFailures = d.MaxConsecutiveFailures
	}
	if c.SummaryTimeoutSecs <= 0 {
		c.SummaryTimeoutSecs = d.SummaryTimeoutSecs
	}
	if c.MaxSummaryTokens <= 0 {
		c.MaxSummaryTokens = d.MaxSummaryTokens
	}
	// tail_keep must stay under half the trigger so a compaction cannot
	// immediately need another one.
	if half := c.triggerTokens() / 2; c.TailKeep > half {
		c.TailKeep = half
	}
	return c
}

// triggerTokens is the projected token count that starts compaction.
func (c Config) triggerTokens() int {
	t := int(float64(c.WindowTokens) * c.CompactRatio)
	if c.MaxTriggerTokens > 0 && t > c.MaxTriggerTokens {
		t = c.MaxTriggerTokens
	}
	return t
}

// pruneStartTokens is where L1 pruning may begin.
func (c Config) pruneStartTokens() int {
	return int(float64(c.WindowTokens) * c.PruneStartRatio)
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Context struct {
				Compact Config `toml:"compact"`
			} `toml:"context"`
			Provider struct {
				GoAI struct {
					DefaultModel string `toml:"default_model"`
				} `toml:"goai"`
			} `toml:"provider"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// providerDefaultModel reads the model the provider plugin defaults to.
func providerDefaultModel(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return ""
	}
	return raw.Plugins.Options.Provider.GoAI.DefaultModel
}

// LoadConfig reads [plugins.options.context.compact] from path.
func LoadConfig(path string) (Config, error) {
	if path == "" {
		return DefaultConfig().withDefaults(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return raw.Plugins.Options.Context.Compact.withDefaults(), nil
}
