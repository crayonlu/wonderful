package wfoutput

import (
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in output shaping plugin id.
const PluginID wfcore.PluginID = "tool.output"

type outputPlugin struct{ svc *Service }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&outputPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &outputPlugin{} },
	})
}

func (p *outputPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Features: wfcore.CapFSRead,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *outputPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing",
			Msg: "tool.output requires tool.registry"}
	}
	setter, ok := wfcore.Get[wfcore.ToolShapeSetter](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "shape_setter_missing",
			Msg: "tool.output requires the tool registry shape hook"}
	}
	cfg, err := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	if err != nil {
		return err
	}
	p.svc = NewService(cfg)
	setter.SetShaper(p.svc.ShapeResult)
	if err := reg.Register("recall", RecallTool{S: p.svc}); err != nil {
		return err
	}
	wfcore.Provide[*Service](cx, p.svc)
	p.svc.StartCleanup()
	return nil
}

func (p *outputPlugin) Shutdown() {
	if p.svc != nil {
		p.svc.Stop()
	}
}
