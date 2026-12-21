package wfrun

import (
	"context"
	"os"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmemory"
	"github.com/crayonlu/wonderful/internal/wfprompt"
)

// PlanTemplate is injected as its own frozen segment for --plan runs, so the
// plan instructions never disturb the identity segment.
const PlanTemplate = `## Plan mode

You are in plan mode: only read-only tools run. Write the plan to plan.md, then call exit_plan_mode.`

// buildPrompt assembles the system prompt and dynamic context. A missing
// assembler falls back to the built-in string so the binary still runs.
func buildPrompt(ctx context.Context, running *wfcore.Running, req wfcli.HeadlessRequest, model string, plan bool) (*wfprompt.Assembly, error) {
	cx := running.Ctx(wfprompt.PluginID)
	if cx == nil {
		return nil, nil
	}
	a, ok := wfcore.Get[*wfprompt.Assembler](cx)
	if !ok || a == nil {
		return nil, nil
	}
	if plan {
		a.Add(wfprompt.NewStatic("plan_mode", wfprompt.KindPolicy, 30, PlanTemplate))
	}
	ws := os.Getenv("WF_WORKSPACE")
	if ws == "" {
		ws, _ = os.Getwd()
	}
	pc := &wfprompt.Context{
		Workspace: ws,
		GitRoot:   wfprompt.FindGitRoot(ws),
		Model:     model,
		SessionID: req.SessionID,
		Tools:     toolDocs(running),
		Memory:    memoryEntrypoint(ctx, running),
	}
	return a.Assemble(ctx, pc)
}

func memoryEntrypoint(ctx context.Context, running *wfcore.Running) string {
	cx := running.Ctx(wfmemory.PluginID)
	if cx == nil {
		return ""
	}
	s, ok := wfcore.Get[*wfmemory.Store](cx)
	if !ok {
		return ""
	}
	return s.Entrypoints(ctx)
}

func toolDocs(running *wfcore.Running) []wfcore.ToolDoc {
	cx := running.Ctx("tool.registry")
	if cx == nil {
		return nil
	}
	cat, ok := wfcore.Get[wfcore.ToolCatalog](cx)
	if !ok {
		return nil
	}
	return cat.Catalog()
}
