// Package wfask implements the ask_user interaction primitive (issue 0306).
package wfask

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// HeadlessPolicy decides what happens without a human.
type HeadlessPolicy string

const (
	HeadlessNoResponse    HeadlessPolicy = "no_response"
	HeadlessDeny          HeadlessPolicy = "deny"
	HeadlessDefaultAnswer HeadlessPolicy = "default_answer"
	HeadlessTimeout       HeadlessPolicy = "timeout"
)

// Option is one selectable answer.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Question is one prompt.
type Question struct {
	ID           string   `json:"id"`
	Header       string   `json:"header,omitempty"`
	Question     string   `json:"question"`
	Options      []Option `json:"options,omitempty"`
	MultiSelect  bool     `json:"multi_select,omitempty"`
	AllowCustom  bool     `json:"allow_custom,omitempty"`
	DefaultLabel *string  `json:"default_label,omitempty"`
}

// AnswerItem is one structured answer.
type AnswerItem struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected,omitempty"`
	Custom   *string  `json:"custom,omitempty"`
}

// AskOutcome is sealed.
type AskOutcome interface{ isAskOutcome() }

type Answered struct{ Answers []AnswerItem }
type Cancelled struct{ Reason string }
type NoResponse struct{ Policy HeadlessPolicy }
type TimedOut struct{ TimeoutMs uint64 }

func (Answered) isAskOutcome()   {}
func (Cancelled) isAskOutcome()  {}
func (NoResponse) isAskOutcome() {}
func (TimedOut) isAskOutcome()   {}

// Handler is an interactive answerer. nil means headless.
type Handler interface {
	Ask(ctx context.Context, questions []Question) (AskOutcome, error)
}

// Config controls the ask service.
type Config struct {
	HeadlessPolicy                HeadlessPolicy
	InteractiveTimeout            time.Duration
	HeadlessTimeout               time.Duration
	RequireInteractiveForApproval bool
	MaxQuestions                  int
	MaxOptions                    int
	Sink                          wfcore.EventSink
}

func (c Config) withDefaults() Config {
	if c.HeadlessPolicy == "" {
		c.HeadlessPolicy = HeadlessNoResponse
	}
	if c.InteractiveTimeout <= 0 {
		c.InteractiveTimeout = 30 * time.Minute
	}
	if c.MaxQuestions <= 0 {
		c.MaxQuestions = 4
	}
	if c.MaxOptions <= 0 {
		c.MaxOptions = 16
	}
	return c
}

// ScopeAskHandler is the Scope key under which a server injects a wfask.Handler
// for remote ask_user questions (issue 0808).
const ScopeAskHandler wfcore.ScopeKey = "ask_handler"

// Service asks questions with a deterministic headless policy.
type Service struct {
	cfg     Config
	mu      sync.RWMutex
	handler Handler
	seq     atomic.Uint64
	notify  func(kind, message string)
}

// SetHandler installs the remote interactive Handler explicitly (issue 0808).
// Call it before the first Ask; passing nil restores headless behaviour.
func (s *Service) SetHandler(h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handler = h
}

// SetAgentSink attaches the event sink. Call it before the first Ask.
func (s *Service) SetAgentSink(sink wfcore.EventSink) { s.cfg.Sink = sink }

// SetNotifier installs the notification callback fired when a question needs
// a human answer (the Notification hook producer, BF-0601-EVENTS). Call it
// before the first Ask.
func (s *Service) SetNotifier(fn func(kind, message string)) { s.notify = fn }

func New(cfg Config, handler Handler) *Service {
	return &Service{cfg: cfg.withDefaults(), handler: handler}
}

func (s *Service) validate(qs []Question) error {
	if len(qs) < 1 || len(qs) > s.cfg.MaxQuestions {
		return &wfcore.WFError{Code: wfcore.WF3703, Op: "invalid_questions", Msg: fmt.Sprintf("questions must be 1..%d", s.cfg.MaxQuestions)}
	}
	seen := map[string]bool{}
	for _, q := range qs {
		if q.ID == "" || seen[q.ID] {
			return &wfcore.WFError{Code: wfcore.WF3701, Op: "duplicate_question_id", Msg: "duplicate/empty question id " + q.ID}
		}
		seen[q.ID] = true
		if len(q.Options) > 0 && (len(q.Options) < 2 || len(q.Options) > s.cfg.MaxOptions) {
			return &wfcore.WFError{Code: wfcore.WF3703, Op: "invalid_options", Msg: fmt.Sprintf("question %s needs 2..%d options", q.ID, s.cfg.MaxOptions)}
		}
	}
	return nil
}

// Ask resolves a question set. It never blocks in headless mode.
func (s *Service) Ask(ctx context.Context, qs []Question, intent string) (AskOutcome, error) {
	if err := s.validate(qs); err != nil {
		return nil, err
	}
	callID := fmt.Sprintf("ask-%d", s.seq.Add(1))
	s.emit(wfcore.QuestionAsked{CallID: callID, Count: len(qs)})
	if s.notify != nil {
		msg := qs[0].Question
		if msg == "" {
			msg = qs[0].Header
		}
		s.notify("question", msg)
	}
	out, err := s.resolve(ctx, qs, intent)
	if err == nil {
		s.emit(wfcore.QuestionAnswered{CallID: callID, Outcome: outcomeName(out)})
	}
	return out, err
}

