package wfask

import (
	"context"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// AskRecord is the durable transcript entry for one ask: questions and outcome.
type AskRecord struct {
	Kind      string         `json:"kind"`
	Questions []Question     `json:"questions,omitempty"`
	Answers   []AnswerItem   `json:"answers,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	Policy    HeadlessPolicy `json:"policy,omitempty"`
	TimeoutMs uint64         `json:"timeout_ms,omitempty"`
	At        int64          `json:"at"`
}

// NewAskRecord encodes an outcome for storage.
func NewAskRecord(qs []Question, out AskOutcome) AskRecord {
	rec := AskRecord{Questions: qs, At: time.Now().UnixNano()}
	switch v := out.(type) {
	case Answered:
		rec.Kind = "answered"
		rec.Answers = v.Answers
	case Cancelled:
		rec.Kind = "cancelled"
		rec.Reason = v.Reason
	case NoResponse:
		rec.Kind = "no_response"
		rec.Policy = v.Policy
	case TimedOut:
		rec.Kind = "timed_out"
		rec.TimeoutMs = v.TimeoutMs
	default:
		rec.Kind = "no_response"
	}
	return rec
}

// Outcome decodes the record back into an AskOutcome.
func (r AskRecord) Outcome() AskOutcome {
	switch r.Kind {
	case "answered":
		return Answered{Answers: r.Answers}
	case "cancelled":
		return Cancelled{Reason: r.Reason}
	case "timed_out":
		return TimedOut{TimeoutMs: r.TimeoutMs}
	default:
		return NoResponse{Policy: r.Policy}
	}
}

// SaveAsk writes the current ask transcript to wf.ask.
func SaveAsk(ctx context.Context, s *wfdurable.Session, conv wfdurable.ConversationID, rec AskRecord) error {
	_, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.ask", 1, rec)
	})
	return err
}

// LoadAsk reads wf.ask.
func LoadAsk(s *wfdurable.Session, conv wfdurable.ConversationID) (AskRecord, bool) {
	d, ok := s.Document(conv, "wf.ask")
	if !ok {
		return AskRecord{}, false
	}
	var rec AskRecord
	if err := json.Unmarshal(d.Value, &rec); err != nil {
		return AskRecord{}, false
	}
	return rec, true
}

// Durable wraps a Service and records every ask outcome in wf.ask.
type Durable struct {
	Svc  *Service
	S    *wfdurable.Session
	Conv wfdurable.ConversationID
}

// Ask runs the ask and persists the outcome.
func (d *Durable) Ask(ctx context.Context, qs []Question, intent string) (AskOutcome, error) {
	out, err := d.Svc.Ask(ctx, qs, intent)
	if err != nil {
		return nil, err
	}
	if err := SaveAsk(ctx, d.S, d.Conv, NewAskRecord(qs, out)); err != nil {
		return nil, err
	}
	return out, nil
}
