package wfsessearch_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfsessearch"
)

func makeSession(t *testing.T, dir, id, cwd string, prompts ...string) {
	t.Helper()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAgent(context.Background(), wfdurable.RootConversationID,
		wfdurable.AgentState{Cwd: cwd, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range prompts {
		if _, err := s.AppendUser(context.Background(), wfdurable.RootConversationID, p); err != nil {
			t.Fatal(err)
		}
	}
}

func openIndex(t *testing.T, sessionsDir string) *wfsessearch.Index {
	t.Helper()
	cfg := wfsessearch.DefaultConfig()
	cfg.SessionsDir = sessionsDir
	cfg.IndexPath = filepath.Join(t.TempDir(), "sessions.sqlite")
	idx, err := wfsessearch.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idx.Close() })
	return idx
}

// AC-1/AC-3: memory and session search rank by bm25; the title weight makes a
// title match outrank a content-only match.
func TestTitleWeightPrefersTitleMatch(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "deploy pipeline")
	makeSession(t, dir, "bbbbbbbb-2222", "/w", "notes", "deploy pipeline")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, _ := idx.Count(context.Background()); n != 2 {
		t.Fatalf("indexed sessions = %d, want 2", n)
	}
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "deploy", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %d, want 2", len(hits))
	}
	if hits[0].SessionID != "aaaaaaaa-1111" {
		t.Fatalf("first hit = %s, want the title match", hits[0].SessionID)
	}
	if hits[0].Rank < hits[1].Rank {
		t.Fatalf("rank not descending: %v < %v", hits[0].Rank, hits[1].Rank)
	}
}

// AC-3: cwd is a filter, not part of the index.
func TestCwdFilters(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/one", "shared keyword")
	makeSession(t, dir, "bbbbbbbb-2222", "/two", "shared keyword")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	cwd := "/two"
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "keyword", Cwd: &cwd})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].SessionID != "bbbbbbbb-2222" {
		t.Fatalf("hits = %+v", hits)
	}
}

// AC-4: a CJK query that FTS5 cannot segment falls back to LIKE.
func TestCJKQueryFallsBackToLike(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "我们讨论数据库迁移")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "数据库"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].SessionID != "aaaaaaaa-1111" {
		t.Fatalf("CJK hits = %+v", hits)
	}
}

// AC-8: a UUID prefix matches the session id as a substring.
func TestSessionIDPrefixMatches(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "12345678-abcd-0000", "/w", "hello")
	makeSession(t, dir, "87654321-abcd-0000", "/w", "hello")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "12345678"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].SessionID != "12345678-abcd-0000" {
		t.Fatalf("id hits = %+v", hits)
	}
}

// AC-2/AC-5: reindex preserves the hit set and ties break by session id after
// the shared updated_at.
func TestReindexEqualsFreshBuildAndTieBreak(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-2222", "/w", "same title")
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "same title")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1_700_000_000, 0)
	for _, id := range []string{"aaaaaaaa-2222", "aaaaaaaa-1111"} {
		if err := os.Chtimes(filepath.Join(dir, id+".db"), when, when); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "same"})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].SessionID != "aaaaaaaa-1111" {
		t.Fatalf("tie order = %+v", first)
	}
	ids := hitIDs(first)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "same"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(second); !equalIDs(ids, got) {
		t.Fatalf("reindex changed the hit set: %v vs %v", ids, got)
	}
}

// AC-6: a corrupt index is quarantined once and rebuilt.
func TestCorruptIndexIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "recoverable")
	cfg := wfsessearch.DefaultConfig()
	cfg.SessionsDir = dir
	cfg.IndexPath = filepath.Join(t.TempDir(), "sessions.sqlite")
	if err := os.WriteFile(cfg.IndexPath, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	idx, err := wfsessearch.Open(cfg)
	if err != nil {
		t.Fatalf("open did not recover: %v", err)
	}
	defer idx.Close()
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "recoverable"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits after rebuild = %d", len(hits))
	}
	if matches, _ := filepath.Glob(cfg.IndexPath + ".corrupt.*"); len(matches) != 1 {
		t.Fatalf("quarantine files = %v", matches)
	}
}

