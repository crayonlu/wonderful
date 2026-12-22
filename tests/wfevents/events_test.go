package wfevents_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

func TestAllThreeDomainsAreEnums(t *testing.T) {
	var _ wfcore.SessionEvent = wfcore.UserTurnAdded{}
	var _ wfcore.SessionEvent = wfcore.ToolCallRecorded{}
	var _ wfcore.SessionEvent = wfcore.ToolResultRecorded{}
	var _ wfcore.SessionEvent = wfcore.CompactionApplied{}
	var _ wfcore.SessionEvent = wfcore.Rewind{}
	var _ wfcore.SessionEvent = wfcore.SessionTurnFinished{}

	var _ wfcore.AgentEvent = wfcore.StepStarted{}
	var _ wfcore.AgentEvent = wfcore.AgentTurnStarted{}
	var _ wfcore.AgentEvent = wfcore.TextDelta{}
	var _ wfcore.AgentEvent = wfcore.ToolStarted{}
	var _ wfcore.AgentEvent = wfcore.ToolFinished{}
	var _ wfcore.AgentEvent = wfcore.AgentTurnFinished{}
	var _ wfcore.AgentEvent = wfcore.ErrorEvent{}

	var _ wfcore.CapabilityEvent = wfcore.FsRead{}
	var _ wfcore.CapabilityEvent = wfcore.ToolsPre{}
	var _ wfcore.CapabilityEvent = wfcore.TelemetrySpan{}
}

func TestSchemaV1ByteStable(t *testing.T) {
	cases := []struct {
		ev   wfcore.AgentEvent
		want string
	}{
		{wfcore.StepStarted{Gen: 2}, `{"schema":"wf.event.v1","type":"step_started","generation":2}`},
		{wfcore.TextDelta{Gen: 3, Text: "hi"}, `{"schema":"wf.event.v1","type":"text_delta","generation":3,"text":"hi"}`},
		{wfcore.ToolFinished{ID: "c1", OK: false}, `{"schema":"wf.event.v1","type":"tool_finished","tool_id":"c1","ok":false}`},
		{wfcore.AgentTurnFinished{Gen: 1, Reason: wfcore.ExitReason{Kind: wfcore.ExitInterrupted}}, `{"schema":"wf.event.v1","type":"turn_finished","generation":1,"reason":"interrupted"}`},
	}
	for _, c := range cases {
		b, err := wfcore.MarshalAgentEvent(c.ev)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != c.want {
			t.Fatalf("got %s want %s", b, c.want)
		}
	}
}

func TestStaleGenerationDeltaDropped(t *testing.T) {
	b := wfcore.NewEventBus(2)
	b.SetGeneration(2)
	if b.PublishAgent(wfcore.TextDelta{Gen: 1, Text: "old"}) {
		t.Fatal("stale delta must be dropped")
	}
	if b.DroppedStale() != 1 {
		t.Fatalf("dropped = %d", b.DroppedStale())
	}
	if !b.PublishAgent(wfcore.TextDelta{Gen: 2, Text: "new"}) {
		t.Fatal("current delta must publish")
	}
}

func TestSlowConsumerYieldsLagNotBlock(t *testing.T) {
	b := wfcore.NewEventBus(1)
	if !b.PublishAgent(wfcore.StepStarted{Gen: 1}) {
		t.Fatal("first publish should fit")
	}
	// no reader: the next two publishes must not block; they increment lag.
	if b.PublishAgent(wfcore.StepStarted{Gen: 1}) {
		t.Fatal("second publish should not fit")
	}
	if b.PublishAgent(wfcore.StepStarted{Gen: 1}) {
		t.Fatal("third publish should not fit")
	}
	if b.Lagged() != 2 {
		t.Fatalf("lagged = %d, want 2", b.Lagged())
	}
	if _, ok := <-b.Events(); !ok {
		t.Fatal("event missing")
	}
}

func TestBusSinkPassive(t *testing.T) {
	b := wfcore.NewEventBus(2)
	sink := wfcore.BusSink{Bus: b}
	if err := sink.OnAgent(context.Background(), wfcore.StepStarted{Gen: 1}); err != nil {
		t.Fatal(err)
	}
	env := <-b.Events()
	ae, ok := env.(wfcore.AgentEnvelope)
	if !ok || ae.Event == nil {
		t.Fatalf("bad envelope: %#v", env)
	}
	if _, err := json.Marshal(ae.Event); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaVersionMismatchIsWF4101(t *testing.T) {
	if wfcore.CodeOf(wfcore.CheckEventSchema("wf.event.v2")) != wfcore.WF4101 {
		t.Fatal("want WF4101 for schema mismatch")
	}
	if err := wfcore.CheckEventSchema(wfcore.EventSchema); err != nil {
		t.Fatal(err)
	}
}

// The durable and capability domains publish through the same bounded bus.
func TestPublishSessionAndCapability(t *testing.T) {
	b := wfcore.NewEventBus(4)
	if !b.PublishSession(wfcore.UserTurnAdded{Gen: 1}) {
		t.Fatal("session publish failed")
	}
	if !b.PublishCapability(wfcore.FsRead{Path: "x"}) {
		t.Fatal("capability publish failed")
	}
	first := <-b.Events()
	if _, ok := first.(wfcore.SessionEnvelope); !ok {
		t.Fatalf("first envelope = %T", first)
	}
	second := <-b.Events()
	if _, ok := second.(wfcore.CapabilityEnvelope); !ok {
		t.Fatalf("second envelope = %T", second)
	}
	b.Close()
	if _, open := <-b.Events(); open {
		t.Fatal("channel still open after Close")
	}
}

func TestIsStaleDelta(t *testing.T) {
	if !wfcore.IsStaleDelta(3, 2) || wfcore.IsStaleDelta(3, 3) || wfcore.IsStaleDelta(3, 4) {
		t.Fatal("generation comparison is wrong")
	}
}
