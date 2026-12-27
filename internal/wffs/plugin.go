package wffs

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in fs plugin id.
const PluginID wfcore.PluginID = "tool.fs"

type fsPlugin struct{ svc *Service }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{
				ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
				Features: wfcore.CapFSRead | wfcore.CapFSWrite,
				Requires: []wfcore.PluginID{"tool.registry"},
				ABI:      wfcore.PluginABI,
			}
		},
		New: func() wfcore.Plugin { return &fsPlugin{} },
	})
}

func (p *fsPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Features: wfcore.CapFSRead | wfcore.CapFSWrite,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *fsPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing",
			Msg: "tool.fs requires tool.registry", Hint: "enable tool.registry"}
	}
	root := wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	svc, err := New(root, Config{Freshness: true, PathLock: true})
	if err != nil {
		return err
	}
	p.svc = svc
	for name, tool := range map[string]wfcore.Tool{
		"read":  ReadTool{S: svc},
		"write": WriteTool{S: svc},
		"edit":  EditTool{S: svc},
	} {
		if err := reg.Register(name, tool); err != nil {
			return err
		}
	}
	wfcore.Provide[*Service](cx, svc)
	return nil
}

func (p *fsPlugin) Shutdown() {}
