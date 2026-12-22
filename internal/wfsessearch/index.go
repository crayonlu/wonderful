// Package wfsessearch indexes past sessions for `session_search` (issue 0204).
// The SQLite file is a rebuildable cache: the durable session databases remain
// the source of truth, and deleting the index only costs a reindex.
package wfsessearch

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Config controls the session index.
type Config struct {
	// SessionsDir holds the durable `<id>.db` session files.
	SessionsDir string `toml:"sessions_dir"`
	// IndexPath is the cache database.
	IndexPath string `toml:"index_path"`
	// TitleWeight is the bm25 weight of the title column (content is 1.0).
	TitleWeight  float64 `toml:"title_weight"`
	LimitDefault int     `toml:"limit_default"`
	LimitMax     int     `toml:"limit_max"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	home, _ := os.UserHomeDir()
	return Config{
		SessionsDir:  filepath.Join(home, ".local", "state", "wonderful", "sessions"),
		IndexPath:    filepath.Join(home, ".wonderful", "index", "sessions.sqlite"),
		TitleWeight:  10,
		LimitDefault: 20,
		LimitMax:     100,
	}
}

const schema = `
CREATE TABLE IF NOT EXISTS session_docs(
  session_id TEXT PRIMARY KEY,
  cwd TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL DEFAULT '',
  content_hash TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS session_docs_fts USING fts5(
  title, content, content='session_docs', content_rowid='rowid',
  tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER IF NOT EXISTS session_docs_ai AFTER INSERT ON session_docs BEGIN
  INSERT INTO session_docs_fts(rowid,title,content) VALUES (new.rowid,new.title,new.content);
END;
CREATE TRIGGER IF NOT EXISTS session_docs_ad AFTER DELETE ON session_docs BEGIN
  INSERT INTO session_docs_fts(session_docs_fts,rowid,title,content)
  VALUES ('delete',old.rowid,old.title,old.content);
END;
CREATE TRIGGER IF NOT EXISTS session_docs_au AFTER UPDATE ON session_docs BEGIN
  INSERT INTO session_docs_fts(session_docs_fts,rowid,title,content)
  VALUES ('delete',old.rowid,old.title,old.content);
  INSERT INTO session_docs_fts(rowid,title,content) VALUES (new.rowid,new.title,new.content);
END;
CREATE TABLE IF NOT EXISTS reindex_claim(
  id INTEGER PRIMARY KEY CHECK(id=1),
  owner TEXT NOT NULL,
  expires INTEGER NOT NULL
);
`

// Index is the session search cache. It is safe for concurrent use.
type Index struct {
	cfg Config
	db  *sql.DB
}

// Open opens (or creates) the index and quarantines a corrupt file once.
func Open(cfg Config) (*Index, error) {
	if cfg.SessionsDir == "" {
		cfg.SessionsDir = DefaultConfig().SessionsDir
	}
	if cfg.IndexPath == "" {
		cfg.IndexPath = DefaultConfig().IndexPath
	}
	if cfg.TitleWeight <= 0 {
		cfg.TitleWeight = 10
	}
	if cfg.LimitDefault <= 0 {
		cfg.LimitDefault = 20
	}
	if cfg.LimitMax <= 0 {
		cfg.LimitMax = 100
	}
	if err := os.MkdirAll(filepath.Dir(cfg.IndexPath), 0o700); err != nil {
		return nil, err
	}
	db, err := open(cfg.IndexPath)
	if err != nil {
		if qerr := quarantine(cfg.IndexPath); qerr != nil {
			return nil, err
		}
		db, err = open(cfg.IndexPath)
		if err != nil {
			return nil, err
		}
	}
	return &Index{cfg: cfg, db: db}, nil
}

func open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA busy_timeout=5000`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func quarantine(path string) error {
	dst := fmt.Sprintf("%s.corrupt.%d", path, time.Now().UnixNano())
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Rename(path+suffix, dst+suffix)
	}
	return nil
}

// Close closes the index.
func (x *Index) Close() error {
	if x == nil || x.db == nil {
		return nil
	}
	return x.db.Close()
}

// Count returns the number of indexed sessions.
func (x *Index) Count(ctx context.Context) (int, error) {
	var n int
	if err := x.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_docs`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// Search returns sessions matching q, best first.
func (x *Index) Search(ctx context.Context, q wfcore.SessionQuery) ([]wfcore.SessionHit, error) {
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return nil, &wfcore.WFError{Code: wfcore.WF4410, Op: "empty_query", Msg: "session search needs a query"}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = x.cfg.LimitDefault
	}
	if limit > x.cfg.LimitMax {
		limit = x.cfg.LimitMax
	}
	if q.Offset < 0 {
		q.Offset = 0
	}

	if isSessionIDQuery(text) {
		return x.searchID(ctx, text, q, limit)
	}
	hits, err := x.searchFTS(ctx, ftsQuery(text, "AND"), q, limit)
	if err != nil || len(hits) == 0 {
		if alt, aerr := x.searchFTS(ctx, ftsQuery(text, "OR"), q, limit); aerr == nil && len(alt) > 0 {
			return alt, nil
		}
	}
	if len(hits) > 0 || !hasNonASCII(text) {
		return hits, err
	}
	// unicode61 does not split CJK runs: fall back to a substring scan.
	return x.searchLike(ctx, text, q, limit)
}

func (x *Index) searchID(ctx context.Context, id string, q wfcore.SessionQuery, limit int) ([]wfcore.SessionHit, error) {
	query := `SELECT session_id,cwd,title,content,updated_at,0 FROM session_docs
	          WHERE instr(lower(session_id), lower(?)) > 0`
	args := []any{id}
	if q.Cwd != nil {
		query += ` AND cwd = ?`
		args = append(args, *q.Cwd)
	}
	query += ` ORDER BY updated_at DESC, session_id ASC LIMIT ? OFFSET ?`
	args = append(args, limit, q.Offset)
	return x.scanHits(ctx, query, args...)
}

func (x *Index) searchFTS(ctx context.Context, match string, q wfcore.SessionQuery, limit int) ([]wfcore.SessionHit, error) {
	query := `SELECT d.session_id,d.cwd,d.title,d.content,d.updated_at,bm25(session_docs_fts,?,1.0)
	          FROM session_docs_fts f JOIN session_docs d ON d.rowid = f.rowid
	          WHERE session_docs_fts MATCH ?`
	args := []any{x.cfg.TitleWeight, match}
	if q.Cwd != nil {
		query += ` AND d.cwd = ?`
		args = append(args, *q.Cwd)
	}
	query += ` ORDER BY bm25(session_docs_fts,?,1.0) ASC, d.updated_at DESC, d.session_id ASC LIMIT ? OFFSET ?`
	args = append(args, x.cfg.TitleWeight, limit, q.Offset)
	return x.scanHits(ctx, query, args...)
}

func (x *Index) searchLike(ctx context.Context, text string, q wfcore.SessionQuery, limit int) ([]wfcore.SessionHit, error) {
	query := `SELECT session_id,cwd,title,content,updated_at,0 FROM session_docs
	          WHERE (title LIKE ? OR content LIKE ?)`
	pat := "%" + text + "%"
	args := []any{pat, pat}
	if q.Cwd != nil {
		query += ` AND cwd = ?`
		args = append(args, *q.Cwd)
	}
	query += ` ORDER BY updated_at DESC, session_id ASC LIMIT ? OFFSET ?`
	args = append(args, limit, q.Offset)
	return x.scanHits(ctx, query, args...)
}

func (x *Index) scanHits(ctx context.Context, query string, args ...any) ([]wfcore.SessionHit, error) {
	rows, err := x.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF4411, Op: "session_search", Msg: err.Error()}
	}
	defer rows.Close()
	var out []wfcore.SessionHit
	for rows.Next() {
		var h wfcore.SessionHit
		var content string
		var rank float64
		if err := rows.Scan(&h.SessionID, &h.Cwd, &h.Title, &content, &h.UpdatedAt, &rank); err != nil {
			return nil, err
		}
		h.Rank = -rank
		h.Snippet = snippet(content, 160)
		out = append(out, h)
	}
	return out, rows.Err()
}

// Reindex rebuilds every session document from the durable databases.
func (x *Index) Reindex(ctx context.Context) (wfcore.SessionReindexReport, error) {
	start := time.Now()
	owner := fmt.Sprintf("%d", os.Getpid())
	if err := x.acquire(ctx, owner); err != nil {
		return wfcore.SessionReindexReport{}, err
	}
	defer x.release(ctx, owner)

	paths, err := filepath.Glob(filepath.Join(x.cfg.SessionsDir, "*.db"))
	if err != nil {
		return wfcore.SessionReindexReport{}, err
	}
	sort.Strings(paths)
	docs := make([]sessionDoc, 0, len(paths))
	for _, p := range paths {
		doc, ok := readSession(p)
		if !ok {
			continue
		}
		docs = append(docs, doc)
	}

	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return wfcore.SessionReindexReport{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM session_docs`); err != nil {
		return wfcore.SessionReindexReport{}, err
	}
	for _, d := range docs {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO session_docs(session_id,cwd,title,content,content_hash,updated_at)
VALUES (?,?,?,?,?,?)`, d.ID, d.Cwd, d.Title, d.Content, d.Hash, d.UpdatedAt); err != nil {
			return wfcore.SessionReindexReport{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return wfcore.SessionReindexReport{}, err
	}
	return wfcore.SessionReindexReport{Sessions: len(docs), Duration: time.Since(start)}, nil
}

type sessionDoc struct {
	ID        string
	Cwd       string
	Title     string
	Content   string
	Hash      string
	UpdatedAt int64
}

// readSession extracts one session's title and user prompts from its durable
// database. It never writes to the session file.
func readSession(path string) (sessionDoc, bool) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return sessionDoc{}, false
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`PRAGMA query_only=ON`); err != nil {
		return sessionDoc{}, false
	}
	doc := sessionDoc{ID: strings.TrimSuffix(filepath.Base(path), ".db")}
	if st, err := os.Stat(path); err == nil {
		doc.UpdatedAt = st.ModTime().Unix()
	}
	if v, ok := readCwd(db); ok {
		doc.Cwd = v
	}

	rows, err := db.Query(`SELECT model FROM wf_entries ORDER BY conv, seq, id`)
	if err != nil {
		return sessionDoc{}, false
	}
	defer rows.Close()
	var prompts []string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return sessionDoc{}, false
		}
		prompts = append(prompts, userTexts(raw)...)
	}
	if err := rows.Err(); err != nil {
		return sessionDoc{}, false
	}
	if len(prompts) == 0 {
		return sessionDoc{}, false
	}
	doc.Title = firstLine(prompts[0], 120)
	doc.Content = truncate(strings.Join(prompts, "\n"), 64<<10)
	doc.Hash = sha256Hex(doc.Title + "\n" + doc.Content)
	return doc, true
}

func readCwd(db *sql.DB) (string, bool) {
	var raw []byte
	if err := db.QueryRow(`SELECT value FROM wf_documents WHERE kind='wf.agent' LIMIT 1`).Scan(&raw); err != nil {
		return "", false
	}
	var st struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &st); err != nil || st.Cwd == "" {
		return "", false
	}
	return st.Cwd, true
}

// userTexts decodes one entry's tagged model array and returns user prompt
// texts. It reuses the durable codec so the index cannot drift from storage.
func userTexts(raw []byte) []string {
	items, err := wfdurable.UnmarshalItems(raw)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		u, ok := it.(message.ItemUser)
		if !ok {
			continue
		}
		for _, c := range u.Content {
			if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
				out = append(out, c.Text)
			}
		}
	}
	return out
}

// ftsQuery turns text into quoted prefix terms joined by op.
func ftsQuery(text, op string) string {
	terms := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	out := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.ReplaceAll(t, `"`, `""`)
		out = append(out, `"`+t+`"*`)
	}
	return strings.Join(out, " "+op+" ")
}

// isSessionIDQuery reports a UUID or a hex prefix of at least 8 characters.
func isSessionIDQuery(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if len(t) < 8 {
		return false
	}
	for _, r := range t {
		if !strings.ContainsRune("0123456789abcdef-", r) {
			return false
		}
	}
	return true
}

func hasNonASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return true
		}
	}
	return false
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return truncate(s, max)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xc0) == 0x80 { // do not split a UTF-8 rune
		cut--
	}
	return s[:cut]
}

func snippet(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, max)
}

func (x *Index) acquire(ctx context.Context, owner string) error {
	now := time.Now().Unix()
	res, err := x.db.ExecContext(ctx, `
INSERT INTO reindex_claim(id,owner,expires) VALUES (1,?,?)
ON CONFLICT(id) DO UPDATE SET owner=excluded.owner, expires=excluded.expires
WHERE reindex_claim.expires < ? OR reindex_claim.owner = ?`, owner, now+300, now, owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return &wfcore.WFError{Code: wfcore.WF4412, Op: "reindex_in_progress",
			Msg: "another process holds the session reindex lease"}
	}
	return nil
}

func (x *Index) release(ctx context.Context, owner string) {
	_, _ = x.db.ExecContext(ctx, `DELETE FROM reindex_claim WHERE id=1 AND owner=?`, owner)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
