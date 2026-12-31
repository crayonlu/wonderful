package app

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfrun"
)

// resolveConfigPath returns the TOML path the server should read. An explicit
// ConfigPath always wins. When it is empty, fall back to WF_CONFIG, then
// $WF_HOME/config.toml or ~/.wonderful/config.toml, but only if that file
// exists so isolated tests with a temp HOME stay hermetic.
func resolveConfigPath(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if p := strings.TrimSpace(os.Getenv("WF_CONFIG")); p != "" {
		return p
	}
	for _, candidate := range defaultConfigCandidates() {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

func defaultConfigCandidates() []string {
	if base := strings.TrimSpace(os.Getenv("WF_HOME")); base != "" {
		return []string{filepath.Join(base, "config.toml")}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".wonderful", "config.toml")}
}

// defaultModelFromConfig picks the same default model resolveModelFor would
// use: config default_model, then the first provider model, then env discovery.
// An explicit config file is authoritative: DiscoverFromEnv runs only when that
// file is absent or loads with zero providers. A present but unreadable config
// never falls through to DEEPSEEK_API_KEY / other vendor env defaults.
func defaultModelFromConfig(configPath string) string {
	if configPath != "" {
		if _, err := os.Stat(configPath); err == nil {
			loaded, loadErr := wfprovider.LoadProviderConfig(configPath)
			if loadErr != nil {
				return ""
			}
			if loaded != nil && (loaded.DefaultModel != "" || len(loaded.Providers) > 0) {
				return modelFromProviderConfig(loaded)
			}
		}
	}
	return modelFromProviderConfig(wfprovider.DiscoverFromEnv(os.Getenv))
}

func modelFromProviderConfig(cfg *wfprovider.ProviderConfig) string {
	if cfg == nil {
		return ""
	}
	if cfg.DefaultModel != "" {
		return cfg.DefaultModel
	}
	names := make([]string, 0, len(cfg.Providers))
	for name := range cfg.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if spec := cfg.Providers[name]; spec.Model != "" {
			return spec.Model
		}
	}
	return ""
}

// modelFromRuntime reports the model a live session should advertise on the
// roster: a persisted model.set choice, then wf.agent, then the host default,
// then the runtime's effective config / environment.
func modelFromRuntime(drv wfrun.TurnDriver, fallback, configPath string) string {
	if drv != nil {
		cx := &wfcontrol.ControlCtx{}
		drv.BindControlSeams(cx)
		if st, err := wfcontrol.StoredStateIfSession(cx); err == nil {
			if m := strings.TrimSpace(st.Model); m != "" {
				return m
			}
		}
		if cx.Session != nil {
			if m := strings.TrimSpace(cx.Session.Agent(wfdurable.RootConversationID).Model); m != "" {
				return m
			}
		}
		if fallback != "" {
			return fallback
		}
		path := cx.ConfigPath
		if path == "" {
			path = configPath
		}
		if m := defaultModelFromConfig(path); m != "" {
			return m
		}
	}
	if fallback != "" {
		return fallback
	}
	return defaultModelFromConfig(configPath)
}
