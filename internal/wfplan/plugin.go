package wfplan

import (
	"os"
	"path/filepath"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in todo/plan plugin id.
const PluginID wfcore.PluginID = "tool.todo"

type planPlugin struct{ tools *PlanTools }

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
		New: func() wfcore.Plugin { return &planPlugin{} },
	})
}

func (p *planPlugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{
		ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTool,
		Features: wfcore.CapFSRead | wfcore.CapFSWrite,
		Requires: []wfcore.PluginID{"tool.registry"},
		ABI:      wfcore.PluginABI,
	}
}

func (p *planPlugin) Init(cx *wfcore.PluginCtx) error {
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](cx)
	if !ok {
		return &wfcore.WFError{Code: wfcore.WF3005, Op: "tool_registry_missing", Msg: "tool.todo requires tool.registry"}
	}
	root := wfcore.ScopeString(cx.Context(), wfcore.ScopeWorkspace, "WF_WORKSPACE")
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	p.tools = &PlanTools{
		Gate:     NewGate(filepath.Join(root, "plan.md")),
		Todo:     NewTodoService(),
		PlanFile: filepath.Join(root, "plan.md"),
	}
	for name, tool := range map[string]wfcore.Tool{
		"todo":            TodoTool{P: p.tools},
		"enter_plan_mode": EnterPlanModeTool{P: p.tools},
		"exit_plan_mode":  ExitPlanModeTool{P: p.tools},
		"plan_status":     PlanStatusTool{P: p.tools},
	} {
		if err := reg.Register(name, tool); err != nil {
			return err
		}
	}
	// Add, never replace: the approval policy and the plan gate both apply.
	if adder, ok := wfcore.Get[wfcore.ToolGuardAdder](cx); ok {
		adder.AddWriteGuard(p.tools.Gate.CheckTool)
	}
	wfcore.Provide[*Gate](cx, p.tools.Gate)
	wfcore.Provide[*TodoService](cx, p.tools.Todo)
	return nil
}

func (p *planPlugin) Shutdown() {}
