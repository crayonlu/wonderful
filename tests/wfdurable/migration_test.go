package wfdurable_test

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

const (
	qCommits     = `SELECT seq, ts, payload FROM wf_commits ORDER BY seq`
	qEntries     = `SELECT id, conv, kind, gen, seq, model, data, by_task FROM wf_entries ORDER BY seq,id`
	qDocuments   = `SELECT conv, kind, version, value, updated_seq FROM wf_documents ORDER BY conv,kind`
	qSubmissions = `SELECT id, conv, request_id, kind, content, status, seq FROM wf_submissions ORDER BY seq,id`
)

// legacySnapshot captures the raw SQL bytes of every committed record table so
// a migration can be checked for byte-for-byte immutability, not just row counts.
type legacySnapshot struct {
	version     int
	commits     [][]any
	entries     [][]any
	documents   [][]any
	submissions [][]any
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	must(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func rawRows(t *testing.T, db *sql.DB, query string, cols int) [][]any {
	t.Helper()
	rows, err := db.Query(query)
	must(t, err)
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		vals := make([]any, cols)
		ptrs := make([]any, cols)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		must(t, rows.Scan(ptrs...))
		row := make([]any, cols)
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				row[i] = append([]byte(nil), b...)
			} else {
				row[i] = v
			}
		}
		out = append(out, row)
	}
	must(t, rows.Err())
	return out
}

func snapshotLegacy(t *testing.T, path string) legacySnapshot {
	t.Helper()
	db := openRaw(t, path)
	snap := legacySnapshot{
		commits:     rawRows(t, db, qCommits, 3),
		entries:     rawRows(t, db, qEntries, 8),
		documents:   rawRows(t, db, qDocuments, 5),
		submissions: rawRows(t, db, qSubmissions, 7),
	}
	must(t, db.QueryRow(`SELECT value FROM wf_meta WHERE key='schema_version'`).Scan(&snap.version))
	return snap
}

func assertRowsEqual(t *testing.T, what string, before, after [][]any) {
	t.Helper()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("%s changed during migration:\nbefore = %#v\nafter  = %#v", what, before, after)
	}
}

func assertLegacyRowsEqual(t *testing.T, before, after legacySnapshot) {
	t.Helper()
	assertRowsEqual(t, "commits", before.commits, after.commits)
	assertRowsEqual(t, "entries", before.entries, after.entries)
	assertRowsEqual(t, "documents", before.documents, after.documents)
	assertRowsEqual(t, "submissions", before.submissions, after.submissions)
}

func hasColumn(t *testing.T, tx *sql.Tx, table, col string) bool {
	t.Helper()
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		must(t, rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk))
		if name == col {
			return true
		}
	}
	return false
}

func writeSchemaVersion(t *testing.T, path string, v int) {
	t.Helper()
	db := openRaw(t, path)
	if _, err := db.Exec(`UPDATE wf_meta SET value=? WHERE key='schema_version'`, v); err != nil {
		t.Fatal(err)
	}
}

func richCommit(seq wfdurable.Seq) *wfdurable.Commit {
	return &wfdurable.Commit{
		Seq:        seq,
		TimeUnixMS: int64(1000 + seq),
		Entries: []wfdurable.Entry{{
			ID:           wfdurable.EntryID(seq),
			Conversation: wfdurable.RootConversationID,
			Kind:         wfdurable.KindUser,
			Gen:          message.Generation(1),
			Seq:          seq,
			ByTask:       "task-" + fmt.Sprint(seq),
			Data:         []byte(fmt.Sprintf(`{"legacy":"payload-%d"}`, seq)),
			Model: []message.Message{message.ItemUser{
				ID:      message.MessageID(fmt.Sprintf("u-%d", seq)),
				Content: []message.Content{{Type: "text", Text: fmt.Sprintf("legacy-%d", seq)}},
			}},
		}},
		Documents: []wfdurable.Document{{
			Conversation: wfdurable.RootConversationID, Kind: fmt.Sprintf("wf.legacy.%d", seq), Version: uint32(seq),
			Value: []byte(fmt.Sprintf(`{"model":"m-%d","effort":"high"}`, seq)), UpdatedSeq: seq,
		}},
		Submissions: []wfdurable.Submission{{
			ID: wfdurable.SubmissionID(seq), Conversation: wfdurable.RootConversationID,
			RequestID: fmt.Sprintf("req-%d", seq), Kind: "prompt",
			Content: fmt.Sprintf("legacy-%d", seq), Status: wfdurable.StatusDone, Seq: seq,
		}},
	}
}

