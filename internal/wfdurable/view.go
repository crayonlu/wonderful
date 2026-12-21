package wfdurable

import (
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

	var flat []message.Message
	for _, e := range entries {
		switch e.Kind {
		case KindReset:
			flat = nil
		default:
			flat = append(flat, e.Model...)
		}
	}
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
