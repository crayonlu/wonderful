package wfdurable

import "sync"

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
