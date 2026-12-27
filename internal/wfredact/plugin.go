package wfredact

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in redaction plugin id.
const PluginID wfcore.PluginID = "redact.default"

type redactPlugin struct {
	r   *Redactor
	cfg Config
}

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&redactPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &redactPlugin{} },
	})
}

func (p *redactPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindSecretRedactor,
		ABI: wfcore.PluginABI,
	}
}

func (p *redactPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, _, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	values := make(map[string]string, len(cfg.ExtraEnv))
	for _, name := range cfg.ExtraEnv {
		if v := os.Getenv(name); len(v) >= 8 {
			values[v] = "env:" + name
		}
	}
	p.cfg = cfg
	p.r = NewWithOrigins(cfg.enabled(), values)
	if cfg.VaultPath != "" {
		if err := p.r.LoadVault(cfg.VaultPath); err != nil {
			return err
		}
	}
	wfcore.Provide[wfcore.SecretRedactor](cx, p.r)
	wfcore.Provide[*Redactor](cx, p.r)
	return nil
}

func (p *redactPlugin) Shutdown() {
	if p.r != nil && p.cfg.VaultPath != "" {
		_ = p.r.SaveVault(p.cfg.VaultPath)
	}
}
