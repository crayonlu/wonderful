package wfconfig

import (
	"os"

	"github.com/pelletier/go-toml/v2"
)

// Plugin trust modes (issue 1101 D2).
const (
	// PluginTrustWarn reports an untrusted external plugin and keeps running.
	PluginTrustWarn = "warn"
	// PluginTrustEnforce refuses to start with an untrusted external plugin.
	PluginTrustEnforce = "enforce"
)

// PluginTrust reads the plugin trust policy:
//
//	[plugins]
//	trusted = ["mcp.github"]
//	[plugins.options.policy]
//	plugin_trust = "enforce"
//
// A missing file or section yields the advisory default (warn, no trusted ids).
func PluginTrust(path string) (mode string, trusted []string) {
	mode = PluginTrustWarn
	if path == "" {
		return mode, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return mode, nil
	}
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		return mode, nil
	}
	return PluginTrustFromTable(doc)
}

// PluginTrustFromTable is PluginTrust over an already-parsed document.
func PluginTrustFromTable(doc map[string]any) (mode string, trusted []string) {
	mode = PluginTrustWarn
	plugins, _ := doc["plugins"].(map[string]any)
	if plugins == nil {
		return mode, nil
	}
	switch raw := plugins["trusted"].(type) {
	case []any:
		for _, e := range raw {
			if s, ok := e.(string); ok && s != "" {
				trusted = append(trusted, s)
			}
		}
	case []string:
		trusted = append(trusted, raw...)
	}
	if sec, ok := PluginOptionsFromTable(doc, "policy"); ok {
		if s, ok := sec["plugin_trust"].(string); ok && s != "" {
			mode = s
		}
	}
	return mode, trusted
}
