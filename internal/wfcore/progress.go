package wfcore

import (
	"context"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// ToolProgress is one mid-call progress frame a long-running tool emits so the
// model and the streaming consumer are not blind while it works. It mirrors
// grok-build's tool_call_progress frame: a producer-defined kind and an
// arbitrary JSON body.
type ToolProgress struct {
	CallID  message.ToolCallID
	Kind    string
	Payload any
}

// ProgressSink receives progress frames during a tool batch.
type ProgressSink func(gen message.Generation, p ToolProgress)

type progressKey struct{}

type progressState struct {
	call message.ToolCallID
	gen  message.Generation
	sink ProgressSink
	mu   sync.Mutex
}

// WithToolProgress attaches a progress sink to ctx for one tool call. The
// registry and the engine both use it, so a tool only needs to call
// ReportToolProgress and never has to know who is listening.
func WithToolProgress(ctx context.Context, call message.ToolCallID, gen message.Generation, sink ProgressSink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, &progressState{call: call, gen: gen, sink: sink})
}

// ReportToolProgress emits one mid-call frame. With no sink attached (a direct
// unit test, a nested run) it is a no-op.
func ReportToolProgress(ctx context.Context, kind string, payload any) {
	st, ok := ctx.Value(progressKey{}).(*progressState)
	if !ok || st == nil {
		return
	}
	st.mu.Lock()
	sink, gen, call := st.sink, st.gen, st.call
	st.mu.Unlock()
	if sink != nil {
		sink(gen, ToolProgress{CallID: call, Kind: kind, Payload: payload})
	}
}
