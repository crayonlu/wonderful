// Package store persists dashboard metadata (pin order, title overrides,
// grouping) in a single SQLite database (issue 0816). Corrupt or newer-schema
// files are never deleted, truncated or modified.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

const (
	MaxMembers = 256
	RankGap    = 1024
	SchemaVer  = 1
)

var (
	ErrStoreFull   = errors.New("WF-STORE-FULL: all 256 members are pinned")
	ErrNewerSchema = errors.New("WF-STORE-SCHEMA: database schema_version is newer than this server")
	ErrUnusable    = errors.New("WF-STORE-CORRUPT: database file is not a SQLite database")
	ErrInvalidID   = errors.New("invalid session id")
)

// Member is one dashboard roster metadata row.
type Member struct {
	SessionID     string `json:"sessionId"`
	Origin        string `json:"origin"`
	Pinned        bool   `json:"pinned"`
	PinRank       int64  `json:"pinRank"`
	TitleOverride string `json:"titleOverride,omitempty"`
	LastSeenMS    int64  `json:"lastSeenMs"`
	OriginKind    string `json:"originKind"`
	Archived      bool   `json:"archived,omitempty"`
}

// LayoutSnapshot is the full dashboard layout state.
type LayoutSnapshot struct {
	Members        []Member `json:"members"`
	Grouping       string   `json:"grouping"` // "state" or "cwd"
	PreviewEnabled bool     `json:"previewEnabled"`
}

type Store struct {
	mu       sync.Mutex
	db       *sql.DB
	path     string
	readOnly bool // true when schema_version > SchemaVer
}

const ddl = `
CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS members(
    session_id TEXT PRIMARY KEY,
    origin TEXT NOT NULL,
    pinned INTEGER NOT NULL DEFAULT 0,
    pin_rank INTEGER NOT NULL,
    title_override TEXT,
    last_seen_ms INTEGER NOT NULL,
    origin_kind TEXT NOT NULL DEFAULT 'local',
    archived INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS layout(key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

// DefaultPath resolves ~/.wonderful/dashboard/workspace.db or WF_DASHBOARD_DB.
func DefaultPath() string {
	if p := os.Getenv("WF_DASHBOARD_DB"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".wonderful", "dashboard", "workspace.db")
}

// Open validates the file header and schema_version before any write.
func Open(path string) (*Store, error) {
	if path == "" {
		path = DefaultPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	newer := false
	if fi, err := os.Stat(path); err == nil && fi.Size() > 0 {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		head := make([]byte, 16)
		_, _ = f.Read(head)
		_ = f.Close()
		if string(head) != "SQLite format 3\x00" {
			return nil, ErrUnusable
		}
		// Read schema_version via a strictly read-only connection first.
		ro, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
		if err != nil {
			return nil, ErrUnusable
		}
		ver, err := readSchemaVersion(ro)
		_ = ro.Close()
		if err != nil {
			return nil, ErrUnusable
		}
		if ver > SchemaVer {
			newer = true
		}
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path, readOnly: newer}
	if !newer {
		if _, err := db.Exec(ddl); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("%w: %v", ErrUnusable, err)
		}
		// Additive column migration for databases created before archive support.
		// Ignore duplicate-column errors when the column already exists.
		_, _ = db.Exec(`ALTER TABLE members ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`)
		_, _ = db.Exec(`INSERT OR IGNORE INTO meta(key, value) VALUES('schema_version', '1')`)
		_, _ = db.Exec(`INSERT OR IGNORE INTO layout(key, value) VALUES('grouping', 'state'), ('preview_enabled', '1')`)
	}
	_ = os.Chmod(path, 0o600)
	return s, nil
}

func readSchemaVersion(db *sql.DB) (int, error) {
	var exists int
	err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='meta'`).Scan(&exists)
	if err != nil {
		return 0, err
	}
	if exists == 0 {
		return 0, nil
	}
	var v int
	err = db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&v)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return v, err
}

