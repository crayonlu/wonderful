package wfengine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

// An empty assistant message used to end the turn as success. The loop now
// nudges the model and continues so a stalled generation can recover.
func TestEmptyAssistantTurnRecoversThenStops(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{FinishReason: message.StopEndTurn}}},
		{deltas: []wfcore.Delta{{Text: "done"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "hi")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s, want stop", out.Reason.Kind)
	}
	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}
	found := false
	for _, it := range p.requests()[1] {
		u, ok := it.(message.ItemUser)
		if ok && strings.Contains(textOfUser(u), "last response was empty") {
			found = true
		}
	}
	if !found {
		t.Fatal("empty-turn recovery reminder missing from the next request")
	}
}

// Reasoning-only output is still an empty user-facing answer.
func TestReasoningOnlyTurnRecovers(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Reasoning: "thinking"}, {FinishReason: message.StopEndTurn}}},
		{deltas: []wfcore.Delta{{Text: "answer"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "hi")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop || p.callCount() != 2 {
		t.Fatalf("out=%+v calls=%d", out, p.callCount())
	}
}

// After the empty-recovery budget the turn errors instead of reporting stop.
func TestEmptyAssistantTurnErrorsAfterBudget(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "hi")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitError {
		t.Fatalf("reason = %s, want error", out.Reason.Kind)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3 (initial + 2 recoveries)", p.callCount())
	}
}

// A length-stopped text answer continues, then a completed follow-up stops.
func TestTruncatedAnswerContinuesThenStops(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "half"}, {FinishReason: message.StopLength}}},
		{deltas: []wfcore.Delta{{Text: " finished"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "write a lot")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s, want stop after recovery", out.Reason.Kind)
	}
	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}
}

// Silent-success tools must not send an empty tool_result: some models stall.
func TestEmptyToolResultGetsMarker(t *testing.T) {
	silent := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return &wfcore.ToolResult{Content: ""}, nil
	}}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{call("c1", "mkdir"), {FinishReason: message.StopToolUse}}},
		{deltas: []wfcore.Delta{{Text: "created"}, {FinishReason: message.StopEndTurn}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{"mkdir": silent}, Events: &sink2{}})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "make dir")},
	}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range p.requests()[1] {
		tr, ok := it.(message.ItemToolResult)
		if !ok || tr.ID != "c1" {
			continue
		}
		found = true
		if len(tr.Content) == 0 || !strings.Contains(tr.Content[0].Text, "mkdir completed with no output") {
			t.Fatalf("empty result not marked: %#v", tr.Content)
		}
	}
	if !found {
		t.Fatal("tool result missing from next request")
	}
}

// The loop-guard reminder names the tool and the repeated error so the model
// can change approach instead of retrying blindly.
func TestGuardReminderIncludesToolAndError(t *testing.T) {
	p := &fakeProvider{steps: []step{{
		deltas: []wfcore.Delta{call("c1", "fail"), {FinishReason: message.StopToolUse}},
	}}}
	fail := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		return nil, errors.New("boom")
	}}
	eng := wfengine.New(wfengine.Options{
		Provider: p, Tools: map[string]wfcore.Tool{"fail": fail}, Events: &sink2{},
		Config: wfengine.Config{LoopGuardThreshold: 3, LoopGuardWindow: 8},
	})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u", "start")},
	}); err != nil {
		t.Fatal(err)
	}
	reqs := p.requests()
	if len(reqs) < 4 {
		t.Fatalf("requests = %d, want at least 4", len(reqs))
	}
	found := false
	for _, it := range reqs[3] {
		u, ok := it.(message.ItemUser)
		if !ok {
			continue
		}
		text := textOfUser(u)
		if strings.Contains(text, `tool "fail"`) && strings.Contains(text, "boom") {
			found = true
		}
	}
	if !found {
		t.Fatalf("guard reminder missing tool/error: %#v", reqs[3])
	}
}

// A provider error stop is not reported as a successful answer.
func TestStopErrorExitsError(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "nope"}, {FinishReason: message.StopError}}},
	}}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "hi")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitError {
		t.Fatalf("reason = %s, want error", out.Reason.Kind)
	}
}
