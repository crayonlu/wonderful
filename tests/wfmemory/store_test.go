package wfmemory_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfmemory"
)

func newStore(t *testing.T, mutate func(*wfmemory.Config)) (*wfmemory.Store, wfmemory.Config) {
	t.Helper()
	root := t.TempDir()
	cfg := wfmemory.DefaultConfig()
	cfg.Root = root
	cfg.ProjectDir = filepath.Join(root, "project")
	cfg.SessionID = "s1"
	if mutate != nil {
		mutate(&cfg)
	}
	s, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, cfg
}

func code(err error) wfcore.WFCode { return wfcore.CodeOf(err) }

// AC-6: every escape vector is rejected and nothing is written outside the root.
func TestSafeJoinRejectsTraversalAndSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	cases := []string{
		"../secret", "a/../../secret", "/etc/passwd", "..", ".", "a\x00b", "a%2eb", "link/secret",
	}
	for _, rel := range cases {
		if _, err := wfmemory.SafeJoin(root, rel); code(err) != wfcore.WF4301 {
			t.Fatalf("%q: err = %v, want WF4301", rel, err)
		}
	}
	ok, err := wfmemory.SafeJoin(root, "topics/note.md")
	if err != nil {
		t.Fatalf("valid path rejected: %v", err)
	}
	if !strings.HasPrefix(ok, root) {
		t.Fatalf("joined path %q escaped %q", ok, root)
	}
}

// AC-7: MEMORY.md is truncated by lines first, then by bytes, with a marker.
func TestEntrypointTruncation(t *testing.T) {
	s, cfg := newStore(t, func(c *wfmemory.Config) {
		c.MaxLines = 3
		c.MaxBytes = 25_000
	})
	ctx := context.Background()
	dir := filepath.Join(cfg.Root, "user")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("- [t](topics/t.md) — filler line\n", 10)
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out, truncated, err := s.Entrypoint(ctx, wfmemory.ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || strings.Count(out, "\n") > 3 || !strings.Contains(out, "[truncated:") {
		t.Fatalf("truncated=%v out=%q", truncated, out)
	}

	// Byte budget: a single long line is cut on a boundary.
	s2, cfg2 := newStore(t, func(c *wfmemory.Config) {
		c.MaxLines = 200
		c.MaxBytes = 100
	})
	dir2 := filepath.Join(cfg2.Root, "user")
	if err := os.MkdirAll(dir2, 0o700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 400) + "\n" + strings.Repeat("y", 400) + "\n"
	if err := os.WriteFile(filepath.Join(dir2, "MEMORY.md"), []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	out2, truncated2, err := s2.Entrypoint(ctx, wfmemory.ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated2 || len(out2) > 200 || !strings.Contains(out2, "[truncated:") {
		t.Fatalf("byte truncation failed: truncated=%v len=%d", truncated2, len(out2))
	}
}

// AC-9: a proposal can be decided once.
func TestInboxStateMachine(t *testing.T) {
	s, _ := newStore(t, nil)
	ctx := context.Background()
	id, err := s.Propose(ctx, wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: "the build uses make"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id); code(err) != wfcore.WF4304 {
		t.Fatalf("second accept: %v, want WF4304", err)
	}
	id2, _ := s.Propose(ctx, wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: "another fact"})
	if err := s.Reject(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id2); code(err) != wfcore.WF4304 {
		t.Fatalf("accept after reject: %v, want WF4304", err)
	}
	if err := s.Accept(ctx, "p-missing"); code(err) != wfcore.WF4303 {
		t.Fatalf("unknown id: %v, want WF4303", err)
	}
}

// Remember is exact and visible in the entrypoint.
func TestRememberThenViewExact(t *testing.T) {
	s, cfg := newStore(t, nil)
	ctx := context.Background()
	text := "The deploy pipeline uses `make release`\nand signs with cosign."
	rel, err := s.Remember(ctx, wfmemory.ScopeUser, text)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.View(ctx, wfmemory.ScopeUser, rel, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, text) {
		t.Fatalf("view lost the text:\n%s", got)
	}
	index, err := s.View(ctx, wfmemory.ScopeUser, "MEMORY.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(index, "topics/") {
		t.Fatalf("index has no link: %s", index)
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "user", rel)); err != nil {
		t.Fatalf("topic file: %v", err)
	}
	// Dedup: the same text is not written twice.
	again, err := s.Remember(ctx, wfmemory.ScopeUser, text)
	if err != nil {
		t.Fatal(err)
	}
	if again != rel {
		t.Fatalf("dedup returned %q, want %q", again, rel)
	}
}

func sha(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(b)
}

// AC-1: a model proposal never touches the truth.
func TestProposeDoesNotTouchTruth(t *testing.T) {
	s, cfg := newStore(t, nil)
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "existing fact"); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(cfg.Root, "user", "MEMORY.md")
	before := sha(t, indexPath)
	beforeInbox := len(readInbox(t, s))

	if _, err := s.Propose(ctx, wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: "model guess"}); err != nil {
		t.Fatal(err)
	}
	if after := sha(t, indexPath); after != before {
		t.Fatal("proposal modified MEMORY.md")
	}
	if got := len(readInbox(t, s)); got != beforeInbox+1 {
		t.Fatalf("inbox = %d, want %d", got, beforeInbox+1)
	}
}

