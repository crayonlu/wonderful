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
// Body exists for in-memory callers only: it is NOT persisted (see snapshotDoc),
// so a session database never holds an unredacted copy of the request. Resend
// rebuilds messages from the durable conversation instead.
type Snapshot struct {
	Digest            string `json:"digest"`
	Body              []byte `json:"body"`
	Retryable         bool   `json:"retryable"`
	CommittedProgress bool   `json:"committed_progress"`
	RecordedAt        int64  `json:"recorded_at"`
}

// snapshotDoc is the persisted form: parameters only. Messages are rebuilt from
// committed entries at load time, and System is kept (redacted by PutDocument)
// so the rebuilt request reproduces the original digest.
type snapshotDoc struct {
	Digest            string `json:"digest"`
	Model             string `json:"model"`
	System            string `json:"system,omitempty"`
	Effort            string `json:"effort,omitempty"`
	MaxOutputTokens   int    `json:"max_output_tokens,omitempty"`
	Retries           int    `json:"retries,omitempty"`
	Retryable         bool   `json:"retryable"`
	CommittedProgress bool   `json:"committed_progress"`
	RecordedAt        int64  `json:"recorded_at"`
}

func toDoc(snap Snapshot) (snapshotDoc, error) {
	req, err := RequestOf(snap)
	if err != nil {
		return snapshotDoc{}, err
	}
	return snapshotDoc{
		Digest: snap.Digest, Model: req.Model, System: string(req.System), Effort: req.ReasoningEffort,
		MaxOutputTokens: req.MaxOutputTokens, Retries: req.MaxRetries,
		Retryable: snap.Retryable, CommittedProgress: snap.CommittedProgress, RecordedAt: snap.RecordedAt,
	}, nil
}

// rebuild reconstructs the request body from the session's committed context.
func (d snapshotDoc) rebuild(sess *wfdurable.Session, conv wfdurable.ConversationID) (Snapshot, error) {
	msgs, err := sess.Context(conv)
	if err != nil {
		return Snapshot{}, err
	}
	enc, err := wfdurable.MarshalItems(msgs)
	if err != nil {
		return Snapshot{}, err
	}
	body, err := json.Marshal(CanonicalBody{
		Model: d.Model, System: []byte(d.System), Messages: enc,
		Effort: d.Effort, MaxOutputTokens: d.MaxOutputTokens, Retries: d.Retries,
	})
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		Digest: d.Digest, Body: body, Retryable: d.Retryable,
		CommittedProgress: d.CommittedProgress, RecordedAt: d.RecordedAt,
	}, nil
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

// SaveSnapshot stores request parameters in wf.continue through the normal
// redacting document path. The request bytes themselves are rebuilt from the
// durable conversation on load, so nothing bypasses redaction (BF-0404-SNAPSHOT).
func SaveSnapshot(ctx context.Context, sess *wfdurable.Session, conv wfdurable.ConversationID, snap Snapshot) error {
	doc, err := toDoc(snap)
	if err != nil {
		return err
	}
	_, err = sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.continue", 1, doc)
	})
	return err
}

// LoadSnapshot reads the last snapshot, if any.
func LoadSnapshot(sess *wfdurable.Session, conv wfdurable.ConversationID) (Snapshot, bool, error) {
	d, ok := sess.Document(conv, "wf.continue")
	if !ok {
		return Snapshot{}, false, nil
	}
	var doc snapshotDoc
	if err := json.Unmarshal(d.Value, &doc); err != nil {
		return Snapshot{}, false, &wfcore.WFError{Code: wfcore.WF5405, Op: "state_corrupt",
			Msg: "wf.continue is unreadable"}
	}
	snap, err := doc.rebuild(sess, conv)
	if err != nil {
		return Snapshot{}, false, err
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
