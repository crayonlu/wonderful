package wfdurable

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// AgentState is the per-conversation model choice persisted as wf.agent.
type AgentState struct {
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	System   string `json:"system,omitempty"`
	MaxTurns int    `json:"max_turns,omitempty"`
	// Cwd is the workspace the session ran in; session search filters by it.
	Cwd string `json:"cwd,omitempty"`
	// PrefixHash is the frozen system+tools digest, used by continue dry-run.
	PrefixHash string `json:"prefix_hash,omitempty"`
}

// Agent reads wf.agent, returning zero values when absent.
func (s *Session) Agent(conv ConversationID) AgentState {
	var st AgentState
	if d, ok := s.Document(conv, "wf.agent"); ok {
		_ = json.Unmarshal(d.Value, &st)
	}
	return st
}

// SetAgent persists the agent choice in one commit.
func (s *Session) SetAgent(ctx context.Context, conv ConversationID, st AgentState) error {
	_, err := s.Commit(ctx, func(tx *Tx) error {
		return tx.PutDocument(conv, "wf.agent", 1, st)
	})
	return err
}

// AppendUser records one user input as an immutable entry.
func (s *Session) AppendUser(ctx context.Context, conv ConversationID, text string) (EntryID, error) {
	return s.AppendUserMessage(ctx, conv, message.ItemUser{
		Content: []message.Content{{Type: "text", Text: text}},
		Gen:     1,
	})
}

// Rewind marks the conversation as truncated at the entry with toID: the
// projection ignores everything committed after it. The log stays append-only.
func (s *Session) Rewind(ctx context.Context, conv ConversationID, toID EntryID) (Seq, error) {
	var cut Seq
	found := false
	for _, e := range s.Entries(conv) {
		if e.ID == toID {
			cut, found = e.Seq, true
			break
		}
	}
	if !found {
		return 0, &wfcore.WFError{Code: wfcore.WF7201, Op: "checkpoint_missing",
			Msg: fmt.Sprintf("no entry %d to rewind to", toID)}
	}
	var seq Seq
	_, err := s.Commit(ctx, func(tx *Tx) error {
		tx.Append(conv, KindRewind, 0, nil, map[string]any{
			"to_seq": uint64(cut), "to_entry": uint64(toID),
		})
		seq = tx.seq
		return nil
	})
	return seq, err
}

// AppendUserMessage records a full user item, including attachments (0207).
func (s *Session) AppendUserMessage(ctx context.Context, conv ConversationID, msg message.ItemUser) (EntryID, error) {
	var id EntryID
	_, err := s.Commit(ctx, func(tx *Tx) error {
		id = tx.Append(conv, KindUser, 1, s.redactMessages([]message.Message{msg}), nil)
		return nil
	})
	return id, err
}
