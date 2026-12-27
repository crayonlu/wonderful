package tokens

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/crayonlu/wonderful/internal/wfdb"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// CostSource says where a call's cost came from.
type CostSource string

const (
	CostSourceProvider CostSource = "provider"
	CostSourceCatalog  CostSource = "catalog"
	CostSourceMissing  CostSource = "missing"
)

// Usage is the authoritative account of one call or one aggregate. Prompt is
// the full prompt including cache reads, and CacheRead is a subset of it; they
// are never subtracted (grok conversation.rs invariant).
type Usage struct {
	Prompt     uint64
	Completion uint64
	CacheRead  uint64
	CacheWrite uint64
	Reasoning  uint64
	CostMicros *uint64
	CostSource CostSource
}

func (u *Usage) add(v Usage) {
	u.Prompt += v.Prompt
	u.Completion += v.Completion
	u.CacheRead += v.CacheRead
	u.CacheWrite += v.CacheWrite
	u.Reasoning += v.Reasoning
	switch {
	case v.CostMicros == nil:
		if u.CostMicros == nil {
			u.CostSource = CostSourceMissing
		}
	case u.CostMicros == nil:
		c := *v.CostMicros
		u.CostMicros = &c
		u.CostSource = v.CostSource
	default:
		*u.CostMicros += *v.CostMicros
	}
}

// DailyRow is one (day, model) account row.
type DailyRow struct {
	Day              string `json:"day"`
	Model            string `json:"model"`
	MainInput        uint64 `json:"main_input"`
	MainOutput       uint64 `json:"main_output"`
	CacheRead        uint64 `json:"cache_read"`
	CacheWrite       uint64 `json:"cache_write"`
	Reasoning        uint64 `json:"reasoning"`
	SideInput        uint64 `json:"side_input"`
	SideOutput       uint64 `json:"side_output"`
	Calls            uint64 `json:"calls"`
	CostMicros       uint64 `json:"cost_micros"`
	CostMissingCalls uint64 `json:"cost_missing_calls"`
}

// Partial reports whether the row undercounts cost.
func (r DailyRow) Partial() bool { return r.CostMissingCalls > 0 }

// CacheRow is one (day, model) cache account row.
type CacheRow struct {
	Day          string `json:"day"`
	Model        string `json:"model"`
	Calls        uint64 `json:"calls"`
	PromptTokens uint64 `json:"prompt_tokens"`
	CachedTokens uint64 `json:"cached_tokens"`
	Misses       uint64 `json:"misses"`
	MissedTokens uint64 `json:"missed_tokens"`
	Cold         uint64 `json:"cold"`
	Prefix       uint64 `json:"prefix_changed"`
	Compaction   uint64 `json:"compaction"`
	ModelSwitch  uint64 `json:"model_switch"`
	Idle         uint64 `json:"idle"`
}

// Ledger is the persistent usage account at ~/.wonderful/usage.sqlite.
type Ledger struct {
	db   *sql.DB
	path string
}

const ledgerSchema = `
CREATE TABLE IF NOT EXISTS usage_daily (
  day TEXT NOT NULL,
  model TEXT NOT NULL,
  main_input INTEGER NOT NULL DEFAULT 0,
  main_output INTEGER NOT NULL DEFAULT 0,
  cache_read INTEGER NOT NULL DEFAULT 0,
  cache_write INTEGER NOT NULL DEFAULT 0,
  reasoning INTEGER NOT NULL DEFAULT 0,
  side_input INTEGER NOT NULL DEFAULT 0,
  side_output INTEGER NOT NULL DEFAULT 0,
  calls INTEGER NOT NULL DEFAULT 0,
  cost_micros INTEGER NOT NULL DEFAULT 0,
  cost_missing_calls INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, model)
);
CREATE TABLE IF NOT EXISTS cache_daily (
  day TEXT NOT NULL,
  model TEXT NOT NULL,
  calls INTEGER NOT NULL DEFAULT 0,
  prompt_tokens INTEGER NOT NULL DEFAULT 0,
  cached_tokens INTEGER NOT NULL DEFAULT 0,
  misses INTEGER NOT NULL DEFAULT 0,
  missed_tokens INTEGER NOT NULL DEFAULT 0,
  cold INTEGER NOT NULL DEFAULT 0,
  prefix_changed INTEGER NOT NULL DEFAULT 0,
  compaction INTEGER NOT NULL DEFAULT 0,
  model_switch INTEGER NOT NULL DEFAULT 0,
  idle INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, model)
);
`

