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
	s.view.RUnlock()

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
