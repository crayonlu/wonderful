package wfdurable

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/crayonlu/wonderful/internal/wfdb"
	"sort"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// SQLiteStorage is the primary durable backend: one database file, WAL, and one
// transaction per commit spanning the commit log and the materialized tables.
type SQLiteStorage struct {
	db *sql.DB
}

const schemaVersion = 1

// migrations[v] upgrades the store from v to v+1. Each step must be
// idempotent only in the sense that it runs once inside a transaction.
var migrations = []func(*sql.Tx) error{
	func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO wf_meta(key,value) VALUES('schema_version',1)`)
		return err
	},
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS wf_meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS wf_commits (seq INTEGER PRIMARY KEY, ts INTEGER NOT NULL, payload BLOB NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS wf_entries (
		id INTEGER PRIMARY KEY, conv INTEGER NOT NULL, kind TEXT NOT NULL,
		gen INTEGER NOT NULL, seq INTEGER NOT NULL, model BLOB, data BLOB, by_task TEXT)`,
	`CREATE INDEX IF NOT EXISTS wf_entries_conv_seq ON wf_entries(conv, seq, id)`,
	`CREATE TABLE IF NOT EXISTS wf_documents (
		conv INTEGER NOT NULL, kind TEXT NOT NULL, version INTEGER NOT NULL,
		value BLOB NOT NULL, updated_seq INTEGER NOT NULL, PRIMARY KEY(conv, kind))`,
	`CREATE TABLE IF NOT EXISTS wf_submissions (
		id INTEGER PRIMARY KEY, conv INTEGER NOT NULL, request_id TEXT, kind TEXT NOT NULL,
		content TEXT NOT NULL, status TEXT NOT NULL, seq INTEGER NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS wf_submissions_request ON wf_submissions(conv, request_id)`,
}

