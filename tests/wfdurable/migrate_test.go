package wfdurable_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// BF-0105-MIGRATE: a v0 database migrates to the current schema without
// touching stored entry bytes; a newer schema is refused.
func TestMigrationChainV0ToV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Commit(sampleCommit(1)); err != nil {
		t.Fatal(err)
	}
	before, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE wf_meta SET value=0 WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	upgraded, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatalf("v0 migration failed: %v", err)
	}
	after, err := upgraded.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != len(before.Entries) {
		t.Fatalf("entries changed: %d -> %d", len(before.Entries), len(after.Entries))
	}
	if string(after.Entries[0].Data) != string(before.Entries[0].Data) {
		t.Fatal("entry payload changed during migration")
	}
	_ = upgraded.Close()

	db, _ = sql.Open("sqlite", path)
	future := wfdurable.SchemaVersion + 1
	if _, err := db.Exec(`UPDATE wf_meta SET value=? WHERE key='schema_version'`, future); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := wfdurable.OpenSQLite(path); wfcore.CodeOf(err) != wfcore.WF7010 {
		t.Fatalf("schema ahead = %v, want WF7010", err)
	}
}
