package wfdurable

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// Session is one mutation line over a Storage. Every Commit is serialized,
// assigned a Seq, written atomically, and only then applied to memory.
type Session struct {
	mu    sync.Mutex
	store Storage

	seq     Seq
	nextEnt EntryID
	nextSub SubmissionID
	entries []Entry
	docs    map[docKey]Document
	subs    []Submission
	byReq   map[reqKey]SubmissionID
	closed  bool
}

type docKey struct {
	conv ConversationID
	kind string
}
type reqKey struct {
	conv      ConversationID
	requestID string
}

// Open loads the materialized state and starts a Session.
func Open(store Storage) (*Session, error) {
	st, err := store.Load()
	if err != nil {
		return nil, err
	}
	s := &Session{
		store: store, seq: st.Seq, nextEnt: st.NextEntry, nextSub: st.NextSubmission,
		entries: st.Entries, docs: map[docKey]Document{}, byReq: map[reqKey]SubmissionID{},
	}
	for _, d := range st.Documents {
		s.docs[docKey{d.Conversation, d.Kind}] = d
	}
	for _, sub := range st.Submissions {
		s.subs = append(s.subs, sub)
		if sub.RequestID != "" {
			s.byReq[reqKey{sub.Conversation, sub.RequestID}] = sub.ID
		}
	}
	return s, nil
}

// Close releases the storage.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.store.Close()
}

// Seq returns the newest committed sequence.
func (s *Session) Seq() Seq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// Tx is the write surface of one atomic commit.
type Tx struct {
	s       *Session
	seq     Seq
	entries []Entry
	docs    []Document
	subs    []Submission
}

// Append adds one immutable entry and returns its eventual ID.
func (tx *Tx) Append(conv ConversationID, kind string, gen message.Generation, model []message.Message, data any) EntryID {
	id := tx.s.nextEnt + EntryID(len(tx.entries)) + 1
	raw, _ := json.Marshal(data)
	if data == nil {
		raw = nil
	}
	tx.entries = append(tx.entries, Entry{
		ID: id, Conversation: conv, Kind: kind, Model: model, Data: raw, Gen: gen, Seq: tx.seq,
	})
	return id
}

// PutDocument writes typed state. The value must be JSON-marshalable.
func (tx *Tx) PutDocument(conv ConversationID, kind string, version uint32, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tx.docs = append(tx.docs, Document{Conversation: conv, Kind: kind, Version: version, Value: raw, UpdatedSeq: tx.seq})
	return nil
}

// Admit records a durably queued input. A repeated requestID returns the
// existing submission, which makes retries idempotent.
func (tx *Tx) Admit(conv ConversationID, requestID, kind, content string) (SubmissionID, bool) {
	if requestID != "" {
		if id, ok := tx.s.byReq[reqKey{conv, requestID}]; ok {
			return id, false
		}
		for _, sub := range tx.subs {
			if sub.RequestID == requestID && sub.Conversation == conv {
				return sub.ID, false
			}
		}
	}
	id := tx.s.nextSub + SubmissionID(len(tx.subs)) + 1
	tx.subs = append(tx.subs, Submission{
		ID: id, Conversation: conv, RequestID: requestID, Kind: kind,
		Content: content, Status: StatusQueued, Seq: tx.seq,
	})
	return id, true
}

// Commit runs fn and stores every write atomically. Nothing is applied to
// memory unless Storage accepted the whole commit.
func (s *Session) Commit(ctx context.Context, fn func(*Tx) error) (Seq, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, &wfcore.WFError{Code: wfcore.WF7000, Op: "session_closed", Msg: "session is closed"}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	tx := &Tx{s: s, seq: s.seq + 1}
	if err := fn(tx); err != nil {
		return 0, err
	}
	if len(tx.entries) == 0 && len(tx.docs) == 0 && len(tx.subs) == 0 {
		return s.seq, nil
	}
	commit := &Commit{
		Seq: tx.seq, TimeUnixMS: TimeNow().UnixMilli(),
		Entries: tx.entries, Documents: tx.docs, Submissions: tx.subs,
	}
	if err := s.store.Commit(commit); err != nil {
		return 0, err
	}
	s.seq = tx.seq
	s.nextEnt += EntryID(len(tx.entries))
	s.nextSub += SubmissionID(len(tx.subs))
	s.entries = append(s.entries, tx.entries...)
	s.subs = append(s.subs, tx.subs...)
	for _, d := range tx.docs {
		s.docs[docKey{d.Conversation, d.Kind}] = d
	}
	for _, sub := range tx.subs {
		if sub.RequestID != "" {
			s.byReq[reqKey{sub.Conversation, sub.RequestID}] = sub.ID
		}
	}
	return s.seq, nil
}

