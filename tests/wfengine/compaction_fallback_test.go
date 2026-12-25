package wfengine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

type agentEventRecorder struct {
	errors []wfcore.WFCode
}

func (r *agentEventRecorder) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	if e, ok := ev.(wfcore.ErrorEvent); ok {
		r.errors = append(r.errors, e.Code)
	}
	return nil
}

type failingCompactLog struct {
	*fakeLog
	err error
}

func (l *failingCompactLog) RecordCompaction(_ message.Generation, _ wfcore.CompactionEvent) error {
	return l.err
}

type countingCompactHook struct{ post int }

func (h *countingCompactHook) PreCompact(context.Context) (bool, string) { return true, "" }
func (h *countingCompactHook) PostCompact(context.Context)               { h.post++ }

// A non-fatal compaction failure falls back to uncompressed messages, but the
// failure is surfaced on the agent sink instead of disappearing.
func TestCompactionFallbackEmitsErrorEvent(t *testing.T) {
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "ok"}, {FinishReason: message.StopEndTurn}}}}}
	comp := &fakeCompactor{err: &wfcore.WFError{Code: wfcore.WF4202, Op: "summary_truncated", Msg: "hit limit"}}
	rec := &agentEventRecorder{}
	eng := wfengine.New(wfengine.Options{Provider: p, AgentSink: rec})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "cb", Model: "m", Compactor: comp})
	if err != nil || out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("run should continue uncompressed: out=%+v err=%v", out, err)
	}
	if len(rec.errors) == 0 || rec.errors[0] != wfcore.WF4202 {
		t.Fatalf("expected WF4202 ErrorEvent on sink, got %v", rec.errors)
	}
}

// When persisting the compaction to the durable log fails, the turn neither
// sends an unpersisted summary nor fires PostCompact, and the failure is
// reported on the agent sink.
func TestRecordCompactionFailureNoPostCompactAndReported(t *testing.T) {
	p := &fakeProvider{steps: []step{{deltas: []wfcore.Delta{{Text: "ok"}, {FinishReason: message.StopEndTurn}}}}}
	base := &fakeLog{msgs: []message.Message{
		user("u1", "first"),
		message.ItemAssistant{Gen: 1, Stop: message.StopEndTurn},
		user("u2", "second"),
		user("u3", "third"),
	}}
	flog := &failingCompactLog{fakeLog: base, err: errors.New("disk full")}
	comp := &fakeCompactor{}
	rec := &agentEventRecorder{}
	hook := &countingCompactHook{}
	eng := wfengine.New(wfengine.Options{Provider: p, AgentSink: rec})
	_, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "cl", Model: "m", Log: flog, Compactor: comp, CompactHook: hook,
	})
	if err != nil {
		t.Fatal(err)
	}
	if hook.post != 0 {
		t.Fatalf("PostCompact fired %d times though RecordCompaction failed", hook.post)
	}
	reqs := p.requests()
	if len(reqs) == 0 || len(reqs[0]) == 0 {
		t.Fatal("no request sent")
	}
	for _, m := range reqs[0] {
		if _, ok := m.(message.ItemSummary); ok {
			t.Fatal("unpersisted summary was sent to model")
		}
	}
	if len(rec.errors) == 0 {
		t.Fatal("RecordCompaction failure produced no ErrorEvent")
	}
}
