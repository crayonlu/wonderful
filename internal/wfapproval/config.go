package wfapproval

import (
	"os"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is the `[approval]` table.
type Config struct {
	Mode            string // "ask" (default) or "yolo"
	HeadlessDefault string // "deny" (default) or "allow"
	PromptTimeout   time.Duration
	Allow           Allowlist
}

func (c Config) withDefaults() Config {
	if c.Mode == "" {
		c.Mode = "ask"
	}
	if c.HeadlessDefault == "" {
		c.HeadlessDefault = "deny"
	}
	if c.PromptTimeout <= 0 {
		c.PromptTimeout = 5 * time.Minute
	}
	return c
}

// LoadConfig reads `[approval]` from a TOML file. A missing file leaves the safe
// defaults (ask + headless deny).
func LoadConfig(path string) (Config, error) {
	cfg := Config{}.withDefaults()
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
		return cfg, &wfcore.WFError{Code: wfcore.WF6000, Op: "approval_config",
			Msg: "parse " + path + ": invalid TOML"}
	}
	section, ok := root["approval"].(map[string]any)
	if !ok {
		return cfg, nil
	}
	if v, ok := section["mode"].(string); ok && v != "" {
		cfg.Mode = v
	}
	if v, ok := section["headless_default"].(string); ok && v != "" {
		cfg.HeadlessDefault = v
	}
	if ms, ok := asInt(section["prompt_timeout_ms"]); ok && ms > 0 {
		cfg.PromptTimeout = time.Duration(ms) * time.Millisecond
	}
	if allow, ok := section["allow"].(map[string]any); ok {
		cfg.Allow = Allowlist{
			Tools:    stringsOf(allow["tools"]),
			Paths:    stringsOf(allow["paths"]),
			Commands: stringsOf(allow["commands"]),
		}
	}
	if cfg.Mode != "ask" && cfg.Mode != "yolo" {
		return cfg, &wfcore.WFError{Code: wfcore.WF6000, Op: "approval_config",
			Msg: "approval.mode must be ask or yolo", Hint: "got " + cfg.Mode}
	}
	if cfg.HeadlessDefault != "deny" && cfg.HeadlessDefault != "allow" {
		return cfg, &wfcore.WFError{Code: wfcore.WF6000, Op: "approval_config",
			Msg: "approval.headless_default must be deny or allow"}
	}
	return cfg, nil
}

func stringsOf(v any) []string {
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
	}
	return 0, false
}
