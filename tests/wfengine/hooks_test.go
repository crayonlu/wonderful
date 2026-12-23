package wfengine_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

type recordCompactHook struct {
	allow bool
	pre   int
	post  int
}

func (h *recordCompactHook) PreCompact(context.Context) (bool, string) {
	h.pre++
	return h.allow, "refused"
}

func (h *recordCompactHook) PostCompact(context.Context) { h.post++ }

type recordModelHook struct {
	pre  int
	post int
}

func (h *recordModelHook) PreModelRequest(context.Context, *wfcore.Request) error {
	h.pre++
	return nil
}

func (h *recordModelHook) PostModelResponse(context.Context, *wfcore.Request) { h.post++ }

// AC-01: a PreCompact refusal skips compaction and no PostCompact follows.
func TestEnginePreCompactRefusalSkipsPostCompact(t *testing.T) {
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "ok"}, {FinishReason: message.StopEndTurn}}}}}
	comp := &fakeCompactor{}
	h := &recordCompactHook{allow: false}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "h1", Model: "m", Compactor: comp, CompactHook: h,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("exit = %s", out.Reason.Kind)
	}
	if h.pre != 1 {
		t.Fatalf("pre = %d", h.pre)
	}
	if comp.calls != 0 {
		t.Fatalf("compactor ran %d times despite refusal", comp.calls)
	}
	if h.post != 0 {
		t.Fatalf("post fired %d times without compaction", h.post)
	}
}

// AC-01: an allowed compaction fires PostCompact exactly once.
func TestEngineAllowedCompactionFiresPostCompact(t *testing.T) {
	log := &fakeLog{msgs: []message.Message{
		user("u1", "one"),
		message.ItemAssistant{Gen: 1, Stop: message.StopEndTurn, Content: []message.AssistantBlock{{Type: "text", Text: "a1"}}},
		user("u2", "two"),
		message.ItemAssistant{Gen: 1, Stop: message.StopEndTurn, Content: []message.AssistantBlock{{Type: "text", Text: "a2"}}},
		user("u3", "three"),
	}}
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "ok"}, {FinishReason: message.StopEndTurn}}}}}
	h := &recordCompactHook{allow: true}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "h2", Model: "m", Log: log, Compactor: &fakeCompactor{}, CompactHook: h,
	}); err != nil {
		t.Fatal(err)
	}
	if len(log.compactions) != 1 {
		t.Fatalf("compactions = %d", len(log.compactions))
	}
	if h.post != 1 {
		t.Fatalf("post = %d, want 1", h.post)
	}
}

// AC-01: the model hook brackets every provider request.
func TestEngineModelHookBracketsRequests(t *testing.T) {
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "ok"}, {FinishReason: message.StopEndTurn}}}}}
	h := &recordModelHook{}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "h3", Model: "m", ModelHook: h,
	}); err != nil {
		t.Fatal(err)
	}
	if h.pre != 1 || h.post != 1 {
		t.Fatalf("model hook pre=%d post=%d", h.pre, h.post)
	}
}
