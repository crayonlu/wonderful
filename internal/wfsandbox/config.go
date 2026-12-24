package wfsandbox

import (
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Config is the `[sandbox]` table.
type Config struct {
	Profile           string
	FailIfUnavailable bool
	WritableRoots     []string
	NetAllow          []string
	NetDenyAllElse    bool
}

func (c Config) withDefaults() Config {
	if c.Profile == "" {
		c.Profile = string(wfcore.ProfileWorkspace)
	}
	if c.NetDenyAllElse == false && len(c.NetAllow) == 0 {
		// An empty allowlist denies everything else; that is the safe default
		// and matches the documented `deny_all_else = true`.
		c.NetDenyAllElse = true
	}
	return c
}

// LoadConfig reads `[sandbox]` from a TOML file. A missing file keeps the safe
// defaults: workspace profile, fail closed.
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
		return cfg, &wfcore.WFError{Code: wfcore.WF6100, Op: "sandbox_config",
			Msg: "parse " + path + ": invalid TOML"}
	}
	section, ok := root["sandbox"].(map[string]any)
	if !ok {
		return cfg, nil
	}
	if v, ok := section["profile"].(string); ok && v != "" {
		cfg.Profile = v
	}
	if v, ok := section["fail_if_unavailable"].(bool); ok {
		cfg.FailIfUnavailable = v
	}
	if roots, ok := section["writable_roots"].([]any); ok {
		cfg.WritableRoots = toStrings(roots)
	}
	if net, ok := section["net"].(map[string]any); ok {
		cfg.NetAllow = toStrings(net["allow"])
		if v, ok := net["deny_all_else"].(bool); ok {
			cfg.NetDenyAllElse = v
		}
	}
	cfg = cfg.withDefaults()
	if cfg.Profile != string(wfcore.ProfileReadOnly) &&
		cfg.Profile != string(wfcore.ProfileWorkspace) &&
		cfg.Profile != string(wfcore.ProfileDangerFull) &&
		cfg.Profile != string(wfcore.ProfileOff) {
		return cfg, &wfcore.WFError{Code: wfcore.WF6100, Op: "sandbox_config",
			Msg: "sandbox.profile must be read-only, workspace, danger-full-access or off"}
	}
	return cfg, nil
}

func toStrings(v any) []string {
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