func (s *Service) resolve(ctx context.Context, qs []Question, intent string) (AskOutcome, error) {
	s.mu.RLock()
	h := s.handler
	s.mu.RUnlock()
	if h != nil {
		ch := make(chan struct {
			out AskOutcome
			err error
		}, 1)
		go func() {
			o, e := h.Ask(ctx, qs)
			ch <- struct {
				out AskOutcome
				err error
			}{o, e}
		}()
		timer := time.NewTimer(s.cfg.InteractiveTimeout)
		defer timer.Stop()
		select {
		case r := <-ch:
			if r.err != nil {
				// A handler that aborts because the caller's context ended is
				// a Cancelled outcome, not an error. The ctx.Done() branch and
				// this branch race when the context is already cancelled.
				if ctx.Err() != nil {
					return Cancelled{Reason: ctx.Err().Error()}, nil
				}
				return nil, r.err
			}
			if r.out == nil {
				return NoResponse{Policy: s.cfg.HeadlessPolicy}, nil
			}
			if ans, ok := r.out.(Answered); ok {
				if err := validateAnswerIDs(qs, ans.Answers); err != nil {
					return nil, err
				}
			}
			return r.out, nil
		case <-timer.C:
			return TimedOut{TimeoutMs: uint64(s.cfg.InteractiveTimeout.Milliseconds())}, nil
		case <-ctx.Done():
			return Cancelled{Reason: ctx.Err().Error()}, nil
		}
	}
	return s.headless(ctx, qs, intent)
}

func (s *Service) headless(ctx context.Context, qs []Question, intent string) (AskOutcome, error) {
	policy := s.cfg.HeadlessPolicy
	if intent == "approval" && s.cfg.RequireInteractiveForApproval && policy == HeadlessDefaultAnswer {
		return nil, &wfcore.WFError{Code: wfcore.WF3702, Op: "interaction_unavailable",
			Msg: "approval intent cannot use default_answer headless policy"}
	}
	switch policy {
	case HeadlessDeny:
		return nil, &wfcore.WFError{Code: wfcore.WF3702, Op: "interaction_unavailable", Msg: "no interactive answerer"}
	case HeadlessDefaultAnswer:
		answers := make([]AnswerItem, 0)
		for _, q := range qs {
			if q.DefaultLabel != nil && *q.DefaultLabel != "" {
				answers = append(answers, AnswerItem{ID: q.ID, Selected: []string{*q.DefaultLabel}})
			}
		}
		if len(answers) == 0 {
			return NoResponse{Policy: policy}, nil
		}
		return Answered{Answers: answers}, nil
	case HeadlessTimeout:
		if s.cfg.HeadlessTimeout <= 0 {
			return TimedOut{TimeoutMs: 0}, nil
		}
		t := time.NewTimer(s.cfg.HeadlessTimeout)
		defer t.Stop()
		select {
		case <-t.C:
			return TimedOut{TimeoutMs: uint64(s.cfg.HeadlessTimeout.Milliseconds())}, nil
		case <-ctx.Done():
			return Cancelled{Reason: ctx.Err().Error()}, nil
		}
	default:
		return NoResponse{Policy: HeadlessNoResponse}, nil
	}
}

func (s *Service) emit(ev wfcore.AgentEvent) {
	if s.cfg.Sink != nil {
		_ = s.cfg.Sink.OnAgent(context.Background(), ev)
	}
}

func outcomeName(o AskOutcome) string {
	switch o.(type) {
	case Answered:
		return "answered"
	case Cancelled:
		return "cancelled"
	case NoResponse:
		return "no_response"
	case TimedOut:
		return "timed_out"
	default:
		return "unknown"
	}
}

// Marshal encodes an outcome to the structured tool JSON.
func Marshal(o AskOutcome) []byte {
	var m map[string]any
	switch v := o.(type) {
	case Answered:
		m = map[string]any{"outcome": "answered", "answers": v.Answers}
	case Cancelled:
		m = map[string]any{"outcome": "cancelled", "reason": v.Reason}
	case NoResponse:
		m = map[string]any{"outcome": "no_response", "policy": v.Policy}
	case TimedOut:
		m = map[string]any{"outcome": "timed_out", "timeout_ms": v.TimeoutMs}
	default:
		m = map[string]any{"outcome": "unknown"}
	}
	b, _ := json.Marshal(m)
	return b
}

// validateAnswerIDs rejects handler answers referencing unknown question ids
// so a malformed remote payload never reaches the model as an answer (0808).
func validateAnswerIDs(qs []Question, items []AnswerItem) error {
	known := map[string]bool{}
	for _, q := range qs {
		known[q.ID] = true
	}
	for _, it := range items {
		if !known[it.ID] {
			return &wfcore.WFError{Code: wfcore.WF3703, Op: "invalid_answer",
				Msg: "answer references unknown question id " + it.ID}
		}
	}
	return nil
}
