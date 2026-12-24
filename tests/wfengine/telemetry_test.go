package wfengine_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

type recSink struct {
	mu     sync.Mutex
	tools  []string
	llms   int
	turns  []wfcore.ExitKind
	sess   []string
	turnID []string
}

func (r *recSink) Tool(session, turn, tool string, d time.Duration, ok bool) {
	r.mu.Lock()
	r.tools = append(r.tools, tool)
	r.sess = append(r.sess, session)
	r.mu.Unlock()
}

func (r *recSink) LLM(_, _ string, _ time.Duration, _ wfcore.Usage) {
	r.mu.Lock()
	r.llms++
	r.mu.Unlock()
}

func (r *recSink) Turn(session, turn string, _ time.Duration, reason wfcore.ExitKind) {
	r.mu.Lock()
	r.turns = append(r.turns, reason)
	r.turnID = append(r.turnID, turn)
	r.sess = append(r.sess, session)
	r.mu.Unlock()
}

// The engine records exactly one tool span per execution, one llm span per
// request and one turn span, with the session and turn ids attached.
func TestEngineEmitsTelemetrySpans(t *testing.T) {
	ok := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "ran"}, nil
	}}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "echo"), {FinishReason: message.StopToolUse}}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	rec := &recSink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{"echo": ok}, Events: &sink2{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		SessionID: "s1", Chain: "c", Model: "m",
		Messages:  []message.Message{user("u1", "go")},
		Telemetry: rec,
	}); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.tools) != 1 || rec.tools[0] != "echo" {
		t.Fatalf("tool spans = %v", rec.tools)
	}
	if rec.llms != 2 {
		t.Fatalf("llm spans = %d, want 2 (one per request)", rec.llms)
	}
	if len(rec.turns) != 1 || rec.turns[0] != wfcore.ExitStop {
		t.Fatalf("turn spans = %v", rec.turns)
	}
	if rec.turnID[0] == "" || rec.sess[0] != "s1" {
		t.Fatalf("session/turn ids missing: sess=%v turn=%v", rec.sess, rec.turnID)
	}
}
