package wfshell

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in shell plugin id.
const PluginID wfcore.PluginID = "tool.shell"

type shellPlugin struct{ svc *Service }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta {
			return wfcore.PluginMeta{
				ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
				Features:    wfcore.CapProcSpawn | wfcore.CapFSWrite,
				Permissions: wfcore.Permissions{Exec: true},
				Requires:    []wfcore.PluginID{"tool.registry"},
				ABI:         wfcore.PluginABI,
			}
		},
		New: func() wfcore.Plugin { return &shellPlugin{} },
	})
}

func (p *shellPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Features:    wfcore.CapProcSpawn | wfcore.CapFSWrite,
		Permissions: wfcore.Permissions{Exec: true},
		Requires:    []wfcore.PluginID{"tool.registry"},
		ABI:         wfcore.PluginABI,
	}
}

func (p *shellPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing", Msg: "tool.shell requires tool.registry"}
	}
	root := wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	svc, err := New(root, Config{})
	if err != nil {
		return err
	}
	p.svc = svc
	for name, tool := range map[string]wfcore.Tool{
		"run_shell": RunShellTool{S: svc},
		"wait_job":  WaitJobTool{S: svc},
		"stop_job":  StopJobTool{S: svc},
	} {
		if err := reg.Register(name, tool); err != nil {
			return err
		}
	}
	wfcore.Provide[*Service](cx, svc)
	return nil
}

func (p *shellPlugin) Shutdown() {}
