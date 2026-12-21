package wfask_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

type yesHandler struct{}

func (yesHandler) Ask(context.Context, []wfask.Question) (wfask.AskOutcome, error) {
	return wfask.Answered{Answers: []wfask.AnswerItem{{ID: "q1", Selected: []string{"a"}}}}, nil
}

func durableQs() []wfask.Question {
	return []wfask.Question{{ID: "q1", Question: "pick", Options: []wfask.Option{{Label: "a"}, {Label: "b"}}}}
}

func TestDurableAskRecordsOutcome(t *testing.T) {
	s, _ := wfdurable.Open(wfdurable.NewMemory())
	conv := wfdurable.RootConversationID
	svc := wfask.New(wfask.Config{}, yesHandler{})
	d := &wfask.Durable{Svc: svc, S: s, Conv: conv}
	out, err := d.Ask(context.Background(), durableQs(), "pick one")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(wfask.Answered); !ok {
		t.Fatalf("outcome = %T", out)
	}
	rec, ok := wfask.LoadAsk(s, conv)
	if !ok || rec.Kind != "answered" || len(rec.Questions) != 1 || len(rec.Answers) != 1 {
		t.Fatalf("record = %+v ok=%v", rec, ok)
	}
	if _, ok := rec.Outcome().(wfask.Answered); !ok {
		t.Fatalf("decoded outcome = %T", rec.Outcome())
	}
}

func TestDurableAskHeadlessNoResponse(t *testing.T) {
	s, _ := wfdurable.Open(wfdurable.NewMemory())
	conv := wfdurable.RootConversationID
	svc := wfask.New(wfask.Config{HeadlessPolicy: wfask.HeadlessNoResponse}, nil)
	d := &wfask.Durable{Svc: svc, S: s, Conv: conv}
	if _, err := d.Ask(context.Background(), durableQs(), ""); err != nil {
		t.Fatal(err)
	}
	rec, _ := wfask.LoadAsk(s, conv)
	if rec.Kind != "no_response" {
		t.Fatalf("kind = %q", rec.Kind)
	}
}