// AC-0105-09: a legacy v0 database upgrades through the ordered chain to vN
// without mutating any historical committed entry, document, submission or
// commit-index row.
func TestMigrationChainV0ToVNAndLegacyImmutability(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	st, err := wfdurable.OpenSQLite(path)
	must(t, err)
	for seq := wfdurable.Seq(1); seq <= 3; seq++ {
		must(t, st.Commit(richCommit(seq)))
	}
	before, err := st.Load()
	must(t, err)
	must(t, st.Close())
	beforeSnap := snapshotLegacy(t, path)

	// Simulate a legacy-generation file: version 0 and no applied-migration log.
	writeSchemaVersion(t, path, 0)
	raw := openRaw(t, path)
	if _, err := raw.Exec(`DROP TABLE IF EXISTS wf_migration`); err != nil {
		t.Fatal(err)
	}

	upgraded, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatalf("v0 -> vN migration failed: %v", err)
	}
	afterSnap := snapshotLegacy(t, path)
	if afterSnap.version != wfdurable.SchemaVersion {
		t.Fatalf("schema_version = %d, want %d", afterSnap.version, wfdurable.SchemaVersion)
	}
	assertLegacyRowsEqual(t, beforeSnap, afterSnap)

	applied := rawRows(t, raw, `SELECT version, name FROM wf_migration ORDER BY version`, 2)
	if len(applied) != wfdurable.SchemaVersion {
		t.Fatalf("applied migrations = %#v, want %d step(s)", applied, wfdurable.SchemaVersion)
	}
	for i, row := range applied {
		if row[0].(int64) != int64(i+1) {
			t.Fatalf("applied version %d = %v, want %d", i, row[0], i+1)
		}
	}
	after, err := upgraded.Load()
	must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("materialized state changed during migration")
	}
	// New commits after the upgrade must work and leave legacy rows untouched.
	if err := upgraded.Commit(richCommit(4)); err != nil {
		t.Fatalf("commit after migration failed: %v", err)
	}
	must(t, upgraded.Close())
	fullPost := snapshotLegacy(t, path)
	post := fullPost
	post.commits, post.entries = post.commits[:len(beforeSnap.commits)], post.entries[:len(beforeSnap.entries)]
	post.documents, post.submissions = post.documents[:len(beforeSnap.documents)], post.submissions[:len(beforeSnap.submissions)]
	assertLegacyRowsEqual(t, beforeSnap, post)
	if len(fullPost.entries) != len(beforeSnap.entries)+1 {
		t.Fatalf("new commit did not land: %d entries", len(fullPost.entries))
	}

	// An unversioned legacy database (no schema_version row) also starts at v0.
	if _, err := raw.Exec(`DELETE FROM wf_meta WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	unversioned, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatalf("unversioned legacy open failed: %v", err)
	}
	_ = unversioned.Close()
	if got := snapshotLegacy(t, path).version; got != wfdurable.SchemaVersion {
		t.Fatalf("unversioned schema_version = %d, want %d", got, wfdurable.SchemaVersion)
	}
}

// AC-0105-09: a schema newer than this binary is refused with a typed WF7xxx
// error and the database is not modified.
func TestMigrationRejectsFutureVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	st, err := wfdurable.OpenSQLite(path)
	must(t, err)
	must(t, st.Commit(richCommit(1)))
	must(t, st.Close())
	for _, future := range []int{wfdurable.SchemaVersion + 1, 999} {
		writeSchemaVersion(t, path, future)
		before := snapshotLegacy(t, path)
		_, err := wfdurable.OpenSQLite(path)
		var wfErr *wfcore.WFError
		if !errors.As(err, &wfErr) || wfErr.Code != wfcore.WF7010 || wfErr.Op != "schema_ahead" {
			t.Fatalf("future schema %d = %v, want WF7010 schema_ahead", future, err)
		}
		after := snapshotLegacy(t, path)
		if after.version != future {
			t.Fatalf("schema_version rewritten from %d to %d", future, after.version)
		}
		assertLegacyRowsEqual(t, before, after)
	}
}

// AC-0105-09: reopening a current or freshly migrated database never re-runs
// migrations or duplicates applied-version records.
func TestMigrationIsIdempotentAcrossReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "idempotent.db")
	st, err := wfdurable.OpenSQLite(path)
	must(t, err)
	must(t, st.Commit(richCommit(1)))
	must(t, st.Close())
	raw := openRaw(t, path)
	applied := rawRows(t, raw, `SELECT version, name, applied_at FROM wf_migration ORDER BY version`, 3)
	if len(applied) != wfdurable.SchemaVersion {
		t.Fatalf("initial applied = %#v", applied)
	}
	for i := 0; i < 3; i++ {
		s, err := wfdurable.OpenSQLite(path)
		if err != nil {
			t.Fatalf("reopen %d failed: %v", i, err)
		}
		must(t, s.Close())
	}
	if got := rawRows(t, raw, `SELECT version, name, applied_at FROM wf_migration ORDER BY version`, 3); !reflect.DeepEqual(applied, got) {
		t.Fatalf("reopen re-ran migrations: %#v -> %#v", applied, got)
	}

	// Downgrade to v0 and reopen: the chain runs once, never on later reopens.
	writeSchemaVersion(t, path, 0)
	if _, err := raw.Exec(`DELETE FROM wf_migration`); err != nil {
		t.Fatal(err)
	}
	upgraded, err := wfdurable.OpenSQLite(path)
	must(t, err)
	must(t, upgraded.Close())
	once := rawRows(t, raw, `SELECT version, name, applied_at FROM wf_migration ORDER BY version`, 3)
	if len(once) != wfdurable.SchemaVersion {
		t.Fatalf("migrated applied = %#v", once)
	}
	for i := 0; i < 2; i++ {
		s, err := wfdurable.OpenSQLite(path)
		must(t, err)
		must(t, s.Close())
	}
	if got := rawRows(t, raw, `SELECT version, name, applied_at FROM wf_migration ORDER BY version`, 3); !reflect.DeepEqual(once, got) {
		t.Fatalf("post-migration reopen re-ran migrations: %#v -> %#v", once, got)
	}
	if got := snapshotLegacy(t, path).version; got != wfdurable.SchemaVersion {
		t.Fatalf("schema_version = %d, want %d", got, wfdurable.SchemaVersion)
	}
}

// Verify the general v0 -> vN chain mechanic: ordered steps, version tracking,
// idempotent step SQL, and all-or-nothing transactionality.
func TestMigrationChainOrderAndTransactionality(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chain.db")
	st, err := wfdurable.OpenSQLite(path)
	must(t, err)
	must(t, st.Close())
	raw := openRaw(t, path)
	if _, err := raw.Exec(`DELETE FROM wf_migration`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE wf_meta SET value=0 WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}

	var order []int
	steps := []wfdurable.TestMigrationStep{
		{From: 0, To: 1, Name: "probe_table", Apply: func(tx *sql.Tx) error {
			order = append(order, 1)
			_, err := tx.Exec(`CREATE TABLE IF NOT EXISTS wf_chain_probe (id INTEGER PRIMARY KEY, v TEXT)`)
			return err
		}},
		{From: 1, To: 2, Name: "probe_column", Apply: func(tx *sql.Tx) error {
			order = append(order, 2)
			if hasColumn(t, tx, "wf_chain_probe", "note") {
				return nil
			}
			_, err := tx.Exec(`ALTER TABLE wf_chain_probe ADD COLUMN note TEXT NOT NULL DEFAULT ''`)
			return err
		}},
		{From: 2, To: 3, Name: "probe_index", Apply: func(tx *sql.Tx) error {
			order = append(order, 3)
			_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS wf_chain_probe_note ON wf_chain_probe(note)`)
			return err
		}},
	}

	tx, err := raw.Begin()
	must(t, err)
	if err := wfdurable.TestApplyMigrationChain(tx, 0, 3, steps); err != nil {
		t.Fatalf("chain failed: %v", err)
	}
	must(t, tx.Commit())
	if !reflect.DeepEqual(order, []int{1, 2, 3}) {
		t.Fatalf("migration order = %v, want [1 2 3]", order)
	}
	versions := rawRows(t, raw, `SELECT version, name FROM wf_migration ORDER BY version`, 2)
	if len(versions) != 3 {
		t.Fatalf("applied versions = %#v, want 3", versions)
	}
	var v int
	if err := raw.QueryRow(`SELECT value FROM wf_meta WHERE key='schema_version'`).Scan(&v); err != nil || v != 3 {
		t.Fatalf("schema_version = %d (%v), want 3", v, err)
	}

	// A failing step inside a transaction rolls back the whole upgrade.
	bad := []wfdurable.TestMigrationStep{{From: 3, To: 4, Name: "fails", Apply: func(tx *sql.Tx) error {
		return errors.New("injected migration failure")
	}}}
	tx, err = raw.Begin()
	must(t, err)
	if err := wfdurable.TestApplyMigrationChain(tx, 3, 4, bad); wfcore.CodeOf(err) != wfcore.WF7002 {
		t.Fatalf("failing step = %v, want WF7002", err)
	}
	_ = tx.Rollback()
	if got := rawRows(t, raw, `SELECT version, name FROM wf_migration ORDER BY version`, 2); !reflect.DeepEqual(versions, got) {
		t.Fatalf("failed migration persisted: %#v", got)
	}
	// Replaying idempotent steps from v0 on the already-upgraded schema is safe.
	tx, err = raw.Begin()
	must(t, err)
	if err := wfdurable.TestApplyMigrationChain(tx, 0, 3, steps); err != nil {
		t.Fatalf("idempotent replay failed: %v", err)
	}
	_ = tx.Rollback()
	// A gap in the chain is rejected with a typed error.
	gap := []wfdurable.TestMigrationStep{{From: 3, To: 5, Name: "gap"}}
	tx, err = raw.Begin()
	must(t, err)
	if err := wfdurable.TestApplyMigrationChain(tx, 3, 5, gap); wfcore.CodeOf(err) != wfcore.WF7003 {
		t.Fatalf("gap chain = %v, want WF7003", err)
	}
	_ = tx.Rollback()
}
