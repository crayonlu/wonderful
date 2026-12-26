package wfengine_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wfplan"
)

// TodoGate: a model that stops with plain text while todos remain open is
// nudged back into work, up to the cap, and stops normally afterwards.
// Every nudge is persisted so a resumed replay sends the same request.
func TestTodoGateNudgesThenStops(t *testing.T) {
	st, err := wfdurable.OpenSQLite(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	conv := wfdurable.RootConversationID
	ctx := context.Background()
	if _, err := s.AppendUser(ctx, conv, "do the tasks"); err != nil {
		t.Fatal(err)
	}

	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "pausing"}, {FinishReason: message.StopEndTurn}}},
		{deltas: []wfcore.Delta{{Text: "still pausing"}, {FinishReason: message.StopEndTurn}}},
		{deltas: []wfcore.Delta{{Text: "all done"}, {FinishReason: message.StopEndTurn}}},
	}}
	g := &countingGate{max: 2, inner: wfplan.TodoGate{}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	out, err := eng.RunTurn(ctx, &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Log: s.ConversationLog(conv), TodoGate: g,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("exit = %s, want stop", out.Reason.Kind)
	}
	if p.callCount() != 3 {
		t.Fatalf("model called %d times, want 3 (initial + 2 nudges)", p.callCount())
	}

	// Durable transcript holds the nudges as user items; a resumed read sees them.
	msgs, err := s.ConversationLog(conv).Messages()
	if err != nil {
		t.Fatal(err)
	}
	nudges := 0
	for _, m := range msgs {
		if u, ok := m.(message.ItemUser); ok && u.SyntheticReason == message.SyntheticSystemReminder &&
			strings.Contains(textOfContents(u.Content), "unfinished todo") {
			nudges++
		}
	}
	if nudges != 2 {
		t.Fatalf("persisted nudges = %d, want 2 (replay must equal sent)", nudges)
	}
}

type countingGate struct {
	n     int
	max   int
	inner wfplan.TodoGate
}

func (g *countingGate) Nudge() (string, bool) {
	msg, ok := g.inner.Evaluate([]string{"step one", "step two"}, g.n, g.max)
	if ok {
		g.n++
	}
	return msg, ok
}

func textOfContents(cs []message.Content) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(c.Text)
	}
	return b.String()
}

// Without todos the gate returns false and the engine stops immediately.
func TestTodoGateStopsWhenTodosDone(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	stub := &emptyGate{}
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "hi")}, TodoGate: stub,
	})
	if err != nil || out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if p.callCount() != 1 {
		t.Fatalf("model called %d times, want 1", p.callCount())
	}
}

type emptyGate struct{}

func (emptyGate) Nudge() (string, bool) {
	return (wfplan.TodoGate{}).Evaluate(nil, 0, 3)
}
