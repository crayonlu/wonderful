package wfprovider

import (
	"os"
	"sort"
	"strings"
)

// AvailableModels collects the model IDs that can be selected on this host.
// Explicit config.toml (default_model and every provider's model) wins over
// DiscoverFromEnv vendor defaults; defaultModel and sessionModel are always
// unioned in. Results are deduplicated and stably sorted, and contain only
// model IDs — never credentials, key env values or base URLs (0846).
func AvailableModels(configPath, defaultModel, sessionModel string, getenv func(string) string) []string {
	if getenv == nil {
		getenv = os.Getenv
	}
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" {
			seen[s] = true
		}
	}
	addModelConfig := func(cfg *ProviderConfig) {
		if cfg == nil {
			return
		}
		add(cfg.DefaultModel)
		names := make([]string, 0, len(cfg.Providers))
		for name := range cfg.Providers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			add(cfg.Providers[name].Model)
		}
		extraNames := make([]string, 0, len(cfg.ExtraModels))
		for name := range cfg.ExtraModels {
			extraNames = append(extraNames, name)
		}
		sort.Strings(extraNames)
		for _, name := range extraNames {
			for _, id := range cfg.ExtraModels[name] {
				add(id)
			}
		}
	}

	var explicit *ProviderConfig
	if configPath != "" {
		if loaded, err := LoadProviderConfig(configPath); err == nil && loaded != nil {
			explicit = loaded
			addModelConfig(loaded)
		}
	}
	// Explicit providers are authoritative; environment autodiscovery fills a
	// config with no providers (matching resolveModelFor and InitFromEnv).
	if explicit == nil || len(explicit.Providers) == 0 {
		addModelConfig(DiscoverFromEnv(getenv))
	}
	add(defaultModel)
	add(sessionModel)

	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