// migrate applies the v->schemaVersion chain in one transaction. Migration
// touches only metadata, so already-stored entries stay byte-identical.
func migrate(db *sql.DB, from int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for v := from; v < schemaVersion; v++ {
		if v < 0 || v >= len(migrations) {
			return &wfcore.WFError{Code: wfcore.WF7001, Op: "migration_missing",
				Msg: fmt.Sprintf("no migration from schema %d", v)}
		}
		if err := migrations[v](tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// OpenSQLite opens (or creates) a session database.
func OpenSQLite(path string) (*SQLiteStorage, error) {
	wfdb.Secure(path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA busy_timeout=5000`,
		`PRAGMA foreign_keys=ON`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, err
		}
	}
	wfdb.SecureSidecars(path)
	for _, stmt := range schema {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, err
		}
	}
	var v int
	err = db.QueryRow(`SELECT value FROM wf_meta WHERE key='schema_version'`).Scan(&v)
	switch {
	case err == sql.ErrNoRows:
		if _, err := db.Exec(`INSERT INTO wf_meta(key,value) VALUES('schema_version',?)`, schemaVersion); err != nil {
			db.Close()
			return nil, err
		}
	case err != nil:
		db.Close()
		return nil, err
	case v > schemaVersion:
		db.Close()
		return nil, &wfcore.WFError{Code: wfcore.WF7001, Op: "schema_ahead",
			Msg: fmt.Sprintf("database schema %d is newer than this binary (%d)", v, schemaVersion)}
	case v < schemaVersion:
		if err := migrate(db, v); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &SQLiteStorage{db: db}, nil
}

func (s *SQLiteStorage) Load() (*State, error) {
	st := &State{Truncated: map[ConversationID]bool{}}
	if err := s.loadMeta(st); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id,conv,kind,gen,seq,model,data,by_task FROM wf_entries ORDER BY seq,id`)
	if err != nil {
		return nil, err
	}
	if st.Entries, err = scanEntries(rows); err != nil {
		return nil, err
	}
	for _, e := range st.Entries {
		if e.ID >= st.NextEntry {
			st.NextEntry = e.ID + 1
		}
	}
	if err := s.loadDocs(st); err != nil {
		return nil, err
	}
	if err := s.loadSubs(st); err != nil {
		return nil, err
	}
	return st, nil
}

// LoadIncremental loads the per-conversation tail, extended back to the newest
// reset so the active context stays exact, plus documents and submissions.
func (s *SQLiteStorage) LoadIncremental(opts LoadOptions) (*State, error) {
	tail := opts.TailPerConv
	if tail <= 0 {
		tail = 512
	}
	st := &State{Truncated: map[ConversationID]bool{}}
	if err := s.loadMeta(st); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id,conv,kind,gen,seq,model,data,by_task FROM (
		SELECT id,conv,kind,gen,seq,model,data,by_task,
		       ROW_NUMBER() OVER (PARTITION BY conv ORDER BY seq DESC) AS rn
		FROM wf_entries) WHERE rn <= ? ORDER BY seq,id`, tail)
	if err != nil {
		return nil, err
	}
	if st.Entries, err = scanEntries(rows); err != nil {
		return nil, err
	}
	// A reset older than the tail extends the loaded range to the reset.
	resets, err := s.db.Query(`SELECT conv, MAX(seq) FROM wf_entries WHERE kind=? GROUP BY conv`, KindReset)
	if err != nil {
		return nil, err
	}
	type floor struct {
		conv ConversationID
		seq  Seq
	}
	var floors []floor
	for resets.Next() {
		var f floor
		if err := resets.Scan(&f.conv, &f.seq); err != nil {
			resets.Close()
			return nil, err
		}
		floors = append(floors, f)
	}
	resets.Close()
	for _, f := range floors {
		first := Seq(0)
		for _, e := range st.Entries {
			if e.Conversation == f.conv && (first == 0 || e.Seq < first) {
				first = e.Seq
			}
		}
		if first != 0 && f.seq < first {
			kept := st.Entries[:0]
			for _, e := range st.Entries {
				if e.Conversation != f.conv {
					kept = append(kept, e)
				}
			}
			st.Entries = kept
			erows, err := s.db.Query(
				`SELECT id,conv,kind,gen,seq,model,data,by_task FROM wf_entries WHERE conv=? AND seq>=? ORDER BY seq,id`,
				f.conv, f.seq)
			if err != nil {
				return nil, err
			}
			extra, err := scanEntries(erows)
			if err != nil {
				return nil, err
			}
			st.Entries = append(st.Entries, extra...)
		}
	}
	sort.Slice(st.Entries, func(i, j int) bool { return st.Entries[i].Seq < st.Entries[j].Seq })
	for _, e := range st.Entries {
		if e.ID >= st.NextEntry {
			st.NextEntry = e.ID + 1
		}
	}

	counts, err := s.db.Query(`SELECT conv, COUNT(*) FROM wf_entries GROUP BY conv`)
	if err != nil {
		return nil, err
	}
	loaded := map[ConversationID]int{}
	for _, e := range st.Entries {
		loaded[e.Conversation]++
	}
	for counts.Next() {
		var conv ConversationID
		var n int
		if err := counts.Scan(&conv, &n); err != nil {
			counts.Close()
			return nil, err
		}
		if loaded[conv] < n {
			st.Truncated[conv] = true
		}
	}
	counts.Close()
	if err := s.loadDocs(st); err != nil {
		return nil, err
	}
	if err := s.loadSubs(st); err != nil {
		return nil, err
	}
	return st, nil
}

func (s *SQLiteStorage) loadMeta(st *State) error {
	var seq int64
	if err := s.queryMeta("seq", &seq); err != nil {
		return err
	}
	st.Seq = Seq(seq)
	return nil
}

func (s *SQLiteStorage) loadDocs(st *State) error {
	rows, err := s.db.Query(`SELECT conv,kind,version,value,updated_seq FROM wf_documents`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.Conversation, &d.Kind, &d.Version, &d.Value, &d.UpdatedSeq); err != nil {
			return err
		}
		st.Documents = append(st.Documents, d)
	}
	return rows.Err()
}

func (s *SQLiteStorage) loadSubs(st *State) error {
	rows, err := s.db.Query(`SELECT id,conv,request_id,kind,content,status,seq FROM wf_submissions ORDER BY seq,id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sub Submission
		var req sql.NullString
		if err := rows.Scan(&sub.ID, &sub.Conversation, &req, &sub.Kind, &sub.Content, &sub.Status, &sub.Seq); err != nil {
			return err
		}
		sub.RequestID = req.String
		st.Submissions = append(st.Submissions, sub)
		if sub.ID >= st.NextSubmission {
			st.NextSubmission = sub.ID + 1
		}
	}
	return rows.Err()
}

func scanEntries(rows *sql.Rows) ([]Entry, error) {
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var model, data []byte
		var byTask sql.NullString
		if err := rows.Scan(&e.ID, &e.Conversation, &e.Kind, &e.Gen, &e.Seq, &model, &data, &byTask); err != nil {
			return nil, err
		}
		m, err := UnmarshalItems(model)
		if err != nil {
			return nil, err
		}
		e.Model = m
		e.Data = data
		e.ByTask = byTask.String
		out = append(out, e)
	}
	return out, rows.Err()
}

// EntriesBefore pages older entries of one conversation, newest first internally
// but returned in Seq order.
func (s *SQLiteStorage) EntriesBefore(conv ConversationID, before Seq, limit int) ([]Entry, error) {
	if limit <= 0 {
		limit = 512
	}
	rows, err := s.db.Query(
		`SELECT id,conv,kind,gen,seq,model,data,by_task FROM wf_entries
		 WHERE conv=? AND seq<? ORDER BY seq DESC LIMIT ?`, conv, before, limit)
	if err != nil {
		return nil, err
	}
	out, err := scanEntries(rows)
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

func (s *SQLiteStorage) queryMeta(key string, dst *int64) error {
	err := s.db.QueryRow(`SELECT value FROM wf_meta WHERE key=?`, key).Scan(dst)
	if err == sql.ErrNoRows {
		*dst = 0
		return nil
	}
	return err
}

// commitIndex is the compact per-commit audit row: record IDs only. The full
// records live in the materialized tables, so a commit does not write them twice.
type commitIndex struct {
	Seq        Seq            `json:"seq"`
	TimeUnixMS int64          `json:"ts"`
	Entries    []EntryID      `json:"e,omitempty"`
	Docs       []documentKey  `json:"d,omitempty"`
	Subs       []SubmissionID `json:"s,omitempty"`
}

type documentKey struct {
	Conversation ConversationID `json:"c"`
	Kind         string         `json:"k"`
}

func (s *SQLiteStorage) Commit(c *Commit) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.applyCommit(tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

// CommitBatch writes several commits in one transaction. Each commit gets a
// savepoint so a future refusal can keep the durable prefix; v1 has no refusal
// that can fire, so this is one transaction per batch.
func (s *SQLiteStorage) CommitBatch(batch []*Commit) error {
	if len(batch) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range batch {
		if _, err := tx.Exec(`SAVEPOINT wf_commit`); err != nil {
			return err
		}
		if err := s.applyCommit(tx, c); err != nil {
			return err
		}
		if _, err := tx.Exec(`RELEASE wf_commit`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteStorage) applyCommit(tx *sql.Tx, c *Commit) error {
	idx := commitIndex{Seq: c.Seq, TimeUnixMS: c.TimeUnixMS}
	for _, e := range c.Entries {
		idx.Entries = append(idx.Entries, e.ID)
	}
	for _, d := range c.Documents {
		idx.Docs = append(idx.Docs, documentKey{d.Conversation, d.Kind})
	}
	for _, sub := range c.Submissions {
		idx.Subs = append(idx.Subs, sub.ID)
	}
	payload, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO wf_commits(seq,ts,payload) VALUES(?,?,?)`, c.Seq, c.TimeUnixMS, payload); err != nil {
		return err
	}
	for _, e := range c.Entries {
		model, err := MarshalItems(e.Model)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT INTO wf_entries(id,conv,kind,gen,seq,model,data,by_task) VALUES(?,?,?,?,?,?,?,?)`,
			e.ID, e.Conversation, e.Kind, e.Gen, e.Seq, model, e.Data, nullString(e.ByTask)); err != nil {
			return err
		}
	}
	for _, d := range c.Documents {
		if _, err := tx.Exec(
			`INSERT INTO wf_documents(conv,kind,version,value,updated_seq) VALUES(?,?,?,?,?)
			 ON CONFLICT(conv,kind) DO UPDATE SET version=excluded.version,value=excluded.value,updated_seq=excluded.updated_seq`,
			d.Conversation, d.Kind, d.Version, d.Value, d.UpdatedSeq); err != nil {
			return err
		}
	}
	for _, sub := range c.Submissions {
		if _, err := tx.Exec(
			`INSERT INTO wf_submissions(id,conv,request_id,kind,content,status,seq) VALUES(?,?,?,?,?,?,?)`,
			sub.ID, sub.Conversation, nullString(sub.RequestID), sub.Kind, sub.Content, sub.Status, sub.Seq); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO wf_meta(key,value) VALUES('seq',?) ON CONFLICT(key) DO UPDATE SET value=MAX(wf_meta.value,excluded.value)`,
		int64(c.Seq)); err != nil {
		return err
	}
	if len(c.Entries) > 0 {
		if _, err := tx.Exec(
			`INSERT INTO wf_meta(key,value) VALUES('next_entry',?) ON CONFLICT(key) DO UPDATE SET value=MAX(wf_meta.value,excluded.value)`,
			int64(nextEntryOf(c))); err != nil {
			return err
		}
	}
	if len(c.Submissions) > 0 {
		if _, err := tx.Exec(
			`INSERT INTO wf_meta(key,value) VALUES('next_submission',?) ON CONFLICT(key) DO UPDATE SET value=MAX(wf_meta.value,excluded.value)`,
			int64(nextSubOf(c))); err != nil {
			return err
		}
	}
	return nil
}

func nextEntryOf(c *Commit) EntryID {
	var max EntryID
	for _, e := range c.Entries {
		if e.ID > max {
			max = e.ID
		}
	}
	return max + 1
}

func nextSubOf(c *Commit) SubmissionID {
	var max SubmissionID
	for _, s := range c.Submissions {
		if s.ID > max {
			max = s.ID
		}
	}
	return max + 1
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *SQLiteStorage) Close() error { return s.db.Close() }
