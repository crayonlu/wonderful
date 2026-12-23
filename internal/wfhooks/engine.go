package wfhooks

import (
	"context"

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

var (
	_ wfcore.ModelHook   = (*Engine)(nil)
	_ wfcore.CompactHook = (*Engine)(nil)
)
