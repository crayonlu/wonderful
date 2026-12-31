package wfengine_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
	"github.com/crayonlu/wonderful/internal/wfheadless"
)

// A model that runs out of output budget mid tool-call emits structurally
// incomplete arguments. Executing them would perform a half write, so the batch
// must fail closed with WF3006 and never touch the tool.
func TestTruncatedToolBatchFailsWithoutExecuting(t *testing.T) {
	var invoked atomic.Int32
	dangerous := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		invoked.Add(1)
		return &wfcore.ToolResult{Content: "should not run"}, nil
	}}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c1", Name: "dangerous", Arguments: json.RawMessage(`{"path":"a"`)}},
			{FinishReason: message.StopLength},
		}},
		{deltas: []wfcore.Delta{{Text: "retried smaller"}, {FinishReason: message.StopEndTurn}}},
	}}
	s := &sink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{"dangerous": dangerous}, Events: s})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "write a huge file")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := invoked.Load(); got != 0 {
		t.Fatalf("tool ran %d times on a truncated call, want 0", got)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s, want stop after the retry", out.Reason.Kind)
	}
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	found := false
	for _, it := range reqs[1] {
		tr, ok := it.(message.ItemToolResult)
		if !ok || tr.ID != "c1" {
			continue
		}
		found = true
		if !tr.IsError {
			t.Fatal("truncated call result must be an error")
		}
		if len(tr.Content) == 0 || !strings.Contains(tr.Content[0].Text, "WF3006") {
			t.Fatalf("result should explain WF3006, got %#v", tr.Content)
		}
	}
	if !found {
		t.Fatal("no tool result was sent back for the truncated call")
	}
}

// A final answer cut off by the output limit is continued in-loop. Only after
// the recovery budget is spent is the turn reported as truncated.
func TestTruncatedAnswerExitsTruncated(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "half an ans"}, {FinishReason: message.StopLength}}},
	}}
	s := &sink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Tools: map[string]wfcore.Tool{}, Events: s})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{Chain: "c1", Model: "m",
		Messages: []message.Message{user("u1", "explain everything")}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitTruncated {
		t.Fatalf("reason = %s, want truncated", out.Reason.Kind)
	}
	if s.count(wfengine.EventTurnFinished) != 1 {
		t.Fatalf("TurnFinished = %d, want 1", s.count(wfengine.EventTurnFinished))
	}
	if p.callCount() != 4 {
		t.Fatalf("provider calls = %d, want 4 (initial + 3 recoveries)", p.callCount())
	}
	reqs := p.requests()
	if len(reqs) < 2 {
		t.Fatal("recovery request missing")
	}
	found := false
	for _, it := range reqs[1] {
		u, ok := it.(message.ItemUser)
		if ok && strings.Contains(textOfUser(u), "Output token limit hit") {
			found = true
		}
	}
	if !found {
		t.Fatal("truncated recovery reminder was not sent on the next request")
	}
	// The protocol must let scripts tell truncation apart from success.
	if got := wfheadless.StopReasonFromExit(wfcore.ExitTruncated); got != wfheadless.StopReasonTruncated {
		t.Fatalf("stop reason = %q", got)
	}
	if got := wfheadless.ExitCode(wfheadless.StopReasonTruncated); got != 4 {
		t.Fatalf("exit code = %d, want 4", got)
	}
}

func textOfUser(u message.ItemUser) string {
	var b strings.Builder
	for _, c := range u.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

// A reasoning-only StopLength produced no visible text, so the recovery prompt
// must not tell the model to resume mid-answer, and repeated blank length stops
// must not stack duplicate reminders.
func TestReasoningOnlyStopLengthUsesBlankPromptAndNoDuplicateReminder(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Reasoning: "long chain 1"}, {FinishReason: message.StopLength}}},
		{deltas: []wfcore.Delta{{Reasoning: "long chain 2"}, {FinishReason: message.StopLength}}},
		{deltas: []wfcore.Delta{{Text: "concise answer"}, {FinishReason: message.StopEndTurn}}},
	}}
	log := &fakeLog{msgs: []message.Message{user("u1", "answer concisely")}}
	as := &agentSink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}, AgentSink: as})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s, want stop", out.Reason.Kind)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", p.callCount())
	}
	reqs := p.requests()
	if got := countRecoveryReminders(reqs[1]); got != 1 {
		t.Fatalf("req[1] recovery reminders = %d, want 1", got)
	}
	if got := countRecoveryReminders(reqs[2]); got != 1 {
		t.Fatalf("req[2] recovery reminders = %d, want 1: %#v", got, reqs[2])
	}
	var reminder string
	for _, it := range reqs[1] {
		if u, ok := it.(message.ItemUser); ok && u.ID == "trunc-continue" {
			reminder = textOfUser(u)
		}
	}
	if !strings.Contains(reminder, "before any visible response") {
		t.Fatalf("blank StopLength reminder = %q, want blank-output guidance", reminder)
	}
	if strings.Contains(reminder, "Resume directly") {
		t.Fatalf("blank StopLength reminder should not ask to resume mid-answer: %q", reminder)
	}
	if got := collectTextDeltas(as); got != "concise answer" {
		t.Fatalf("streamed text = %q, want %q", got, "concise answer")
	}
}

