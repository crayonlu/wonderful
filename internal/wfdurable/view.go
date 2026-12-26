package wfdurable

import (
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// publish applies one durable commit to the published view in Seq order. It is
// called by the coordinator after CommitBatch succeeds.
func (s *Session) publish(tx *Tx) error {
	s.view.Lock()
	defer s.view.Unlock()
	for _, e := range tx.entries {
		s.entries = append(s.entries, e)
		s.index[e.Conversation] = append(s.index[e.Conversation], e)
		delete(s.cache, e.Conversation)
		s.trimLocked(e.Conversation)
	}
	for _, d := range tx.docs {
		s.docs[docKey{d.Conversation, d.Kind}] = d
	}
	for _, sub := range tx.subs {
		s.subs = append(s.subs, sub)
		if sub.RequestID != "" {
			key := reqKey{sub.Conversation, sub.RequestID}
			delete(s.pending, key)
			s.byReq[key] = sub.ID
		}
	}
	return nil
}

// applyRewind drops every entry committed after the last rewind target.
func applyRewind(entries []Entry) []Entry {
	last, cut := -1, Seq(0)
	for i, e := range entries {
		if e.Kind != KindRewind {
			continue
		}
		var data struct {
			ToSeq uint64 `json:"to_seq"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			continue
		}
		last, cut = i, Seq(data.ToSeq)
	}
	if last < 0 {
		return entries
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.Seq <= cut {
			out = append(out, e)
		}
	}
	return out
}

// RuntimeContextID is the ItemUser.ID of the per-run dynamic context block
// (<runtime-context>) appended by the runner. It is not part of the user's task.
const RuntimeContextID = "runtime-context"

// IsRuntimeContext reports whether m is an injected <runtime-context> user
// message rather than a real user turn.
func IsRuntimeContext(m message.Message) bool {
	u, ok := m.(message.ItemUser)
	return ok && (u.SyntheticReason == message.SyntheticRuntimeContext || u.ID == RuntimeContextID)
}

// flatWithSeqs flattens entries (honouring KindReset) and keeps at most one
// <runtime-context> block — the newest — pinned as the first message after
// system so the latest user turn always ends with the real user input (grok's
// <user_info> preamble placement). Older blocks stay in the immutable log.
// Compaction head/summary follow the runtime context. seqs[i] is the source
// entry Seq for msgs[i] (0 for synthetic summary/head/runtime-state items).
func flatWithSeqs(entries []Entry, head []message.Message, summary []message.Message) ([]message.Message, []Seq) {
	var msgs []message.Message
	var seqs []Seq
	var ctxMsg message.Message
	var ctxSeq Seq
	for _, e := range entries {
		if e.Kind == KindReset {
			msgs, seqs, ctxMsg, ctxSeq = nil, nil, nil, 0
			continue
		}
		for _, m := range e.Model {
			if IsRuntimeContext(m) {
				ctxMsg, ctxSeq = m, e.Seq
				continue
			}
			msgs = append(msgs, m)
			seqs = append(seqs, e.Seq)
		}
	}
	if ctxMsg != nil {
		msgs = append([]message.Message{ctxMsg}, msgs...)
		seqs = append([]Seq{ctxSeq}, seqs...)
	}
	if summary != nil {
		msgs = append(append([]message.Message(nil), summary...), msgs...)
		seqs = append(make([]Seq, len(summary)), seqs...)
	}
	if head != nil {
		msgs = append(append([]message.Message(nil), head...), msgs...)
		seqs = append(make([]Seq, len(head)), seqs...)
	}
	return msgs, seqs
}

// applyCompaction returns the entries from the last compaction boundary on,
// plus the preserved first user message and the summary/runtime-state items.
// A reset after the compaction voids it.
func applyCompaction(entries []Entry) ([]Entry, []message.Message, []message.Message) {
	lastCompaction, lastReset := -1, -1
	for i, e := range entries {
		switch e.Kind {
		case KindCompaction:
			lastCompaction = i
		case KindReset:
			lastReset = i
		}
	}
	if lastCompaction < 0 || lastReset > lastCompaction {
		return entries, nil, nil
	}
	var data struct {
		Summary      string `json:"summary"`
		RuntimeState string `json:"runtime_state"`
		FirstKept    uint64 `json:"first_kept"`
	}
	if err := json.Unmarshal(entries[lastCompaction].Data, &data); err != nil {
		return entries, nil, nil
	}
	var head []message.Message
	for _, e := range entries[:lastCompaction] {
		for _, m := range e.Model {
			if u, ok := m.(message.ItemUser); ok && !IsRuntimeContext(u) {
				head = []message.Message{u}
				break
			}
		}
		if head != nil {
			break
		}
	}
	cut := Seq(data.FirstKept)
	kept := make([]Entry, 0, len(entries)-lastCompaction)
	for _, e := range entries {
		if e.Kind == KindCompaction || e.Seq < cut {
			continue
		}
		kept = append(kept, e)
	}
	injected := []message.Message{message.ItemSummary{FirstKept: int(cut), Text: data.Summary}}
	if data.RuntimeState != "" {
		injected = append(injected, message.ItemUser{
			ID: "runtime-state", SyntheticReason: message.SyntheticCompaction,
			Gen:     0,
			Content: []message.Content{{Type: "text", Text: data.RuntimeState}},
		})
	}
	return kept, head, injected
}

// Context derives the provider messages for one conversation. Readers may see
// the published prefix (one commit stale at worst); the result is cached by
// conversation and invalidated on publication.
func (s *Session) Context(conv ConversationID) ([]message.Message, error) {
	s.view.RLock()
	if cached, ok := s.cache[conv]; ok {
		out := append([]message.Message(nil), cached...)
		s.view.RUnlock()
		return out, nil
	}
	entries := append([]Entry(nil), s.index[conv]...)
	truncated := s.truncated[conv]
	page := s.page
	s.view.RUnlock()

	if truncated && !hasReset(entries) && page != nil {
		for len(entries) > 0 {
			older, err := page.EntriesBefore(conv, entries[0].Seq, 512)
			if err != nil {
				return nil, err
			}
			if len(older) == 0 {
				break
			}
			entries = append(older, entries...)
		}
	}

	entries = applyRewind(entries)
	entries, head, summary := applyCompaction(entries)
	flat, _ := flatWithSeqs(entries, head, summary)
	msgs, err := Normalize(flat)
	if err != nil {
		return nil, err
	}
	s.view.Lock()
	if _, ok := s.cache[conv]; !ok {
		s.cache[conv] = msgs
	}
	cached := s.cache[conv]
	s.view.Unlock()
	return append([]message.Message(nil), cached...), nil
}

// Entries returns a deep copy of the published entries of one conversation.
func (s *Session) Entries(conv ConversationID) []Entry {
	s.view.RLock()
	defer s.view.RUnlock()
	return cloneEntries(s.index[conv])
}

// Document reads a copy of one typed document; ok is false when never written.
func (s *Session) Document(conv ConversationID, kind string) (Document, bool) {
	s.view.RLock()
	defer s.view.RUnlock()
	d, ok := s.docs[docKey{conv, kind}]
	if ok {
		d.Value = append([]byte(nil), d.Value...)
	}
	return d, ok
}

// Submissions returns a copy of every published submission.
func (s *Session) Submissions() []Submission {
	s.view.RLock()
	defer s.view.RUnlock()
	return append([]Submission(nil), s.subs...)
}

// EntriesPage returns older entries before a Seq, newest page first internally
// but ordered by Seq. It is the paging surface for CLI/export/taskboard.
func (s *Session) EntriesPage(conv ConversationID, before Seq, limit int) ([]Entry, error) {
	if s.page != nil {
		return s.page.EntriesBefore(conv, before, limit)
	}
	s.view.RLock()
	defer s.view.RUnlock()
	var out []Entry
	for _, e := range s.index[conv] {
		if before == 0 || e.Seq < before {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return cloneEntries(out), nil
}

func hasReset(entries []Entry) bool {
	for _, e := range entries {
		if e.Kind == KindReset {
			return true
		}
	}
	return false
}

// trimLocked bounds the resident tail but keeps the newest reset and everything
// after it, so the active context never starts before its floor.
func (s *Session) trimLocked(conv ConversationID) {
	list := s.index[conv]
	start := len(list) - s.tail
	if start < 0 {
		start = 0
	}
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Kind == KindReset {
			if i < start {
				start = i
			}
			break
		}
	}
	if start <= 0 {
		return
	}
	s.index[conv] = list[start:]
	s.truncated[conv] = true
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

// entriesLocked returns a copy of one conversation's published entries. The
// caller must hold view (read or write).
func (s *Session) entriesLocked(conv ConversationID) []Entry {
	return append([]Entry(nil), s.index[conv]...)
}
