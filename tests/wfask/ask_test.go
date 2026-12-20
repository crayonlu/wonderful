package wfask_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfask"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

func qs() []wfask.Question {
	return []wfask.Question{{ID: "q1", Question: "pick", Options: []wfask.Option{{Label: "a"}, {Label: "b"}}}}
}

func TestHeadlessDefaultNoResponseDoesNotBlock(t *testing.T) {
	s := wfask.New(wfask.Config{}, nil)
	start := time.Now()
	out, err := s.Ask(context.Background(), qs(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(wfask.NoResponse); !ok {
		t.Fatalf("outcome = %T", out)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("headless ask blocked")
	}
}

func TestHeadlessPolicies(t *testing.T) {
	def := "a"
	q := []wfask.Question{{ID: "q1", Question: "pick", DefaultLabel: &def, Options: []wfask.Option{{Label: "a"}, {Label: "b"}}}}
	s := wfask.New(wfask.Config{HeadlessPolicy: wfask.HeadlessDeny}, nil)
	if _, err := s.Ask(context.Background(), q, ""); wfcore.CodeOf(err) != wfcore.WF3702 {
		t.Fatalf("deny = %v", err)
	}
	s = wfask.New(wfask.Config{HeadlessPolicy: wfask.HeadlessDefaultAnswer}, nil)
	out, err := s.Ask(context.Background(), q, "")
	if err != nil {
		t.Fatal(err)
	}
	ans, ok := out.(wfask.Answered)
	if !ok || len(ans.Answers) != 1 || ans.Answers[0].Selected[0] != "a" {
		t.Fatalf("default_answer = %#v", out)
	}
	s = wfask.New(wfask.Config{HeadlessPolicy: wfask.HeadlessTimeout, HeadlessTimeout: 20 * time.Millisecond}, nil)
	out, err = s.Ask(context.Background(), q, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(wfask.TimedOut); !ok {
		t.Fatalf("timeout outcome = %T", out)
	}
}

func TestValidation(t *testing.T) {
	s := wfask.New(wfask.Config{}, nil)
	dup := []wfask.Question{{ID: "q", Question: "a"}, {ID: "q", Question: "b"}}
	if _, err := s.Ask(context.Background(), dup, ""); wfcore.CodeOf(err) != wfcore.WF3701 {
		t.Fatalf("duplicate = %v", err)
	}
	bad := []wfask.Question{{ID: "q", Question: "a", Options: []wfask.Option{{Label: "only"}}}}
	if _, err := s.Ask(context.Background(), bad, ""); wfcore.CodeOf(err) != wfcore.WF3703 {
		t.Fatalf("options = %v", err)
	}
}

type blockHandler struct{}

func (blockHandler) Ask(ctx context.Context, _ []wfask.Question) (wfask.AskOutcome, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestInteractiveTimeoutAndCancel(t *testing.T) {
	s := wfask.New(wfask.Config{InteractiveTimeout: 20 * time.Millisecond}, blockHandler{})
	out, err := s.Ask(context.Background(), qs(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(wfask.TimedOut); !ok {
		t.Fatalf("timeout = %T", out)
	}
	s = wfask.New(wfask.Config{InteractiveTimeout: time.Second}, blockHandler{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = s.Ask(ctx, qs(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(wfask.Cancelled); !ok {
		t.Fatalf("cancel = %T", out)
	}
}

type answerHandler struct{}

func (answerHandler) Ask(context.Context, []wfask.Question) (wfask.AskOutcome, error) {
	custom := "typed"
	return wfask.Answered{Answers: []wfask.AnswerItem{{ID: "q1", Custom: &custom}}}, nil
}

type sink struct{ asked, answered int }

func (s *sink) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	switch ev.(type) {
	case wfcore.QuestionAsked:
		s.asked++
	case wfcore.QuestionAnswered:
		s.answered++
	}
	return nil
}

func TestStructuredAnswerAndEvents(t *testing.T) {
	s := &sink{}
	svc := wfask.New(wfask.Config{Sink: s}, answerHandler{})
	out, err := svc.Ask(context.Background(), qs(), "")
	if err != nil {
		t.Fatal(err)
	}
	b := string(wfask.Marshal(out))
	if !strings.Contains(b, `"outcome":"answered"`) || !strings.Contains(b, `"custom":"typed"`) {
		t.Fatalf("json = %s", b)
	}
	if s.asked != 1 || s.answered != 1 {
		t.Fatalf("events asked=%d answered=%d", s.asked, s.answered)
	}
}
