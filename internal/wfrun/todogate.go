package wfrun

import (
	"os"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfplan"
)

// buildTodoNudger wires the todo gate when the plan plugin is in the graph.
// Default cap is wfplan.DefaultTodoGateNudges; `todo_gate_nudges` in
// [plugins.options."tool.todo"] overrides it, and a negative value disables it.
func buildTodoNudger(running *wfcore.Running, cfgPath string) wfcore.TodoGate {
	cx := running.Ctx(wfplan.PluginID)
	if cx == nil {
		return nil
	}
	svc, ok := wfcore.Get[*wfplan.TodoService](cx)
	if !ok || svc == nil {
		return nil
	}
	max := wfplan.DefaultTodoGateNudges
	if cfgPath == "" {
		cfgPath = os.Getenv("WF_CONFIG")
	}
	if sec, ok := wfconfig.PluginOptions(cfgPath, string(wfplan.PluginID)); ok {
		if v, ok := sec["todo_gate_nudges"].(int64); ok {
			max = int(v)
		}
	}
	if max < 0 {
		return nil
	}
	return wfplan.NewNudger(svc, max)
}