// The memory tool always proposes, even when it is the only caller.
func TestMemoryToolLandsInInbox(t *testing.T) {
	s, cfg := newStore(t, nil)
	ctx := context.Background()
	tool := wfmemory.Tool{S: s}
	res, err := tool.Invoke(ctx, []byte(`{"action":"add","text":"the API key rotates monthly","reason":"ops"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool failed: %s", res.Content)
	}
	if !strings.Contains(res.Content, "proposal") {
		t.Fatalf("tool output = %q", res.Content)
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "user", "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("tool wrote the truth")
	}
	if len(readInbox(t, s)) != 1 {
		t.Fatal("tool did not record a proposal")
	}
}

func readInbox(t *testing.T, s *wfmemory.Store) []wfmemory.Proposal {
	t.Helper()
	list, err := s.ListInbox(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// AC-2: accept merges into the truth and is searchable immediately.
func TestAcceptMergesAndIsSearchable(t *testing.T) {
	s, cfg := newStore(t, nil)
	ctx := context.Background()
	id, err := s.Propose(ctx, wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: "zebra crossing uses stripes"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id); err != nil {
		t.Fatal(err)
	}
	index, _ := os.ReadFile(filepath.Join(cfg.Root, "user", "MEMORY.md"))
	if !strings.Contains(string(index), "topics/") {
		t.Fatalf("MEMORY.md not merged: %s", index)
	}
	hits, err := s.Search(ctx, "zebra", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("accepted entry is not searchable")
	}

	// Reject leaves the truth alone.
	before := sha(t, filepath.Join(cfg.Root, "user", "MEMORY.md"))
	id2, _ := s.Propose(ctx, wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: "rejected fact"})
	if err := s.Reject(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if after := sha(t, filepath.Join(cfg.Root, "user", "MEMORY.md")); after != before {
		t.Fatal("reject modified the truth")
	}
}

// AC-3: session scopes do not leak into other sessions.
func TestSessionScopeIsolation(t *testing.T) {
	root := t.TempDir()
	open := func(sid string) *wfmemory.Store {
		cfg := wfmemory.DefaultConfig()
		cfg.Root = root
		cfg.SessionID = sid
		s, err := wfmemory.Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	a, b := open("session-a"), open("session-b")
	ctx := context.Background()
	if _, err := a.Remember(ctx, wfmemory.ScopeSession, "session a secret token"); err != nil {
		t.Fatal(err)
	}
	scope := wfmemory.ScopeSession
	if hits, err := b.Search(ctx, "secret", &scope, 10); err != nil || len(hits) != 0 {
		t.Fatalf("session b saw session a: %v %v", hits, err)
	}
	if hits, err := b.Search(ctx, "secret", nil, 10); err != nil || len(hits) != 0 {
		t.Fatalf("unscoped search leaked: %v %v", hits, err)
	}
	if hits, err := a.Search(ctx, "secret", &scope, 10); err != nil || len(hits) == 0 {
		t.Fatalf("session a lost its own entry: %v %v", hits, err)
	}
}

// AC-5: deleting the index and reindexing restores the same hits.
func TestReindexRestoresHits(t *testing.T) {
	root := t.TempDir()
	cfg := wfmemory.DefaultConfig()
	cfg.Root = root
	s, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "quokka appears in western australia"); err != nil {
		t.Fatal(err)
	}
	before, err := s.Search(ctx, "quokka", nil, 10)
	if err != nil || len(before) == 0 {
		t.Fatalf("initial search: %v %v", before, err)
	}
	s.Close()
	if err := os.Remove(filepath.Join(root, "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	s2, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	rep, err := s2.Reindex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Entries == 0 {
		t.Fatal("reindex saw no entries")
	}
	after, err := s2.Search(ctx, "quokka", nil, 10)
	if err != nil || len(after) != len(before) {
		t.Fatalf("hits after reindex = %d, want %d (%v)", len(after), len(before), err)
	}
}

// AC-8: every truth write leaves an audit row with hashes.
func TestAuditEvents(t *testing.T) {
	s, _ := newStore(t, nil)
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "audit me"); err != nil {
		t.Fatal(err)
	}
	evs, err := s.Events(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		t.Fatal("no audit events")
	}
	e := evs[0]
	if e.Actor != wfmemory.ActorUser || e.Op != wfmemory.ActionAdd || e.Path == "" || e.AfterSHA == "" {
		t.Fatalf("event = %+v", e)
	}
}

// A truncated inbox line is ignored instead of breaking the store.
func TestTruncatedInboxLineIgnored(t *testing.T) {
	s, cfg := newStore(t, nil)
	ctx := context.Background()
	if _, err := s.Propose(ctx, wfmemory.Proposal{Scope: wfmemory.ScopeUser, Action: wfmemory.ActionAdd, Text: "first"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.Root, "user", "inbox.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"id":"p-broken","action":"ad`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	list, err := s.ListInbox(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("inbox = %d, want 1 (bad line skipped)", len(list))
	}
}

// A corrupt index is quarantined and rebuilt from Markdown.
func TestCorruptIndexIsRebuilt(t *testing.T) {
	root := t.TempDir()
	cfg := wfmemory.DefaultConfig()
	cfg.Root = root
	s, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "wombat fact"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.WriteFile(filepath.Join(root, "index.sqlite"), []byte("not a database at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	s2, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatalf("open with corrupt index: %v", err)
	}
	defer s2.Close()
	if _, err := s2.Reindex(ctx); err != nil {
		t.Fatal(err)
	}
	hits, err := s2.Search(ctx, "wombat", nil, 10)
	if err != nil || len(hits) == 0 {
		t.Fatalf("hits after rebuild = %d (%v)", len(hits), err)
	}
}

// AC-4 (0204): a CJK query that unicode61 cannot segment falls back to LIKE.
func TestCJKSearchFallsBackToLike(t *testing.T) {
	s, _ := newStore(t, nil)
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "我们使用 PostgreSQL 数据库迁移"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "数据库", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("CJK query returned no hits")
	}
	if !strings.Contains(hits[0].Body, "数据库") {
		t.Fatalf("hit body = %q", hits[0].Body)
	}
}

// AC-1 (0204): bm25 ranks the document with more matches first.
func TestMemoryRankPrefersMoreMatches(t *testing.T) {
	s, _ := newStore(t, nil)
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "deploy deploy pipeline"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "deploy notes"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "deploy", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) < 2 {
		t.Fatalf("hits = %d, want 2", len(hits))
	}
	if hits[0].Rank < hits[1].Rank {
		t.Fatalf("rank order = %d then %d, want descending", hits[0].Rank, hits[1].Rank)
	}
}
