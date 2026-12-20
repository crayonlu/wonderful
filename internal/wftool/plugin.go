package wftool

import "github.com/crayonlu/wonderful/internal/wfcore"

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
	wfcore.Provide[wfcore.ToolRegistry](cx, p.reg)
	wfcore.Provide[wfcore.ToolRegistrar](cx, p.reg)
	return nil
}

func (p *registryPlugin) Shutdown() {}