// OpenLedger opens or creates the usage ledger. Every failure is WF4112 so a
// caller can never mistake "unreadable" for "zero usage".
func OpenLedger(path string) (*Ledger, error) {
	if path == "" || path == "none" {
		return nil, nil
	}
	path = expandHome(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, ledgerErr(path, err)
	}
	wfdb.Secure(path)
	// busy_timeout must be set at DSN/open time BEFORE journal_mode=WAL, which
	// itself acquires an exclusive lock during concurrent session startup.
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, ledgerErr(path, err)
	}
	db.SetMaxOpenConns(1)
	// Concurrent session startups open the same ledger file; SQLite may report
	// SQLITE_BUSY for the WAL/DDL statements before the busy handler applies on
	// every driver version, so retry those statements explicitly.
	execRetry := func(stmt string) error {
		deadline := time.Now().Add(30 * time.Second)
		for {
			_, err := db.Exec(stmt)
			if err == nil {
				return nil
			}
			if !strings.Contains(err.Error(), "SQLITE_BUSY") && !strings.Contains(err.Error(), "database is locked") {
				return err
			}
			if time.Now().After(deadline) {
				return err
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	for _, pragma := range []string{
		`PRAGMA busy_timeout=10000`,
		`PRAGMA synchronous=NORMAL`,
	} {
		if err := execRetry(pragma); err != nil {
			_ = db.Close()
			return nil, ledgerErr(path, err)
		}
	}
	if err := execRetry(ledgerSchema); err != nil {
		_ = db.Close()
		return nil, ledgerErr(path, err)
	}
	return &Ledger{db: db, path: path}, nil
}

func ledgerErr(path string, err error) error {
	return &wfcore.WFError{Code: wfcore.WF4112, Op: "usage_ledger",
		Msg:  fmt.Sprintf("usage ledger %s is unavailable: %v", path, err),
		Hint: "fix the file permissions or set context.tokens.ledger to a writable path"}
}

// Path returns the ledger file path.
func (l *Ledger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Close closes the database.
func (l *Ledger) Close() error {
	if l == nil {
		return nil
	}
	return l.db.Close()
}

// Record adds one call to the (day, model) rows in a single transaction.
func (l *Ledger) Record(ctx context.Context, day, model string, u Usage, main bool, side string, miss *Miss) error {
	if l == nil {
		return nil
	}
	if model == "" {
		model = "unknown"
	}
	var cost int64
	missing := 0
	if u.CostMicros == nil {
		missing = 1
	} else {
		cost = int64(*u.CostMicros)
	}
	mainInput, mainOutput := uint64(0), uint64(0)
	sideInput, sideOutput := uint64(0), uint64(0)
	if main {
		mainInput, mainOutput = u.Prompt, u.Completion
	} else {
		sideInput, sideOutput = u.Prompt, u.Completion
	}
	_ = side

	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return ledgerErr(l.path, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO usage_daily (day, model, main_input, main_output, cache_read, cache_write, reasoning,
  side_input, side_output, calls, cost_micros, cost_missing_calls)
VALUES (?,?,?,?,?,?,?,?,?,1,?,?)
ON CONFLICT(day, model) DO UPDATE SET
  main_input = main_input + excluded.main_input,
  main_output = main_output + excluded.main_output,
  cache_read = cache_read + excluded.cache_read,
  cache_write = cache_write + excluded.cache_write,
  reasoning = reasoning + excluded.reasoning,
  side_input = side_input + excluded.side_input,
  side_output = side_output + excluded.side_output,
  calls = calls + 1,
  cost_micros = cost_micros + excluded.cost_micros,
  cost_missing_calls = cost_missing_calls + excluded.cost_missing_calls`,
		day, model, mainInput, mainOutput, u.CacheRead, u.CacheWrite, u.Reasoning,
		sideInput, sideOutput, cost, missing); err != nil {
		return ledgerErr(l.path, err)
	}

	misses, missedTokens := 0, uint64(0)
	cols := [5]int{}
	if miss != nil {
		misses, missedTokens = 1, miss.Tokens
		switch miss.Kind {
		case MissColdStart:
			cols[0] = 1
		case MissPrefixChanged:
			cols[1] = 1
		case MissCompaction:
			cols[2] = 1
		case MissModelSwitch:
			cols[3] = 1
		case MissIdle:
			cols[4] = 1
		}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO cache_daily (day, model, calls, prompt_tokens, cached_tokens, misses, missed_tokens,
  cold, prefix_changed, compaction, model_switch, idle)
VALUES (?,?,1,?,?,?,?,?,?,?,?,?)
ON CONFLICT(day, model) DO UPDATE SET
  calls = calls + 1,
  prompt_tokens = prompt_tokens + excluded.prompt_tokens,
  cached_tokens = cached_tokens + excluded.cached_tokens,
  misses = misses + excluded.misses,
  missed_tokens = missed_tokens + excluded.missed_tokens,
  cold = cold + excluded.cold,
  prefix_changed = prefix_changed + excluded.prefix_changed,
  compaction = compaction + excluded.compaction,
  model_switch = model_switch + excluded.model_switch,
  idle = idle + excluded.idle`,
		day, model, u.Prompt, u.CacheRead, misses, missedTokens,
		cols[0], cols[1], cols[2], cols[3], cols[4]); err != nil {
		return ledgerErr(l.path, err)
	}
	if err := tx.Commit(); err != nil {
		return ledgerErr(l.path, err)
	}
	return nil
}

// Daily returns every model row for one day, ordered by model.
func (l *Ledger) Daily(ctx context.Context, day string) ([]DailyRow, error) {
	if l == nil {
		return nil, nil
	}
	rows, err := l.db.QueryContext(ctx, `
SELECT day, model, main_input, main_output, cache_read, cache_write, reasoning,
       side_input, side_output, calls, cost_micros, cost_missing_calls
FROM usage_daily WHERE day = ? ORDER BY model`, day)
	if err != nil {
		return nil, ledgerErr(l.path, err)
	}
	defer rows.Close()
	var out []DailyRow
	for rows.Next() {
		var r DailyRow
		if err := rows.Scan(&r.Day, &r.Model, &r.MainInput, &r.MainOutput, &r.CacheRead,
			&r.CacheWrite, &r.Reasoning, &r.SideInput, &r.SideOutput, &r.Calls,
			&r.CostMicros, &r.CostMissingCalls); err != nil {
			return nil, ledgerErr(l.path, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, ledgerErr(l.path, err)
	}
	return out, nil
}

// Cache returns every cache row for one day, ordered by model.
func (l *Ledger) Cache(ctx context.Context, day string) ([]CacheRow, error) {
	if l == nil {
		return nil, nil
	}
	rows, err := l.db.QueryContext(ctx, `
SELECT day, model, calls, prompt_tokens, cached_tokens, misses, missed_tokens,
       cold, prefix_changed, compaction, model_switch, idle
FROM cache_daily WHERE day = ? ORDER BY model`, day)
	if err != nil {
		return nil, ledgerErr(l.path, err)
	}
	defer rows.Close()
	var out []CacheRow
	for rows.Next() {
		var r CacheRow
		if err := rows.Scan(&r.Day, &r.Model, &r.Calls, &r.PromptTokens, &r.CachedTokens,
			&r.Misses, &r.MissedTokens, &r.Cold, &r.Prefix, &r.Compaction,
			&r.ModelSwitch, &r.Idle); err != nil {
			return nil, ledgerErr(l.path, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, ledgerErr(l.path, err)
	}
	return out, nil
}

// DayKey formats a time as the ledger's local day.
func DayKey(t time.Time) string { return t.Format("2006-01-02") }
