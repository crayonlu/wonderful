package tokens

import (
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in token meter plugin id.
const PluginID wfcore.PluginID = "context.tokens"

type meterPlugin struct{ meter *Meter }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&meterPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &meterPlugin{} },
	})
}

func (p *meterPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTokenMeter,
		ABI: wfcore.PluginABI,
	}
}

func (p *meterPlugin) Init(cx *wfcore.PluginCtx) error {
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	var ledger *Ledger
	if cfg.LedgerPath != "none" {
		ledger, err = OpenLedger(cfg.LedgerPath)
		if err != nil {
			return err
		}
	}
	p.meter = New(cfg, ledger)
	wfcore.Provide[wfcore.TokenMeter](cx, p.meter)
	wfcore.Provide[*Meter](cx, p.meter)
	return nil
}

func (p *meterPlugin) Shutdown() {
	if p.meter != nil && p.meter.ledger != nil {
		_ = p.meter.ledger.Close()
	}
}