// Entries returns a deep copy of the committed entries of one conversation in
// Seq order, so callers cannot mutate committed state.
func (s *Session) Entries(conv ConversationID) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneEntries(s.orderedEntries(conv))
}

// Document reads a copy of one typed document; ok is false when never written.
func (s *Session) Document(conv ConversationID, kind string) (Document, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.docs[docKey{conv, kind}]
	if ok {
		d.Value = append([]byte(nil), d.Value...)
	}
	return d, ok
}

func cloneEntries(in []Entry) []Entry {
	out := make([]Entry, len(in))
	for i, e := range in {
		e.Model = append([]message.Message(nil), e.Model...)
		e.Data = append([]byte(nil), e.Data...)
		out[i] = e
	}
	return out
}

// Submissions returns a copy of every submission.
func (s *Session) Submissions() []Submission {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Submission(nil), s.subs...)
}

// AgentState is the per-conversation model choice persisted as wf.agent.
type AgentState struct {
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	System   string `json:"system,omitempty"`
	MaxTurns int    `json:"max_turns,omitempty"`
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
	var id EntryID
	_, err := s.Commit(ctx, func(tx *Tx) error {
		id = tx.Append(conv, KindUser, 1, []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: text}},
			Gen:     1,
		}}, nil)
		return nil
	})
	return id, err
}

// Recover closes an interrupted turn deterministically: it synthesizes an error
// result for every tool call without one and appends a turn_end marker. It is
// idempotent and safe to call on every open.
func (s *Session) Recover(ctx context.Context, conv ConversationID) (int, error) {
	recovered := 0
	_, err := s.Commit(ctx, func(tx *Tx) error {
		// Commit holds the mutation lock, so this read and the appends it
		// decides on are one atomic step: concurrent Recover calls cannot
		// both close the same interrupted turn.
		entries := tx.s.orderedEntries(conv)
		lastEnd := -1
		for i, e := range entries {
			if e.Kind == KindTurnEnd {
				lastEnd = i
			}
		}
		if lastEnd == len(entries)-1 {
			return nil
		}
		// A lone user entry is the start of the next turn, not an interrupted one.
		hasProgress := false
		for _, e := range entries[lastEnd+1:] {
			if e.Kind == KindAssistant || e.Kind == KindToolResult {
				hasProgress = true
			}
		}
		if !hasProgress {
			return nil
		}
		answered := map[message.ToolCallID]bool{}
		var calls []message.ItemToolCall
		for _, e := range entries[lastEnd+1:] {
			for _, m := range e.Model {
				switch v := m.(type) {
				case message.ItemToolCall:
					calls = append(calls, v)
				case message.ItemToolResult:
					answered[v.ID] = true
				}
			}
		}
		var missing []message.ItemToolResult
		for _, c := range calls {
			if !answered[c.ID] {
				missing = append(missing, message.ItemToolResult{
					ID: c.ID, IsError: true, Gen: c.Gen,
					Content: []message.Content{{Type: "text", Text: "tool call interrupted by process restart"}},
				})
			}
		}
		gen := message.Generation(1)
		if len(entries) > 0 {
			gen = entries[len(entries)-1].Gen
		}
		if len(missing) > 0 {
			msgs := make([]message.Message, len(missing))
			for i, r := range missing {
				msgs[i] = r
			}
			tx.Append(conv, KindToolResult, gen, msgs, map[string]any{"recovered": true})
		}
		tx.Append(conv, KindTurnEnd, gen, nil, map[string]any{
			"reason": string(wfcore.ExitInterrupted), "recovered": true,
		})
		recovered = len(missing)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return recovered, nil
}
