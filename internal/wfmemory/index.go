package wfmemory

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/crayonlu/wonderful/internal/wfdb"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const schema = `
CREATE TABLE IF NOT EXISTS entries(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  scope TEXT NOT NULL,
  session TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL,
  line INTEGER NOT NULL DEFAULT 0,
  title TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL,
  norm_sha TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(scope, session, path, line)
);
CREATE VIRTUAL TABLE IF NOT EXISTS entries_fts USING fts5(title, body);
CREATE TABLE IF NOT EXISTS memory_events(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts TEXT NOT NULL,
  actor TEXT NOT NULL,
  op TEXT NOT NULL,
  path TEXT NOT NULL,
  before_sha TEXT NOT NULL DEFAULT '',
  after_sha TEXT NOT NULL DEFAULT '',
  session TEXT NOT NULL DEFAULT ''
);
`

// openIndex opens the index, quarantining a corrupt file and rebuilding it.
func openIndex(path string) (*sql.DB, error) {
	wfdb.Secure(path)
	// busy_timeout + WAL let multiple concurrent session runtimes share one
	// project memory index without failing immediately with SQLITE_BUSY (0806).
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		if qerr := quarantine(path); qerr != nil {
			return nil, &wfcore.WFError{Code: wfcore.WF4305, Op: "index_open", Msg: err.Error()}
		}
		db, err = sql.Open("sqlite", dsn)
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(1)
		if _, err := db.Exec(schema); err != nil {
			db.Close()
			return nil, &wfcore.WFError{Code: wfcore.WF4305, Op: "index_rebuild", Msg: err.Error()}
		}
	}
	return db, nil
}

func quarantine(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return os.Rename(path, fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix()))
}

// replaceFile swaps every index row for one Markdown file and returns the new
// entry ids so the caller can (re)embed them when the vector adapter is on.
func (x *index) replaceFile(ctx context.Context, scope Scope, session, path string, entries []Entry) ([]int64, error) {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM entries WHERE scope=? AND session=? AND path=?`, string(scope), session, path)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE rowid=?`, id); err != nil {
			return nil, err
		}
		if x.vec {
			if _, err := tx.ExecContext(ctx, `DELETE FROM entries_vec WHERE entry_id=?`, id); err != nil {
				return nil, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE scope=? AND session=? AND path=?`, string(scope), session, path); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	inserted := make([]int64, 0, len(entries))
	for _, e := range entries {
		norm := e.Norm
		if norm == "" {
			norm = normSHA(e.Body)
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO entries(scope,session,path,line,title,body,norm_sha,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			string(scope), session, path, e.Line, e.Title, e.Body, norm, now)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO entries_fts(rowid,title,body) VALUES(?,?,?)`, id, e.Title, e.Body); err != nil {
			return nil, err
		}
		inserted = append(inserted, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return inserted, nil
}

func (x *index) search(ctx context.Context, q string, scope *Scope, session string, limit int) ([]Hit, error) {
	if strings.TrimSpace(q) == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	query := `SELECT e.scope, e.path, e.line, e.title, e.body, bm25(entries_fts)
	          FROM entries_fts f JOIN entries e ON e.id = f.rowid
	          WHERE entries_fts MATCH ?`
	args := []any{ftsQuery(q)}
	if scope != nil {
		query += ` AND e.scope = ?`
		args = append(args, string(*scope))
	}
	if session != "" {
		query += ` AND (e.session = '' OR e.session = ?)`
		args = append(args, session)
	}
	query += ` ORDER BY bm25(entries_fts) LIMIT ?`
	args = append(args, limit)
	hits, err := x.searchFTS(ctx, query, args)
	if err != nil || len(hits) == 0 {
		if hasNonASCII(q) {
			if like, lerr := x.searchLike(ctx, q, scope, session, limit); lerr == nil && len(like) > 0 {
				return like, nil
			}
		}
	}
	return hits, err
}

func (x *index) searchFTS(ctx context.Context, query string, args []any) ([]Hit, error) {
	rows, err := x.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF4305, Op: "search", Msg: err.Error()}
	}
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		var h Hit
		var rank float64
		if err := rows.Scan(&h.Scope, &h.Path, &h.Line, &h.Title, &h.Body, &rank); err != nil {
			return nil, err
		}
		h.Rank = int(-rank * 1000)
		out = append(out, h)
	}
	return out, rows.Err()
}

// searchLike is the CJK fallback: unicode61 keeps a whole CJK run as one
// token, so a substring query that crosses a run boundary cannot match.
func (x *index) searchLike(ctx context.Context, q string, scope *Scope, session string, limit int) ([]Hit, error) {
	query := `SELECT scope, path, line, title, body, 0 FROM entries
	          WHERE (title LIKE ? OR body LIKE ?)`
	pat := "%" + q + "%"
	args := []any{pat, pat}
	if scope != nil {
		query += ` AND scope = ?`
		args = append(args, string(*scope))
	}
	if session != "" {
		query += ` AND (session = '' OR session = ?)`
		args = append(args, session)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := x.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF4305, Op: "search_like", Msg: err.Error()}
	}
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		var h Hit
		var rank float64
		if err := rows.Scan(&h.Scope, &h.Path, &h.Line, &h.Title, &h.Body, &rank); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func hasNonASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}
	return false
}

// ftsQuery quotes each term so punctuation cannot break the MATCH expression.
func ftsQuery(q string) string {
	terms := strings.Fields(q)
	for i, t := range terms {
		terms[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	return strings.Join(terms, " ")
}

func (x *index) clear(ctx context.Context) error {
	if _, err := x.db.ExecContext(ctx, `DELETE FROM entries_fts`); err != nil {
		return err
	}
	if x.vec {
		if _, err := x.db.ExecContext(ctx, `DELETE FROM entries_vec`); err != nil {
			return err
		}
	}
	_, err := x.db.ExecContext(ctx, `DELETE FROM entries`)
	return err
}

func (x *index) appendEvent(ctx context.Context, ev Event) error {
	_, err := x.db.ExecContext(ctx,
		`INSERT INTO memory_events(ts,actor,op,path,before_sha,after_sha,session) VALUES(?,?,?,?,?,?,?)`,
		ev.TS.UTC().Format(time.RFC3339Nano), string(ev.Actor), string(ev.Op), ev.Path, ev.BeforeSHA, ev.AfterSHA, ev.SessionID)
	return err
}

func (x *index) events(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := x.db.QueryContext(ctx,
		`SELECT id,ts,actor,op,path,before_sha,after_sha,session FROM memory_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var ts string
		if err := rows.Scan(&e.ID, &ts, &e.Actor, &e.Op, &e.Path, &e.BeforeSHA, &e.AfterSHA, &e.SessionID); err != nil {
			return nil, err
		}
		e.TS, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

type index struct {
	db *sql.DB
	// vec is true when the vector adapter created entries_vec (BF-0204-VECTOR).
	vec bool
}