// ValidSessionID enforces the safe identifier contract.
func ValidSessionID(id string) bool {
	if id == "" || len(id) > 255 || id == "." || id == ".." {
		return false
	}
	if strings.HasSuffix(id, ".") || strings.HasSuffix(id, " ") {
		return false
	}
	for _, r := range id {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

func (s *Store) beginWrite() (*sql.Tx, error) {
	if s.readOnly {
		return nil, ErrNewerSchema
	}
	return s.db.BeginTx(context.Background(), nil)
}

func (s *Store) Snapshot() (LayoutSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Store) snapshotLocked() (LayoutSnapshot, error) {
	out := LayoutSnapshot{Grouping: "state", PreviewEnabled: true, Members: []Member{}}
	rows, err := s.db.Query(`SELECT session_id, origin, pinned, pin_rank, COALESCE(title_override,''), last_seen_ms, origin_kind, archived FROM members ORDER BY pinned DESC, pin_rank ASC, last_seen_ms DESC, session_id ASC`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Member
		var p, a int
		if err := rows.Scan(&m.SessionID, &m.Origin, &p, &m.PinRank, &m.TitleOverride, &m.LastSeenMS, &m.OriginKind, &a); err != nil {
			return out, err
		}
		m.Pinned = p == 1
		m.Archived = a == 1
		out.Members = append(out.Members, m)
	}
	_ = rows.Close()
	var g string
	if err := s.db.QueryRow(`SELECT value FROM layout WHERE key='grouping'`).Scan(&g); err == nil {
		if g == "state" || g == "cwd" {
			out.Grouping = g
		}
	}
	var pe string
	if err := s.db.QueryRow(`SELECT value FROM layout WHERE key='preview_enabled'`).Scan(&pe); err == nil {
		out.PreviewEnabled = pe != "0"
	}
	return out, nil
}

// RecordActivity inserts/updates last_seen_ms for ids, evicting the oldest
// unpinned rows inside the same transaction when exceeding 256 members.
// If every row is pinned it rolls back with ErrStoreFull and no partial writes.
func (s *Store) RecordActivity(ids []string, nowMS int64) (evicted []string, err error) {
	for _, id := range ids {
		if !ValidSessionID(id) {
			return nil, ErrInvalidID
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range ids {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM members WHERE session_id=?`, id).Scan(&exists); err != nil {
			return nil, err
		}
		if exists == 0 {
			for {
				var cnt int
				if err := tx.QueryRow(`SELECT COUNT(*) FROM members`).Scan(&cnt); err != nil {
					return nil, err
				}
				if cnt < MaxMembers {
					break
				}
				var victim string
				err := tx.QueryRow(`SELECT session_id FROM members WHERE pinned=0 ORDER BY last_seen_ms ASC, session_id ASC LIMIT 1`).Scan(&victim)
				if err == sql.ErrNoRows {
					return nil, ErrStoreFull
				}
				if err != nil {
					return nil, err
				}
				if _, err := tx.Exec(`DELETE FROM members WHERE session_id=?`, victim); err != nil {
					return nil, err
				}
				evicted = append(evicted, victim)
			}
			// origin written once, never updated afterwards.
			if _, err := tx.Exec(`INSERT INTO members(session_id, origin, pinned, pin_rank, title_override, last_seen_ms, origin_kind) VALUES(?,?,0,0,NULL,?,'local')`,
				id, "local", nowMS+int64(i)); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`UPDATE members SET last_seen_ms=? WHERE session_id=?`, nowMS+int64(i), id); err != nil {
				return nil, err
			}
		}
	}
	return evicted, tx.Commit()
}

// SetPinned pins or unpins a member and places it at the end of the pin order.
func (s *Store) SetPinned(id string, pinned bool) error {
	if !ValidSessionID(id) {
		return ErrInvalidID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if pinned {
		var maxRank sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(pin_rank) FROM members WHERE pinned=1`).Scan(&maxRank); err != nil {
			return err
		}
		rank := int64(RankGap)
		if maxRank.Valid {
			rank = maxRank.Int64 + RankGap
		}
		res, err := tx.Exec(`UPDATE members SET pinned=1, pin_rank=? WHERE session_id=?`, rank, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
	} else {
		if _, err := tx.Exec(`UPDATE members SET pinned=0, pin_rank=0 WHERE session_id=?`, id); err != nil {
			return err
		}
		if err := rebalanceRanksTx(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MovePinOrder moves a pinned member between prevID and nextID (empty strings
// denote the start/end of the pinned list) and assigns strict RANK_GAP ranks.
func (s *Store) MovePinOrder(sessionID, prevID, nextID string) error {
	if !ValidSessionID(sessionID) {
		return ErrInvalidID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT session_id FROM members WHERE pinned=1 ORDER BY pin_rank ASC, session_id ASC`)
	if err != nil {
		return err
	}
	var order []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		order = append(order, id)
	}
	_ = rows.Close()
	found := false
	var filtered []string
	for _, id := range order {
		if id == sessionID {
			found = true
			continue
		}
		filtered = append(filtered, id)
	}
	if !found {
		return nil
	}
	idx := -1
	for i, id := range filtered {
		if id == prevID {
			idx = i
			break
		}
	}
	pos := 0
	switch {
	case prevID != "" && idx >= 0:
		pos = idx + 1
		// If nextID is supplied and lies after prevID, insert directly before nextID
		// only when nextID immediately follows prevID; prevID+1 is canonical.
	case prevID == "" && nextID != "":
		for i, id := range filtered {
			if id == nextID {
				pos = i
				break
			}
		}
	case prevID != "" && idx < 0:
		// prevID not pinned (e.g. absent): fall back to before nextID or end.
		pos = len(filtered)
		if nextID != "" {
			for i, id := range filtered {
				if id == nextID {
					pos = i
					break
				}
			}
		}
	default:
		pos = len(filtered)
	}
	out := make([]string, 0, len(filtered)+1)
	out = append(out, filtered[:pos]...)
	out = append(out, sessionID)
	out = append(out, filtered[pos:]...)
	for i, id := range out {
		if _, err := tx.Exec(`UPDATE members SET pin_rank=? WHERE session_id=?`, int64((i+1)*RankGap), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func rebalanceRanksTx(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT session_id FROM members WHERE pinned=1 ORDER BY pin_rank ASC, session_id ASC`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	_ = rows.Close()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE members SET pin_rank=? WHERE session_id=?`, int64((i+1)*RankGap), id); err != nil {
			return err
		}
	}
	return nil
}

// SetTitleOverride sets a user title override (higher priority than auto title).
func (s *Store) SetTitleOverride(sessionID, title string) error {
	if !ValidSessionID(sessionID) {
		return ErrInvalidID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE members SET title_override=? WHERE session_id=?`, title, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Remove(sessionID string) error {
	if !ValidSessionID(sessionID) {
		return ErrInvalidID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM members WHERE session_id=?`, sessionID); err != nil {
		return err
	}
	if err := rebalanceRanksTx(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetGrouping(mode string) error {
	if mode != "state" && mode != "cwd" {
		mode = "state" // unknown enum falls back to state
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO layout(key, value) VALUES('grouping', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, mode); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetPreview(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	v := "0"
	if enabled {
		v = "1"
	}
	if _, err := tx.Exec(`INSERT INTO layout(key, value) VALUES('preview_enabled', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, v); err != nil {
		return err
	}
	return tx.Commit()
}

// SetArchived marks a session archived (hidden from Dashboard, history kept).
// Upserts so disk-only sessions absent from members can still be archived.
func (s *Store) SetArchived(id string, archived bool) error {
	if !ValidSessionID(id) {
		return ErrInvalidID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	v := 0
	if archived {
		v = 1
	}
	if _, err := tx.Exec(
		`INSERT INTO members(session_id, origin, pinned, pin_rank, last_seen_ms, origin_kind, archived)
		 VALUES(?, 'local', 0, 0, ?, 'local', ?)
		 ON CONFLICT(session_id) DO UPDATE SET archived=excluded.archived`,
		id, time.Now().UnixMilli(), v,
	); err != nil {
		return err
	}
	return tx.Commit()
}

var _ StoreContract = (*Store)(nil)

// StoreContract is the issue 0816 interface shape.
type StoreContract interface {
	Snapshot() (LayoutSnapshot, error)
	RecordActivity(ids []string, nowMS int64) ([]string, error)
	SetPinned(id string, pinned bool) error
	MovePinOrder(sessionID string, prevID, nextID string) error
	SetTitleOverride(sessionID, title string) error
	Remove(sessionID string) error
	Close() error
}
