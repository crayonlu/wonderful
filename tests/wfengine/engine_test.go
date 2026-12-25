package wfengine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

type step struct{ deltas []wfcore.Delta }

type fakeProvider struct {
	mu    sync.Mutex
	steps []step
	reqs  [][]message.Message
	tools [][]wfcore.ToolDoc
	calls int
}

func (p *fakeProvider) Stream(_ context.Context, req *wfcore.Request) (wfcore.Stream, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, append([]message.Message{}, req.Messages...))
	p.tools = append(p.tools, append([]wfcore.ToolDoc{}, req.Tools...))
	i := p.calls
	p.calls++
	p.mu.Unlock()
	if i >= len(p.steps) {
		i = len(p.steps) - 1
	}
	return &fakeStream{deltas: p.steps[i].deltas}, nil
}

func (p *fakeProvider) requests() [][]message.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]message.Message{}, p.reqs...)
}

func (p *fakeProvider) toolDocs() [][]wfcore.ToolDoc {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]wfcore.ToolDoc{}, p.tools...)
}

func (p *fakeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type fakeStream struct{ deltas []wfcore.Delta }

func (s *fakeStream) Next() (wfcore.Delta, bool, error) {
	if len(s.deltas) == 0 {
		return wfcore.Delta{}, false, nil
	}
	d := s.deltas[0]
	s.deltas = s.deltas[1:]
	return d, true, nil
}

type fakeTool struct {
	fn func(context.Context, json.RawMessage) (*wfcore.ToolResult, error)
}

func (t fakeTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t fakeTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (t fakeTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t fakeTool) IsReadOnly() bool                          { return true }
func (t fakeTool) RequiresUserInteraction() bool             { return false }
func (t fakeTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	return t.fn(ctx, args)
}

type sink struct {
	mu       sync.Mutex
	events   []wfengine.Event
	onFinish func(wfengine.Event)
	once     sync.Once
}

func (s *sink) Emit(e wfengine.Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	cb := s.onFinish
	s.mu.Unlock()
	if e.Type == wfengine.EventTurnFinished && cb != nil {
		s.once.Do(func() { cb(e) })
	}
}

func (s *sink) count(t wfengine.EventType) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.events {
		if e.Type == t {
			n++
		}
	}
	return n
}

func (s *sink) lastFinished() (wfengine.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.events) - 1; i >= 0; i-- {
		if s.events[i].Type == wfengine.EventTurnFinished {
			return s.events[i], true
		}
	}
	return wfengine.Event{}, false
}

func call(id, name string) wfcore.Delta {
	return wfcore.Delta{ToolCall: &message.ItemToolCall{ID: message.ToolCallID(id), Name: name, Arguments: json.RawMessage(`{}`)}}
}

func user(id, text string) message.ItemUser {
	return message.ItemUser{ID: message.MessageID(id), Content: []message.Content{{Type: "text", Text: text}}, Gen: 1}
}

func TestSteerInjectedAfterToolBatchBeforeNextRequest(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "slow"), {FinishReason: message.StopToolUse}}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	var eng *wfengine.Engine
	slow := fakeTool{fn: func(ctx context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
		_ = eng.Steer(ctx, "c1", []message.Message{user("s1", "steer now")})
		return &wfcore.ToolResult{Content: "tool ok"}, nil
	}}
	s := &sink{}
	eng = wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{"slow": slow}, Events: s})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "start")}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s", out.Reason.Kind)
	}
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if s.count(wfengine.EventTurnStarted) != 1 {
		t.Fatalf("TurnStarted = %d, want 1", s.count(wfengine.EventTurnStarted))
	}
	if s.count(wfengine.EventStepStarted) != 2 {
		t.Fatalf("StepStarted = %d, want 2", s.count(wfengine.EventStepStarted))
	}
	idxResult, idxSteer := -1, -1
	for i, it := range reqs[1] {
		switch v := it.(type) {
		case message.ItemToolResult:
			if v.ID == "c1" {
				idxResult = i
			}
		case message.ItemUser:
			if v.ID == "s1" {
				idxSteer = i
			}
		}
	}
	if idxResult < 0 || idxSteer < 0 || idxSteer <= idxResult {
		t.Fatalf("steer order wrong: result=%d steer=%d messages=%#v", idxResult, idxSteer, reqs[1])
	}
}

func TestFollowUpKeepsChain(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "first"}, {FinishReason: message.StopEndTurn}}},
		{deltas: []wfcore.Delta{{Text: "second"}, {FinishReason: message.StopEndTurn}}},
	}}
	s := &sink{}
	var eng *wfengine.Engine
	s.onFinish = func(wfengine.Event) {
		_ = eng.FollowUp(context.Background(), "c2", []message.Message{user("f1", "continue")})
	}
	eng = wfengine.New(wfengine.Options{Provider: p, Events: s})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c2", Model: "m", Messages: []message.Message{user("u", "start")}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Chain != "c2" || out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("outcome = %+v", out)
	}
	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}
	if s.count(wfengine.EventTurnStarted) != 2 {
		t.Fatalf("TurnStarted = %d, want 2 (initial + follow-up)", s.count(wfengine.EventTurnStarted))
	}
}

