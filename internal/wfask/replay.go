package wfask

import (
	"context"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// RecordedAsk is one transcript entry: the questions asked, the outcome the
// interactive answerer returned (nil for a headless no-response), and the
// intended headless outcome to reproduce when replayed without a handler.
type RecordedAsk struct {
	Questions       []Question `json:"questions"`
	Outcome         AskOutcome `json:"outcome,omitempty"`          // scripted handler result
	HeadlessOutcome AskOutcome `json:"headless_outcome,omitempty"` // reproduced when handler is nil
	Intent          string     `json:"intent,omitempty"`
}

// scriptedHandler answers every ask with the recorded outcome.
type scriptedHandler struct{ out AskOutcome }

func (h scriptedHandler) Ask(context.Context, []Question) (AskOutcome, error) {
	if h.out == nil {
		return nil, nil // headless no-response path
	}
	return h.out, nil
}

// RecordSink captures the emitted agent events as an ordered event sequence.
type RecordSink struct {
	events []string
	asked  int
}

func (s *RecordSink) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	switch ev.(type) {
	case wfcore.QuestionAsked:
		s.asked++
		s.events = append(s.events, "asked")
	case wfcore.QuestionAnswered:
		s.events = append(s.events, "answered")
	}
	return nil
}

// ReplayAsk re-runs one recorded ask against a fresh service and returns the
// reproduced outcome and event sequence. When rec.HeadlessOutcome is set the
// service runs headless (nil handler); otherwise a scripted handler returns
// rec.Outcome. In both cases the QuestionAsked/QuestionAnswered pair is
// re-emitted and must be reproduced in order.
func (s *Service) ReplayAsk(ctx context.Context, rec RecordedAsk) (AskOutcome, []string, error) {
	sink := &RecordSink{}
	var handler Handler
	cfg := s.cfg.withDefaults()
	cfg.Sink = sink
	if rec.HeadlessOutcome == nil {
		handler = scriptedHandler{out: rec.Outcome}
	}
	svc := New(cfg, handler)
	out, err := svc.Ask(ctx, rec.Questions, rec.Intent)
	return out, sink.events, err
}
