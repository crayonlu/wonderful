package wftokens_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// AC-6: the daily account accumulates across connections (a new process opens
// the same file) and stays keyed by (day, model).
func TestUsageDailyAccumulatesAcrossProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	ctx := context.Background()
	const day = "2026-12-21"

	l1, err := tokens.OpenLedger(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l1.Record(ctx, day, "model-a", tokens.Usage{Prompt: 100, Completion: 10, CacheRead: 80}, true, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := l1.Record(ctx, day, "model-b", tokens.Usage{Prompt: 5, Completion: 1}, true, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := l1.Close(); err != nil {
		t.Fatal(err)
	}

	// A second "process" opens the same file.
	l2, err := tokens.OpenLedger(path)
	if err != nil {
		t.Fatal(err)
	}
	miss := &tokens.Miss{Kind: tokens.MissIdle, Tokens: 2000}
	if err := l2.Record(ctx, day, "model-a", tokens.Usage{Prompt: 50, Completion: 5, CacheRead: 10}, true, "", miss); err != nil {
		t.Fatal(err)
	}
	rows, err := l2.Daily(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	a, b := rows[0], rows[1]
	if a.Model != "model-a" || a.MainInput != 150 || a.MainOutput != 15 || a.Calls != 2 {
		t.Fatalf("model-a row = %+v", a)
	}
	if b.Model != "model-b" || b.MainInput != 5 || b.Calls != 1 {
		t.Fatalf("model-b row = %+v", b)
	}
	// Cost was never reported, so the row must be partial, never $0.
	if !a.Partial() || a.CostMissingCalls != 2 {
		t.Fatalf("cost partiality = %+v", a)
	}
	cache, err := l2.Cache(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	if len(cache) != 2 {
		t.Fatalf("cache rows = %d", len(cache))
	}
	if cache[0].Model != "model-a" || cache[0].Misses != 1 || cache[0].Idle != 1 || cache[0].MissedTokens != 2000 {
		t.Fatalf("cache row = %+v", cache[0])
	}
	if err := l2.Close(); err != nil {
		t.Fatal(err)
	}
}

// AC-7: an unreadable ledger is WF4112, never an empty (zero) account.
func TestLedgerUnreadableReturnsWF4112(t *testing.T) {
	dir := t.TempDir()
	// Pointing the ledger at a directory makes sqlite fail to open it.
	l, err := tokens.OpenLedger(dir)
	if err == nil {
		if l != nil {
			_ = l.Close()
		}
		t.Fatal("opening a directory as a ledger must fail")
	}
	if got := wfcore.CodeOf(err); got != wfcore.WF4112 {
		t.Fatalf("code = %s, want WF4112 (%v)", got, err)
	}
}

// A disabled ledger is explicit, not an error.
func TestLedgerDisabledIsNil(t *testing.T) {
	l, err := tokens.OpenLedger("none")
	if err == nil && l != nil {
		t.Fatal("path none must disable persistence")
	}
	if err != nil {
		t.Fatalf("disabled ledger returned an error: %v", err)
	}
}
