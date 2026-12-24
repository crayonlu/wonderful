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

// A final answer cut off by the output limit is not a completion.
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
	// The protocol must let scripts tell truncation apart from success.
	if got := wfheadless.StopReasonFromExit(wfcore.ExitTruncated); got != wfheadless.StopReasonTruncated {
		t.Fatalf("stop reason = %q", got)
	}
	if got := wfheadless.ExitCode(wfheadless.StopReasonTruncated); got != 4 {
		t.Fatalf("exit code = %d, want 4", got)
	}
}
