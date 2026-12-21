package wfdurable

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Manager owns one SQLite database per session under a directory. Sessions are
// independent writers, so N concurrent conversations do not contend on one
// SQLite write lock.
type Manager struct {
	dir string

	mu       sync.Mutex
	sessions map[string]*Session
}

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// OpenManager creates dir (0700) and returns an empty manager.
func OpenManager(dir string) (*Manager, error) {
	if dir == "" {
		return nil, &wfcore.WFError{Code: wfcore.WF7003, Op: "invalid_session_dir", Msg: "session dir is empty"}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Manager{dir: dir, sessions: map[string]*Session{}}, nil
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

// Open opens (or returns) the Session for id. Different ids write concurrently.
func (m *Manager) Open(id string) (*Session, error) {
	path, err := m.Path(id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[id]; s != nil {
		return s, nil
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
	m.sessions[id] = sess
	return sess, nil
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
