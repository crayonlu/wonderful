package wfdurable

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// ManagerOptions bounds the resident session set.
type ManagerOptions struct {
	MaxOpenSessions int
	Retention       time.Duration
}

func (o ManagerOptions) withDefaults() ManagerOptions {
	if o.MaxOpenSessions <= 0 {
		o.MaxOpenSessions = 1000
	}
	if o.Retention <= 0 {
		o.Retention = 10 * time.Minute
	}
	return o
}

// Manager owns one SQLite database per session under a directory. Sessions are
// independent writers; idle detached sessions are unloaded to bound memory/FDs.
type Manager struct {
	dir  string
	opts ManagerOptions

	mu       sync.Mutex
	sessions map[string]*Session
	attached map[string]bool
	pinned   map[string]bool
}

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// OpenManager creates dir (0700) with the default resident cap and retention.
func OpenManager(dir string) (*Manager, error) {
	return OpenManagerWithOptions(dir, ManagerOptions{})
}

// OpenManagerWithOptions creates dir (0700) and applies the resident policy.
func OpenManagerWithOptions(dir string, opts ManagerOptions) (*Manager, error) {
	if dir == "" {
		return nil, &wfcore.WFError{Code: wfcore.WF7003, Op: "invalid_session_dir", Msg: "session dir is empty"}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Manager{
		dir: dir, opts: opts.withDefaults(),
		sessions: map[string]*Session{}, attached: map[string]bool{}, pinned: map[string]bool{},
	}, nil
}

// Dir returns the directory holding the session databases.
func (m *Manager) Dir() string { return m.dir }

// Path returns the database path for one session.
func (m *Manager) Path(id string) (string, error) {
	if !sessionIDRe.MatchString(id) {
		return "", &wfcore.WFError{Code: wfcore.WF7003, Op: "invalid_session_id",
			Msg: fmt.Sprintf("session id %q must match %s", id, sessionIDRe)}
	}
	return filepath.Join(m.dir, id+".db"), nil
}

// Open opens (or returns) the Session for id and marks it attached, so idle
// unload does not evict an interactive session.
func (m *Manager) Open(id string) (*Session, error) { return m.open(id, true) }

// OpenDetached opens a session without attaching it, so Reap can unload it.
func (m *Manager) OpenDetached(id string) (*Session, error) { return m.open(id, false) }

func (m *Manager) open(id string, attach bool) (*Session, error) {
	path, err := m.Path(id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[id]; s != nil {
		if attach {
			m.attached[id] = true
		}
		s.Touch()
		return s, nil
	}
	m.reapLocked(time.Now())
	if len(m.sessions) >= m.opts.MaxOpenSessions {
		m.evictOneLocked()
	}
	store, err := OpenSQLite(path)
	if err != nil {
		return nil, err
	}
	sess, err := Open(store)
	if err != nil {
		store.Close()
		return nil, err
	}
	sess.Touch()
	m.sessions[id] = sess
	if attach {
		m.attached[id] = true
	}
	return sess, nil
}

// Detach clears the attachment so the session may be unloaded when idle.
func (m *Manager) Detach(id string) {
	m.mu.Lock()
	delete(m.attached, id)
	m.mu.Unlock()
}

// Pin keeps a session resident regardless of attachment.
func (m *Manager) Pin(id string, on bool) {
	m.mu.Lock()
	if on {
		m.pinned[id] = true
	} else {
		delete(m.pinned, id)
	}
	m.mu.Unlock()
}

// Reap unloads detached, unpinned sessions idle longer than Retention.
func (m *Manager) Reap(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reapLocked(now)
}

func (m *Manager) reapLocked(now time.Time) {
	for id, s := range m.sessions {
		if m.attached[id] || m.pinned[id] {
			continue
		}
		if now.Sub(s.LastUsed()) > m.opts.Retention {
			_ = s.Close()
			delete(m.sessions, id)
		}
	}
}

func (m *Manager) evictOneLocked() {
	var victim string
	var oldest time.Time
	for id, s := range m.sessions {
		if m.attached[id] || m.pinned[id] {
			continue
		}
		used := s.LastUsed()
		if victim == "" || used.Before(oldest) {
			victim, oldest = id, used
		}
	}
	if victim == "" {
		return
	}
	_ = m.sessions[victim].Close()
	delete(m.sessions, victim)
}

// Stats reports resident sessions.
type ManagerStats struct {
	OpenSessions int
	Attached     int
	Pinned       int
}

// Stats returns a snapshot of the resident set.
func (m *Manager) Stats() ManagerStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ManagerStats{OpenSessions: len(m.sessions), Attached: len(m.attached), Pinned: len(m.pinned)}
}

// List returns the session ids with a database in the directory.
func (m *Manager) List() ([]string, error) {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".db")
		if sessionIDRe.MatchString(id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Close closes every open session.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var first error
	for id, s := range m.sessions {
		if err := s.Close(); err != nil && first == nil {
			first = err
		}
		delete(m.sessions, id)
	}
	return first
}
