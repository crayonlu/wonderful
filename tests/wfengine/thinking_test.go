package wfengine_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfengine"
)

func TestEngineEmitsThinkingDeltaBeforeText(t *testing.T) {
	p := &fakeProvider{steps: []step{
		{deltas: []wfcore.Delta{
			{Reasoning: "plan the answer"},
			{Text: "THINK_REPLY"},
			{FinishReason: message.StopEndTurn},
		}},
	}}
	sink := &agentSink{}
	eng := wfengine.New(wfengine.Options{Provider: p, Events: &sink2{}, AgentSink: sink})
	if _, err := eng.RunTurn(context.Background(), &wfcore.TurnCtx{
		Chain: "c1", Model: "m", Messages: []message.Message{user("u1", "hi")},
	}); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	var sawThink, sawText bool
	for _, ev := range sink.evs {
		switch v := ev.(type) {
		case wfcore.ThinkingDelta:
			if v.Text != "plan the answer" {
				t.Fatalf("thinking = %q", v.Text)
			}
			if sawText {
				t.Fatal("thinking_delta arrived after text_delta")
			}
			sawThink = true
		case wfcore.TextDelta:
			if v.Text == "THINK_REPLY" {
				if !sawThink {
					t.Fatal("text_delta arrived before thinking_delta")
				}
				sawText = true
			}
		}
	}
	if !sawThink || !sawText {
		t.Fatalf("events missing think=%v text=%v: %+v", sawThink, sawText, sink.evs)
	}
}
