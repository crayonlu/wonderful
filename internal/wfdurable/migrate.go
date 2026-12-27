package wfdurable

import (
	"database/sql"
	"fmt"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// SchemaVersion is the durable SQLite schema version understood by this binary.
// Version 0 is an unversioned legacy-generation database; any version above
// SchemaVersion is refused with WF7010 rather than modified.
const SchemaVersion = 1

// migration is one ordered, additive upgrade from `from` to `to` (= from+1).
// Steps never rewrite committed rows: entries, documents, submissions and
// commit index rows stay byte-identical across the chain.
type migration struct {
	from, to int
	name     string
	apply    func(*sql.Tx) error
}

// migrations[v] upgrades the store from v to v+1.
var migrations = []migration{
	{from: 0, to: 1, name: "base_schema", apply: applyBaseSchema},
}

var baseSchema = []string{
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

func applyBaseSchema(tx *sql.Tx) error {
	for _, stmt := range baseSchema {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// schemaVersionOf reads the stored schema version. A missing row means legacy v0.
func schemaVersionOf(tx *sql.Tx) (int, error) {
	var v int
	err := tx.QueryRow(`SELECT value FROM wf_meta WHERE key='schema_version'`).Scan(&v)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return v, err
}

// migrateSchema upgrades the database to SchemaVersion in a single transaction.
// Any failure rolls back every step and leaves the stored version unchanged.
func migrateSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return wfStorageErr("migration_begin", err)
	}
	defer func() { _ = tx.Rollback() }()

	// wf_meta is needed to read the version; creating it is additive and a
	// no-op for any versioned (including future-version) database.
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS wf_meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL)`); err != nil {
		return wfStorageErr("migration_bootstrap", err)
	}
	v, err := schemaVersionOf(tx)
	if err != nil {
		return wfStorageErr("migration_version", err)
	}
	if v > SchemaVersion {
		return &wfcore.WFError{Code: wfcore.WF7010, Op: "schema_ahead",
			Msg:  fmt.Sprintf("database schema %d is newer than this binary (%d)", v, SchemaVersion),
			Hint: "open the database with a newer binary; this one will not modify an unknown schema"}
	}
	if v < 0 {
		return &wfcore.WFError{Code: wfcore.WF7003, Op: "schema_invalid",
			Msg: fmt.Sprintf("negative database schema version %d", v)}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS wf_migration (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		return wfStorageErr("migration_bootstrap", err)
	}
	if err := applyMigrationChain(tx, v, SchemaVersion, migrations); err != nil {
		return err
	}
	return tx.Commit()
}

// applyMigrationChain runs the ordered steps from `from` up to `to`, recording
// each applied version in wf_migration and wf_meta inside the caller's tx.
func applyMigrationChain(tx *sql.Tx, from, to int, chain []migration) error {
	if from < 0 || to < from {
		return &wfcore.WFError{Code: wfcore.WF7003, Op: "migration_range",
			Msg: fmt.Sprintf("invalid migration range %d -> %d", from, to)}
	}
	if to-from > MaxMigrations {
		return &wfcore.WFError{Code: wfcore.WF7003, Op: "migration_limit",
			Msg: fmt.Sprintf("migration %d -> %d exceeds MaxMigrations (%d)", from, to, MaxMigrations)}
	}
	for v := from; v < to; v++ {
		idx := v - from
		if idx >= len(chain) || chain[idx].from != v || chain[idx].to != v+1 || chain[idx].apply == nil {
			return &wfcore.WFError{Code: wfcore.WF7003, Op: "migration_missing",
				Msg: fmt.Sprintf("no migration from schema %d", v)}
		}
		step := chain[idx]
		if err := step.apply(tx); err != nil {
			return &wfcore.WFError{Code: wfcore.WF7002, Op: "migration_step",
				Msg: fmt.Sprintf("schema %d -> %d (%s): %v", step.from, step.to, step.name, err)}
		}
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO wf_migration(version, name, applied_at) VALUES(?,?,?)`,
			step.to, step.name, TimeNow().UnixMilli()); err != nil {
			return wfStorageErr("migration_record", err)
		}
		if _, err := tx.Exec(
			`INSERT INTO wf_meta(key,value) VALUES('schema_version',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			step.to); err != nil {
			return wfStorageErr("migration_version", err)
		}
	}
	return nil
}

func wfStorageErr(op string, err error) error {
	return &wfcore.WFError{Code: wfcore.WF7002, Op: op, Msg: err.Error()}
}
