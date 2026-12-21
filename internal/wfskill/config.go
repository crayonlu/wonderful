package wfskill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is the skills.md configuration.
type Config struct {
	Roots                []string          `toml:"roots"`
	MaxSummaries         int               `toml:"max_skill_summaries"`
	MaxSummaryTokens     int               `toml:"max_summary_tokens"`
	RequiredPlaceholders []string          `toml:"required_placeholders"`
	SummaryTemplate      string            `toml:"summary_template"`
	SummaryTemplateFile  string            `toml:"summary_template_file"`
	Overrides            map[string]string `toml:"overrides"`
	MaxWalkDepth         int               `toml:"max_walk_depth"`
	ProjectRootScope     string            `toml:"project_root_scope"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	return Config{
		Roots:                []string{"~/.wf/skills", ".wf/skills", "builtin://skills"},
		MaxSummaries:         16,
		MaxSummaryTokens:     2048,
		RequiredPlaceholders: []string{"{{WF_SESSION_HINT}}", "{{WF_TOOL_SCHEMAS}}"},
		MaxWalkDepth:         8,
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if len(c.Roots) == 0 {
		c.Roots = d.Roots
	}
	if c.MaxSummaries <= 0 {
		c.MaxSummaries = d.MaxSummaries
	}
	if c.MaxSummaryTokens <= 0 {
		c.MaxSummaryTokens = d.MaxSummaryTokens
	}
	if len(c.RequiredPlaceholders) == 0 {
		c.RequiredPlaceholders = d.RequiredPlaceholders
	}
	if c.MaxWalkDepth <= 0 {
		c.MaxWalkDepth = d.MaxWalkDepth
	}
	if c.ProjectRootScope == "" {
		c.ProjectRootScope = "git-root"
	}
	if c.Overrides == nil {
		c.Overrides = map[string]string{}
	}
	return c
}

type rawConfig struct {
	Plugins struct {
		Options struct {
			Skills Config `toml:"skills"`
		} `toml:"options"`
	} `toml:"plugins"`
}

// LoadConfig reads [plugins.options.skills.md].
func LoadConfig(path string) (Config, error) {
	if path == "" {
		return DefaultConfig(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var raw rawConfig
	if err := toml.Unmarshal(b, &raw); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return raw.Plugins.Options.Skills.withDefaults(), nil
}

// userRoot expands ~ to the home directory.
func userRoot(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// skillErrf builds a WF4104 skill error.
func skillErrf(format string, args ...any) error {
	return &wfcore.WFError{Code: wfcore.WF4104, Op: "skill", Msg: fmt.Sprintf(format, args...)}
}
