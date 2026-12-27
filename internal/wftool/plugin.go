package wftool

import (
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in tool registry plugin id.
const PluginID wfcore.PluginID = "tool.registry"

type registryPlugin struct{ reg *Registry }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}
		},
		New: func() wfcore.Plugin { return &registryPlugin{reg: New(Options{})} },
	})
}

func (p *registryPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool, ABI: wfcore.PluginABI}
}

func (p *registryPlugin) Init(cx *wfcore.PluginCtx) error {
	if cfg, ok := loadFoldConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG")); ok {
		p.reg.SetFolding(cfg.threshold, cfg.alwaysVisible)
	}
	// redact.default may initialise after tool.registry, so resolve it lazily.
	// Every result and every error string passes through this one choke point.
	p.reg.SetRedactor(func(s string) string {
		if r, ok := wfcore.Get[wfcore.SecretRedactor](cx); ok {
			return r.Redact(s)
		}
		return s
	})
	wfcore.Provide[wfcore.ToolRegistry](cx, p.reg)
	wfcore.Provide[wfcore.ToolRegistrar](cx, p.reg)
	return nil
}

func (p *registryPlugin) Shutdown() {}

type foldConfig struct {
	threshold     int
	alwaysVisible []string
}

// loadFoldConfig reads the optional fold policy. A missing file or section is
// not an error: the defaults are the contract.
func loadFoldConfig(path string) (foldConfig, bool) {
	if path == "" {
		return foldConfig{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return foldConfig{}, false
	}
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		return foldConfig{}, false
	}
	sec, ok := wfconfig.PluginOptionsFromTable(doc, string(PluginID))
	if !ok {
		return foldConfig{}, false
	}
	cfg := foldConfig{}
	switch v := sec["fold_threshold"].(type) {
	case int64:
		cfg.threshold = int(v)
	case int:
		cfg.threshold = v
	}
	switch v := sec["always_visible"].(type) {
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok {
				cfg.alwaysVisible = append(cfg.alwaysVisible, s)
			}
		}
	case []string:
		cfg.alwaysVisible = append(cfg.alwaysVisible, v...)
	}
	return cfg, true
}