// Exhausting blank StopLength retries exits with ExitTruncated and never stacks
// duplicate reminders.
func TestReasoningOnlyStopLengthExitsTruncatedAfterBudget(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Reasoning: "endless thought"}, {FinishReason: message.StopLength}}},
	}}
	s := &sink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: s})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "think")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitTruncated {
		t.Fatalf("reason = %s, want truncated", out.Reason.Kind)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3 (initial + 2 blank recoveries)", p.callCount())
	}
	if s.count(wfengine.EventTurnFinished) != 1 {
		t.Fatalf("TurnFinished = %d, want 1", s.count(wfengine.EventTurnFinished))
	}
	if got := countRecoveryReminders(p.requests()[2]); got != 1 {
		t.Fatalf("req[2] recovery reminders = %d, want 1", got)
	}
}

// Partial text followed by a reasoning-only retry must keep the original
// truncation continuation prompt without stacking an empty-continue reminder.
func TestTruncatedTextFollowedByReasoningOnlyDoesNotStackReminders(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{{Text: "Part 1"}, {FinishReason: message.StopLength}}},
		{deltas: []wfcore.Delta{{Reasoning: "planning continuation"}, {FinishReason: message.StopEndTurn}}},
		{deltas: []wfcore.Delta{{Text: " Part 2"}, {FinishReason: message.StopEndTurn}}},
	}}
	log := &fakeLog{msgs: []message.Message{user("u1", "write two parts")}}
	as := &agentSink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}, AgentSink: as})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason.Kind != wfcore.ExitStop {
		t.Fatalf("reason = %s, want stop", out.Reason.Kind)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", p.callCount())
	}
	req2 := p.requests()[2]
	if got := countRecoveryReminders(req2); got != 1 {
		t.Fatalf("req[2] recovery reminders = %d, want 1: %#v", got, req2)
	}
	if len(req2) != 3 {
		t.Fatalf("req[2] len = %d, want 3 ([user, part1, trunc-continue]): %#v", len(req2), req2)
	}
	if u, ok := req2[2].(message.ItemUser); !ok || u.ID != "trunc-continue" {
		t.Fatalf("req[2][2] = %#v, want trunc-continue", req2[2])
	}
	if got := collectTextDeltas(as); got != "Part 1 Part 2" {
		t.Fatalf("streamed text = %q, want %q", got, "Part 1 Part 2")
	}
	if got := countRecoveryReminders(log.msgs); got != 1 {
		t.Fatalf("log recovery reminders = %d, want 1: %#v", got, log.msgs)
	}
}

// Repeated truncated tool batches must fail closed with WF3006 without running
// the tool, bound retries to the truncation budget, exit ExitTruncated, leave
// every tool call paired, and never stack a duplicate WF9001 guard warning.
func TestRepeatedTruncatedToolBatchExitsTruncatedWithoutGuardDuplicate(t *testing.T) {
	var invoked atomic.Int32
	dangerous := fakeTool{fn: func(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
		invoked.Add(1)
		return &wfcore.ToolResult{Content: "should not run"}, nil
	}}
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c1", Name: "dangerous", Arguments: json.RawMessage(`{"path":"a"`)}},
			{FinishReason: message.StopLength},
		}},
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c2", Name: "dangerous", Arguments: json.RawMessage(`{"path":"a"`)}},
			{FinishReason: message.StopLength},
		}},
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c3", Name: "dangerous", Arguments: json.RawMessage(`{"path":"a"`)}},
			{FinishReason: message.StopLength},
		}},
		{deltas: []wfcore.Delta{
			{ToolCall: &message.ItemToolCall{ID: "c4", Name: "dangerous", Arguments: json.RawMessage(`{"path":"a"`)}},
			{FinishReason: message.StopLength},
		}},
	}}
	s := &sink{}
	eng := wfengine.New(wfengine.Options{
		Provider: p, Tools: map[string]wfcore.Tool{"dangerous": dangerous}, Events: s,
		Config: wfengine.Config{LoopGuardThreshold: 3, LoopGuardWindow: 8},
	})
	out, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "write huge file")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if invoked.Load() != 0 {
		t.Fatalf("tool ran %d times on truncated batches, want 0", invoked.Load())
	}
	if out.Reason.Kind != wfcore.ExitTruncated {
		t.Fatalf("reason = %s, want truncated", out.Reason.Kind)
	}
	if p.callCount() != 4 {
		t.Fatalf("provider calls = %d, want 4 (initial + 3 recoveries)", p.callCount())
	}
	if s.count(wfengine.EventGuardWarning) != 0 {
		t.Fatalf("guard warnings = %d, want 0 (WF3006 already handles truncated tool calls)", s.count(wfengine.EventGuardWarning))
	}
	if s.count(wfengine.EventTurnFinished) != 1 {
		t.Fatalf("TurnFinished = %d, want 1", s.count(wfengine.EventTurnFinished))
	}
	ev, ok := s.lastFinished()
	if !ok {
		t.Fatal("missing TurnFinished event")
	}
	if err := message.ValidateTurn(&message.Turn{Gen: 1, Items: ev.Messages}); err != nil {
		t.Fatalf("final turn messages invalid (orphan tool call): %v", err)
	}
	for _, it := range ev.Messages {
		if u, ok := it.(message.ItemUser); ok && u.ID == "guard" {
			t.Fatalf("unexpected guard reminder alongside WF3006: %#v", u)
		}
	}
}
