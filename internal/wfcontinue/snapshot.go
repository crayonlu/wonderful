package wfcontinue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// RequestSnapshot is an alias kept for the decision API.
type RequestSnapshot = Snapshot

// Snapshot is the last provider request plus its redelivery conditions.
type Snapshot struct {
	Digest            string `json:"digest"`
	Body              []byte `json:"body"`
	Retryable         bool   `json:"retryable"`
	CommittedProgress bool   `json:"committed_progress"`
	RecordedAt        int64  `json:"recorded_at"`
}

// CanonicalBody is the exact request continue records. It mirrors wfcore.Request
// so a redelivery sends the same canonical body; goai serializes it.
type CanonicalBody struct {
	Model           string          `json:"model"`
	System          []byte          `json:"system,omitempty"`
	Messages        json.RawMessage `json:"messages"`
	Effort          string          `json:"effort,omitempty"`
	MaxOutputTokens int             `json:"max_output_tokens,omitempty"`
	Retries         int             `json:"retries,omitempty"`
}

// SnapshotOf builds the canonical snapshot for one request.
func SnapshotOf(req *wfcore.Request) (Snapshot, error) {
	msgs, err := wfdurable.MarshalItems(req.Messages)
	if err != nil {
		return Snapshot{}, err
	}
	body, err := json.Marshal(CanonicalBody{
		Model: req.Model, System: req.System, Messages: msgs,
		Effort: req.ReasoningEffort, MaxOutputTokens: req.MaxOutputTokens, Retries: req.MaxRetries,
	})
	if err != nil {
		return Snapshot{}, err
	}
	sum := sha256.Sum256(body)
	return Snapshot{
		Digest: hex.EncodeToString(sum[:]), Body: body,
		Retryable: true, RecordedAt: time.Now().Unix(),
	}, nil
}

// RequestOf decodes a snapshot body back into a request.
func RequestOf(snap Snapshot) (*wfcore.Request, error) {
	var body CanonicalBody
	if err := json.Unmarshal(snap.Body, &body); err != nil {
		return nil, err
	}
	msgs, err := wfdurable.UnmarshalItems(body.Messages)
	if err != nil {
		return nil, err
	}
	return &wfcore.Request{
		Model: body.Model, System: body.System, Messages: msgs,
		ReasoningEffort: body.Effort, MaxOutputTokens: body.MaxOutputTokens, MaxRetries: body.Retries,
	}, nil
}

// SaveSnapshot stores the snapshot in the session's wf.continue document.
func SaveSnapshot(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID, snap Snapshot) error {
	_, err := sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocumentRaw(conv, "wf.continue", 1, snap)
	})
	return err
}

// LoadSnapshot reads the last snapshot, if any.
func LoadSnapshot(sess *wfdurable.Session, conv wfdurable.ConversationID) (Snapshot, bool, error) {
	d, ok := sess.Document(conv, "wf.continue")
	if !ok {
		return Snapshot{}, false, nil
	}
	var snap Snapshot
	if err := json.Unmarshal(d.Value, &snap); err != nil {
		return Snapshot{}, false, &wfcore.WFError{Code: wfcore.WF5405, Op: "state_corrupt",
			Msg: "wf.continue is unreadable"}
	}
	return snap, true, nil
}

// MarkCommitted records that the turn made durable progress, so the snapshot
// can no longer be resent.
func MarkCommitted(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID) error {
	snap, ok, err := LoadSnapshot(sess, conv)
	if err != nil || !ok {
		return err
	}
	snap.CommittedProgress = true
	return SaveSnapshot(ctx, sess, conv, snap)
}
