package wfdurable

import (
	"sort"
	"sync"
)

// MemoryStorage is an in-memory Storage for tests and ephemeral sessions.
type MemoryStorage struct {
	mu      sync.Mutex
	state   State
	commits []*Commit
}

// NewMemory returns an empty in-memory storage.
func NewMemory() *MemoryStorage {
	return &MemoryStorage{state: State{Seq: 0}}
}

func (m *MemoryStorage) Load() (*State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneState(&m.state), nil
}

func (m *MemoryStorage) Commit(c *Commit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *c
	m.commits = append(m.commits, &cp)
	applyCommit(&m.state, c)
	return nil
}

// CommitBatch applies every commit in order under one lock.
func (m *MemoryStorage) CommitBatch(batch []*Commit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range batch {
		cp := *c
		m.commits = append(m.commits, &cp)
		applyCommit(&m.state, c)
	}
	return nil
}

func (m *MemoryStorage) Close() error { return nil }

// Commits returns a copy of the raw commit log, for replay tests.
func (m *MemoryStorage) Commits() []Commit {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Commit, len(m.commits))
	for i, c := range m.commits {
		out[i] = *c
	}
	return out
}

func applyCommit(st *State, c *Commit) {
	st.Seq = c.Seq
	st.Entries = append(st.Entries, c.Entries...)
	for _, d := range c.Documents {
		found := false
		for i := range st.Documents {
			if st.Documents[i].Conversation == d.Conversation && st.Documents[i].Kind == d.Kind {
				st.Documents[i] = d
				found = true
				break
			}
		}
		if !found {
			st.Documents = append(st.Documents, d)
		}
	}
	st.Submissions = append(st.Submissions, c.Submissions...)
	for _, e := range c.Entries {
		if e.ID >= st.NextEntry {
			st.NextEntry = e.ID + 1
		}
	}
	for _, s := range c.Submissions {
		if s.ID >= st.NextSubmission {
			st.NextSubmission = s.ID + 1
		}
	}
}

func cloneState(st *State) *State {
	cp := *st
	cp.Entries = append([]Entry(nil), st.Entries...)
	cp.Documents = append([]Document(nil), st.Documents...)
	cp.Submissions = append([]Submission(nil), st.Submissions...)
	return &cp
}

// LoadIncremental returns the same records trimmed to the per-conversation tail.
func (m *MemoryStorage) LoadIncremental(opts LoadOptions) (*State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := cloneState(&m.state)
	return trimState(st, opts.TailPerConv), nil
}

// EntriesBefore pages older entries of one conversation.
func (m *MemoryStorage) EntriesBefore(conv ConversationID, before Seq, limit int) ([]Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 {
		limit = 512
	}
	var out []Entry
	for _, e := range m.state.Entries {
		if e.Conversation == conv && e.Seq < before {
			out = append(out, e)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return cloneEntries(out), nil
}

// trimState keeps the newest tail per conversation, extended back to the newest
// reset so the active context stays exact.
func trimState(st *State, tail int) *State {
	if tail <= 0 {
		tail = 512
	}
	byConv := map[ConversationID][]Entry{}
	for _, e := range st.Entries {
		byConv[e.Conversation] = append(byConv[e.Conversation], e)
	}
	out := &State{
		NextEntry: st.NextEntry, NextSubmission: st.NextSubmission, Seq: st.Seq,
		Documents: st.Documents, Submissions: st.Submissions, Truncated: map[ConversationID]bool{},
	}
	for conv, list := range byConv {
		start := len(list) - tail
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
		if start > 0 {
			out.Truncated[conv] = true
		}
		out.Entries = append(out.Entries, list[start:]...)
	}
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Seq < out.Entries[j].Seq })
	return out
}
