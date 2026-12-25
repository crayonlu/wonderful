package wfengine_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wftool"
)

type progTool struct {
	fn func(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error)
}

func (t progTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}
func (progTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (progTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (progTool) IsReadOnly() bool                          { return true }
func (progTool) RequiresUserInteraction() bool             { return false }
func (t progTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	return t.fn(ctx, args)
}

type agentSink struct {
	mu  sync.Mutex
	evs []wfcore.AgentEvent
}

func (s *agentSink) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	s.mu.Lock()
	s.evs = append(s.evs, ev)
	s.mu.Unlock()
	return nil
}

func (s *agentSink) progressFrames() []wfcore.ToolProgressed {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []wfcore.ToolProgressed
	for _, e := range s.evs {
		if p, ok := e.(wfcore.ToolProgressed); ok {
			out = append(out, p)
		}
	}
	return out
}

// A long tool's mid-call frames must reach the streaming consumer, and must not
// leak into the model context: only the final result is sent to the provider.
func TestToolProgressReachesSinkNotContext(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	if err := reg.Register("chatty", progTool{fn: func(ctx context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
		wfcore.ReportToolProgress(ctx, "chunk", map[string]any{"text": "building 1/3"})
		wfcore.ReportToolProgress(ctx, "chunk", map[string]any{"text": "building 2/3"})
		return &wfcore.ToolResult{Content: "built"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "chatty"), {FinishReason: message.StopToolUse}}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	sink := &agentSink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Registry: reg, Events: &sink2{}, AgentSink: sink})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "build it")}}); err != nil {
		t.Fatal(err)
	}
	frames := sink.progressFrames()
	if len(frames) != 2 {
		t.Fatalf("progress frames = %d, want 2", len(frames))
	}
	if frames[0].Kind != "chunk" || frames[0].ID != "c1" {
		t.Fatalf("frame = %+v", frames[0])
	}
	// The provider must never see the progress text.
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	for _, it := range reqs[1] {
		if strings.Contains(spew(it), "building 1/3") {
			t.Fatalf("progress text leaked into the model context: %s", spew(it))
		}
	}
}

// A tool can append follow-up messages; they must land after its result and be
// visible to the next request, in order.
func TestToolFollowUpsRideAfterResult(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	if err := reg.Register("nudge", progTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "ok", FollowUps: []message.Message{
			message.ItemUser{ID: "fu1", Content: []message.Content{{Type: "text", Text: "continue with tests"}}},
		}}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "nudge"), {FinishReason: message.StopToolUse}}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Registry: reg, Events: &sink2{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "go")}}); err != nil {
		t.Fatal(err)
	}
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	idxResult, idxFollow := -1, -1
	for i, it := range reqs[1] {
		switch v := it.(type) {
		case message.ItemToolResult:
			if v.ID == "c1" {
				idxResult = i
			}
		case message.ItemUser:
			if v.ID == "fu1" {
				idxFollow = i
			}
		}
	}
	if idxResult < 0 || idxFollow < 0 {
		t.Fatalf("missing result=%d follow=%d in %s", idxResult, idxFollow, spew(reqs[1]))
	}
	if idxFollow != idxResult+1 {
		t.Fatalf("follow-up at %d, result at %d (must be adjacent and after)", idxFollow, idxResult)
	}
}

// A reminder is advisory text the tool attaches to its own output.
func TestToolReminderAppendedToContent(t *testing.T) {
	reg := wftool.New(wftool.Options{})
	if err := reg.Register("hint", progTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "body", Reminders: []string{"the lockfile changed"}}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{{ID: "c1", Name: "hint", Args: json.RawMessage(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res[0].Content, "body") || !strings.Contains(res[0].Content, "[reminder] the lockfile changed") {
		t.Fatalf("content = %q", res[0].Content)
	}
}

// sink2 is a minimal engine EventSink (turn events), separate from the agent
// sink under test.
type sink2 struct{}

func (*sink2) Emit(wfengine.Event) {}

func spew(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