func TestInterruptClosesPendingToolCalls(t *testing.T) {
	started := make(chan struct{})
	p := &fakeProvider{steps: []step{{
		deltas: []wfcore.Delta{call("c1", "block"), {FinishReason: message.StopToolUse}},
	}}}
	block := fakeTool{fn: func(ctx context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := &sink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{"block": block}, Events: s})
	done := make(chan *wfcore.TurnOutcome, 1)
	go func() {
		out, _ := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c3", Model: "m", Messages: []message.Message{user("u", "start")}})
		done <- out
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("tool did not start")
	}
	if err := eng.Interrupt(context.Background(), "c3", wfcore.Cause{Kind: "user"}); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-done:
		if out == nil || out.Reason.Kind != wfcore.ExitInterrupted {
			t.Fatalf("outcome = %+v", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("engine did not stop after interrupt")
	}
	ev, ok := s.lastFinished()
	if !ok {
		t.Fatal("no TurnFinished event")
	}
	turn := &message.Turn{Gen: 1, Items: ev.Messages}
	if err := message.ValidateTurn(turn); err != nil {
		t.Fatalf("interrupt left orphan: %v", err)
	}
}

func TestGuardWarnThenPause(t *testing.T) {
	p := &fakeProvider{steps: []step{{
		deltas: []wfcore.Delta{call("c1", "fail"), {FinishReason: message.StopToolUse}},
	}}}
	fail := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return nil, errors.New("boom")
	}}
	s := &sink{}
	eng := wfengine.New(wfengine.Options{
		Provider: p, Tools: map[string]wfcore.Tool{"fail": fail}, Events: s,
		Config: wfengine.Config{LoopGuardThreshold: 3, LoopGuardWindow: 8},
	})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c4", Model: "m", Messages: []message.Message{user("u", "start")}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitPausedByGuard {
		t.Fatalf("reason = %s, want paused", out.Reason.Kind)
	}
	if s.count(wfengine.EventGuardWarning) < 2 {
		t.Fatalf("guard warnings = %d, want reminder+pause", s.count(wfengine.EventGuardWarning))
	}
	if p.callCount() != 6 {
		t.Fatalf("provider calls = %d, want 6 (3 warn + 3 pause)", p.callCount())
	}
}

func TestParallelToolsResultsInCallOrder(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "slow"), call("c2", "fast"), {FinishReason: message.StopToolUse}}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	slow := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		time.Sleep(40 * time.Millisecond)
		return &wfcore.ToolResult{Content: "slow"}, nil
	}}
	fast := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: "fast"}, nil
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{"slow": slow, "fast": fast}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c5", Model: "m", Messages: []message.Message{user("u", "start")}}); err != nil {
		t.Fatal(err)
	}
	req := p.requests()[1]
	var got []message.ToolCallID
	for _, it := range req {
		if tr, ok := it.(message.ItemToolResult); ok {
			got = append(got, tr.ID)
		}
	}
	if strings.Join(toStrings(got), ",") != "c1,c2" {
		t.Fatalf("result order = %v, want [c1 c2]", got)
	}
}

func toStrings(ids []message.ToolCallID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}

func TestInterruptEmitsTypedAgentTurnFinished(t *testing.T) {
	started := make(chan struct{})
	p := &fakeProvider{steps: []step{{
		deltas: []wfcore.Delta{call("c1", "block"), {FinishReason: message.StopToolUse}},
	}}}
	block := fakeTool{fn: func(ctx context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	bus := wfcore.NewEventBus(64)
	eng := wfengine.New(wfengine.Options{
		Provider: p, Tools: map[string]wfcore.Tool{"block": block},
		AgentSink: wfcore.BusSink{Bus: bus},
	})
	go func() {
		_, _ = eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c6", Model: "m", Messages: []message.Message{user("u", "start")}})
	}()
	<-started
	_ = eng.Interrupt(context.Background(), "c6", wfcore.Cause{Kind: "user"})
	deadline := time.After(2 * time.Second)
	for {
		select {
		case env := <-bus.Events():
			ae, ok := env.(wfcore.AgentEnvelope)
			if !ok {
				continue
			}
			if f, ok := ae.Event.(wfcore.AgentTurnFinished); ok {
				if f.Reason.Kind != wfcore.ExitInterrupted {
					t.Fatalf("reason = %s", f.Reason.Kind)
				}
				return
			}
		case <-deadline:
			t.Fatal("did not see AgentTurnFinished{interrupted}")
		}
	}
}