// AC-6: a live lease blocks a second writer.
func TestReindexLeaseBlocksSecondWriter(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "hello")
	cfg := wfsessearch.DefaultConfig()
	cfg.SessionsDir = dir
	cfg.IndexPath = filepath.Join(t.TempDir(), "sessions.sqlite")
	idx, err := wfsessearch.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()

	db, err := sql.Open("sqlite", cfg.IndexPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO reindex_claim(id,owner,expires) VALUES (1,'other',?)`,
		time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	_, err = idx.Reindex(context.Background())
	if wfcore.CodeOf(err) != wfcore.WF4412 {
		t.Fatalf("err = %v, want WF4412", err)
	}
}

func hitIDs(hits []wfcore.SessionHit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.SessionID
	}
	return out
}

func equalIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ac := append([]string(nil), a...)
	bc := append([]string(nil), b...)
	sort.Strings(ac)
	sort.Strings(bc)
	for i := range ac {
		if ac[i] != bc[i] {
			return false
		}
	}
	return true
}

// AC-7: the default index has no vector table.
func TestNoVectorTableByDefault(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "hello")
	cfg := wfsessearch.DefaultConfig()
	cfg.SessionsDir = dir
	cfg.IndexPath = filepath.Join(t.TempDir(), "sessions.sqlite")
	idx, err := wfsessearch.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	db, err := sql.Open("sqlite", cfg.IndexPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%vec%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("vector objects = %d, want 0", n)
	}
}

// Incremental reconcile: an unchanged corpus does no extraction and no writes.
func TestIncrementalReindexSkipsUnchanged(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "first")
	makeSession(t, dir, "bbbbbbbb-2222", "/w", "second")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	report, err := idx.Reindex(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Updated != 0 || report.Unchanged != 2 || report.Indexed != 2 || report.Deleted != 0 {
		t.Fatalf("second reconcile = %+v, want no updates", report)
	}
}

// One appended session updates exactly one row.
func TestIncrementalReindexUpdatesOneSession(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "first")
	makeSession(t, dir, "bbbbbbbb-2222", "/w", "second")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Open("bbbbbbbb-2222")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(context.Background(), wfdurable.RootConversationID, "fresh keyword"); err != nil {
		t.Fatal(err)
	}
	_ = mgr.Close()

	report, err := idx.Reindex(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Updated != 1 || report.Unchanged != 1 || report.Deleted != 0 {
		t.Fatalf("reconcile = %+v, want one update", report)
	}
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "fresh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].SessionID != "bbbbbbbb-2222" {
		t.Fatalf("fresh hits = %+v", hits)
	}
}

// A removed session is dropped from the index.
func TestIncrementalReindexDeletesRemovedSession(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "keep")
	makeSession(t, dir, "bbbbbbbb-2222", "/w", "remove")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "bbbbbbbb-2222.db")); err != nil {
		t.Fatal(err)
	}
	report, err := idx.Reindex(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 1 || report.Indexed != 1 {
		t.Fatalf("reconcile = %+v, want one deletion", report)
	}
	if n, _ := idx.Count(context.Background()); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}

// A full rebuild produces the same hit set as an incremental reconcile.
func TestRebuildMatchesIncremental(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "alpha beta")
	makeSession(t, dir, "bbbbbbbb-2222", "/w", "beta gamma")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(hitIDs(before), hitIDs(after)) {
		t.Fatalf("rebuild changed hits: %v vs %v", hitIDs(before), hitIDs(after))
	}
}

// BF-0204-PUSH: one session can be updated without a full reconcile.
func TestReindexSessionPush(t *testing.T) {
	dir := t.TempDir()
	makeSession(t, dir, "aaaaaaaa-1111", "/w", "first")
	idx := openIndex(t, dir)
	if _, err := idx.Reindex(context.Background()); err != nil {
		t.Fatal(err)
	}
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Open("aaaaaaaa-1111")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(context.Background(), wfdurable.RootConversationID, "pushed keyword"); err != nil {
		t.Fatal(err)
	}
	_ = mgr.Close()

	if err := idx.ReindexSession(context.Background(), "aaaaaaaa-1111"); err != nil {
		t.Fatal(err)
	}
	hits, err := idx.Search(context.Background(), wfcore.SessionQuery{Text: "pushed"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("push did not update the row: %+v", hits)
	}

	if err := os.Remove(filepath.Join(dir, "aaaaaaaa-1111.db")); err != nil {
		t.Fatal(err)
	}
	if err := idx.ReindexSession(context.Background(), "aaaaaaaa-1111"); err != nil {
		t.Fatal(err)
	}
	if hits, _ := idx.Search(context.Background(), wfcore.SessionQuery{Text: "pushed"}); len(hits) != 0 {
		t.Fatalf("removed session still indexed: %+v", hits)
	}
}
