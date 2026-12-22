package wfredact

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in redaction plugin id.
const PluginID wfcore.PluginID = "redact.default"

type redactPlugin struct{ r *Redactor }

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
	cfg, extra, err := LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		return err
	}
	p.r = New(cfg.enabled(), extra)
	wfcore.Provide[wfcore.SecretRedactor](cx, p.r)
	wfcore.Provide[*Redactor](cx, p.r)
	return nil
}

func (p *redactPlugin) Shutdown() {}
