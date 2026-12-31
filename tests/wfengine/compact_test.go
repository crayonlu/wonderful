package wfengine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

// fakeLog is an in-memory TurnLog that applies compaction like the durable one.
type fakeLog struct {
	msgs        []message.Message
	compactions []wfcore.CompactionEvent
}

func (l *fakeLog) Recover() error                       { return nil }
func (l *fakeLog) NextGeneration() message.Generation   { return 1 }
func (l *fakeLog) Messages() ([]message.Message, error) { return l.msgs, nil }
func (l *fakeLog) RecordAssistant(_ message.Generation, a message.ItemAssistant, calls []message.ItemToolCall) error {
	l.msgs = append(l.msgs, a)
	for _, c := range calls {
		l.msgs = append(l.msgs, c)
	}
	return nil
}
func (l *fakeLog) RecordToolResults(_ message.Generation, results []message.ItemToolResult) error {
	for _, r := range results {
		l.msgs = append(l.msgs, r)
	}
	return nil
}
func (l *fakeLog) RecordTurnEnd(message.Generation, wfcore.ExitReason) error { return nil }
func (l *fakeLog) RecordUser(m message.ItemUser) error {
	l.msgs = append(l.msgs, m)
	return nil
}
func (l *fakeLog) RecordCompaction(_ message.Generation, ev wfcore.CompactionEvent) error {
	l.compactions = append(l.compactions, ev)
	head := l.msgs[0]
	tail := append([]message.Message(nil), l.msgs[ev.FirstKept:]...)
	l.msgs = []message.Message{head, message.ItemSummary{FirstKept: ev.FirstKept, Text: ev.Summary}}
	l.msgs = append(l.msgs, tail...)
	return nil
}

type fakeCompactor struct {
	calls int
	err   error
}

func (c *fakeCompactor) Compact(context.Context, []message.Message) (*wfcore.CompactOutcome, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	if c.calls > 1 {
		return nil, nil
	}
	return &wfcore.CompactOutcome{Event: &wfcore.CompactionEvent{
		Summary: "## Goal\n\nsummary", RuntimeState: "<runtime-state/>",
		FirstKept: 2, TokensBefore: 1000, TokensAfter: 100, Trigger: "auto", Mode: "summary", Level: 1,
	}}, nil
}

// The engine compacts before the first request, commits the event, and sends
// the re-derived view.
func TestEngineCompactsBeforeRequest(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "hi"}, {FinishReason: message.StopEndTurn}}},
	}}
	log := &fakeLog{msgs: []message.Message{
		user("u1", "first"),
		message.ItemAssistant{Gen: 1, Stop: message.StopEndTurn, Content: []message.AssistantBlock{{Type: "text", Text: "a1"}}},
		user("u2", "second"),
		message.ItemAssistant{Gen: 1, Stop: message.StopEndTurn, Content: []message.AssistantBlock{{Type: "text", Text: "a2"}}},
		user("u3", "third"),
	}}
	comp := &fakeCompactor{}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c", Model: "m", Log: log, Compactor: comp})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("exit = %s", out.Reason.Kind)
	}
	if len(log.compactions) != 1 {
		t.Fatalf("compactions = %d, want 1", len(log.compactions))
	}
	reqs := p.requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	sent := reqs[0]
	if len(sent) < 2 {
		t.Fatalf("sent %d messages", len(sent))
	}
	if _, ok := sent[1].(message.ItemSummary); !ok {
		t.Fatalf("second sent message is %T, want summary", sent[1])
	}
}

// A compaction that cannot fit the window stops the turn with WF4203.
func TestEngineCompactionOverflowStops(t *testing.T) {
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "x"}}}}}
	comp := &fakeCompactor{err: &wfcore.WFError{Code: wfcore.WF4203, Op: "still_over_window", Msg: "too big"}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink{}})
	_, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c2", Model: "m", Compactor: comp})
	if wfcore.CodeOf(err) != wfcore.WF4203 {
		t.Fatalf("err = %v, want WF4203", err)
	}
}

// A non-fatal compaction error leaves the request alone.
func TestEngineCompactionErrorIsIgnored(t *testing.T) {
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "ok"}, {FinishReason: message.StopEndTurn}}}}}
	comp := &fakeCompactor{err: errors.New("no cut point")}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c3", Model: "m", Compactor: comp})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("exit = %s", out.Reason.Kind)
	}
}
