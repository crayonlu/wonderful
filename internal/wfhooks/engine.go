package wfhooks

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Engine adapts a Dispatcher to the engine seams (model request, compaction)
// and the run lifecycle (session, prompt, stop, interrupt).
type Engine struct {
	D         *Dispatcher
	SessionID string
	Cwd       string
}

// NewEngine wraps a dispatcher for one run.
func NewEngine(d *Dispatcher, sessionID, cwd string) *Engine {
	return &Engine{D: d, SessionID: sessionID, Cwd: cwd}
}

func (e *Engine) fire(ctx context.Context, ev *Event) Outcome {
	if e == nil || e.D == nil {
		return Outcome{}
	}
	ev.SessionID = e.SessionID
	ev.Cwd = e.Cwd
	return e.D.Run(ctx, ev)
}

// SessionStart fires SessionStart.
func (e *Engine) SessionStart(ctx context.Context) Outcome {
	return e.fire(ctx, &Event{Name: SessionStart})
}

// UserPromptSubmit fires UserPromptSubmit with the prompt text.
func (e *Engine) UserPromptSubmit(ctx context.Context, prompt string) Outcome {
	return e.fire(ctx, &Event{Name: UserPromptSubmit, Prompt: prompt})
}

// Stop fires Stop. Block asks the caller for another turn (capped by the caller).
func (e *Engine) Stop(ctx context.Context) Outcome {
	return e.fire(ctx, &Event{Name: Stop})
}

// Interrupt fires Interrupt after an interrupted turn.
func (e *Engine) Interrupt(ctx context.Context) Outcome {
	return e.fire(ctx, &Event{Name: Interrupt})
}

// SessionEnd fires SessionEnd.
func (e *Engine) SessionEnd(ctx context.Context) { e.fire(ctx, &Event{Name: SessionEnd}) }

// PreModelRequest fires PreModelRequest. Its decision is advisory: only tool
// hooks may block, so this never fails the turn.
func (e *Engine) PreModelRequest(ctx context.Context, req *wfcore.Request) error {
	if req == nil {
		return nil
	}
	e.fire(ctx, &Event{Name: PreModelRequest, Extra: map[string]any{
		"model": req.Model, "messages": len(req.Messages),
	}})
	return nil
}

// PostModelResponse fires PostModelResponse.
func (e *Engine) PostModelResponse(ctx context.Context, req *wfcore.Request) {
	e.fire(ctx, &Event{Name: PostModelResponse})
}

// PreCompact reports whether compaction may run.
func (e *Engine) PreCompact(ctx context.Context) (bool, string) {
	out := e.fire(ctx, &Event{Name: PreCompact})
	return out.Decision == Allow, out.Reason
}

// PostCompact fires PostCompact only when a compaction happened.
func (e *Engine) PostCompact(ctx context.Context) { e.fire(ctx, &Event{Name: PostCompact}) }

// PostToolUseFailure fires PostToolUseFailure for a tool call that returned an
// error result (BF-0601-EVENTS). Its decision is advisory, like PostToolUse.
func (e *Engine) PostToolUseFailure(ctx context.Context, toolName string, input json.RawMessage, output string) Outcome {
	return e.fire(ctx, &Event{Name: PostToolUseFailure, ToolName: toolName, ToolInput: input, ToolOutput: output})
}

// Notification fires Notification when the agent surfaces something a human
// should notice, such as an ask_user question awaiting an answer.
func (e *Engine) Notification(ctx context.Context, kind, message string) Outcome {
	return e.fire(ctx, &Event{Name: Notification, Extra: map[string]any{"kind": kind, "message": message}})
}

// TaskCreated fires TaskCreated when a team board task is created.
func (e *Engine) TaskCreated(ctx context.Context, id, subject string) Outcome {
	return e.fire(ctx, &Event{Name: TaskCreated, Extra: map[string]any{"task_id": id, "subject": subject}})
}

// TaskCompleted fires TaskCompleted when a team board task moves to completed.
func (e *Engine) TaskCompleted(ctx context.Context, id, subject string) Outcome {
	return e.fire(ctx, &Event{Name: TaskCompleted, Extra: map[string]any{"task_id": id, "subject": subject}})
}

// TeammateIdle fires TeammateIdle when a teammate has no in-progress task left.
func (e *Engine) TeammateIdle(ctx context.Context, member string) Outcome {
	return e.fire(ctx, &Event{Name: TeammateIdle, Extra: map[string]any{"teammate": member}})
}

// SubagentStart fires SubagentStart when the runtime admits a subagent.
func (e *Engine) SubagentStart(ctx context.Context, id, name, kind string) Outcome {
	return e.fire(ctx, &Event{Name: SubagentStart, Extra: map[string]any{"subagent_id": id, "name": name, "kind": kind}})
}

// SubagentStop fires SubagentStop when a subagent settles.
func (e *Engine) SubagentStop(ctx context.Context, id, name, stopReason string) Outcome {
	return e.fire(ctx, &Event{Name: SubagentStop, Extra: map[string]any{"subagent_id": id, "name": name, "stop_reason": stopReason}})
}

var (
	_ wfcore.ModelHook   = (*Engine)(nil)
	_ wfcore.CompactHook = (*Engine)(nil)
)
