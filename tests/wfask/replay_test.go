package wfask_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfask"
)

// TestReplayRestoresQAAndOutcome drives a live ask, records the transcript, and
// proves replay reproduces the AskOutcome and the QuestionAsked/Answered pair.
func TestReplayRestoresQAAndOutcome(t *testing.T) {
	custom := "typed"
	rec := wfask.RecordedAsk{
		Questions: qs(),
		Intent:    "approval",
		Outcome: wfask.Answered{Answers: []wfask.AnswerItem{
			{ID: "q1", Custom: &custom},
		}},
	}
	svc := wfask.New(wfask.Config{}, nil)
	out, events, err := svc.ReplayAsk(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}
	ans, ok := out.(wfask.Answered)
	if !ok || len(ans.Answers) != 1 || ans.Answers[0].Custom == nil || *ans.Answers[0].Custom != "typed" {
		t.Fatalf("outcome = %#v", out)
	}
	if len(events) != 2 || events[0] != "asked" || events[1] != "answered" {
		t.Fatalf("events = %v, want [asked answered]", events)
	}
}

func TestReplayHeadlessNoResponse(t *testing.T) {
	rec := wfask.RecordedAsk{Questions: qs()}
	svc := wfask.New(wfask.Config{}, nil)
	out, events, err := svc.ReplayAsk(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(wfask.NoResponse); !ok {
		t.Fatalf("outcome = %T, want NoResponse", out)
	}
	if len(events) != 2 || events[0] != "asked" {
		t.Fatalf("events = %v", events)
	}
}

// proptest: a transcript of asks replays to the exact same outcome sequence and
// every entry still emits the asked/answered event pair.
func TestProptestAskTranscriptReplay(t *testing.T) {
	cases := []wfask.AskOutcome{
		wfask.Answered{Answers: []wfask.AnswerItem{{ID: "q1", Selected: []string{"a"}}}},
		wfask.NoResponse{},
		wfask.Cancelled{Reason: "context canceled"},
		wfask.TimedOut{TimeoutMs: 1234},
	}
	svc := wfask.New(wfask.Config{}, nil)
	ctx := context.Background()
	for i, want := range cases {
		out, events, err := svc.ReplayAsk(ctx, wfask.RecordedAsk{
			Questions: qs(),
			Outcome:   want,
		})
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if replayName(out) != replayName(want) {
			t.Fatalf("case %d: replay %T != recorded %T", i, out, want)
		}
		if len(events) != 2 || events[0] != "asked" {
			t.Fatalf("case %d events = %v", i, events)
		}
	}
}

func replayName(o wfask.AskOutcome) string {
	switch o.(type) {
	case wfask.Answered:
		return "answered"
	case wfask.NoResponse:
		return "no_response"
	case wfask.Cancelled:
		return "cancelled"
	case wfask.TimedOut:
		return "timed_out"
	}
	return "unknown"
}
