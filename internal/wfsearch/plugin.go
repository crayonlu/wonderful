package wfsearch

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in search plugin id.
const PluginID wfcore.PluginID = "tool.search"

type searchPlugin struct{ svc *Service }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&searchPlugin{}).Meta() },
		New:  func() wfcore.Plugin { return &searchPlugin{} },
	})
}

func (p *searchPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Features: wfcore.CapFSRead, Requires: []wfcore.PluginID{"tool.registry"},
		ABI: wfcore.PluginABI,
	}
}

func (p *searchPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing", Msg: "tool.search requires tool.registry"}
	}
	root := wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	svc, err := New(root, Config{RespectGitignore: true})
	if err != nil {
		return err
	}
	p.svc = svc
	for name, tool := range map[string]wfcore.Tool{
		"grep":            GrepTool{S: svc},
		"glob":            GlobTool{S: svc},
		"list_dir":        ListDirTool{S: svc},
		"filename_search": FilenameSearchTool{S: svc},
	} {
		if err := reg.Register(name, tool); err != nil {
			return err
		}
	}
	wfcore.Provide[*Service](cx, svc)
	return nil
}

func (p *searchPlugin) Shutdown() {}
