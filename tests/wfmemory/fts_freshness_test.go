package wfmemory_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfmemory"
)

// After model-proposed add, update, and delete are accepted, FTS search over
// the real SQLite index must reflect only current truth (no stale tokens after
// an update or delete), both in-process and after reopening the store.
func TestMemorySearchReflectsAcceptedUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	cfg := wfmemory.DefaultConfig()
	cfg.Root = t.TempDir()
	s, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	scope := wfmemory.ScopeUser

	id, err := s.Propose(ctx, wfmemory.Proposal{Scope: scope, Action: wfmemory.ActionAdd, Target: "token-policy", Text: "codename ZephyrTokenAlpha applies to builds"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.Search(ctx, "ZephyrTokenAlpha", &scope, 10); err != nil || len(hits) == 0 {
		t.Fatalf("after add search hits=%d err=%v", len(hits), err)
	}

	// Update replaces topic body with a new token.
	id2, err := s.Propose(ctx, wfmemory.Proposal{Scope: scope, Action: wfmemory.ActionUpdate, Target: "token-policy", Text: "codename is now QuasarTokenBeta"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.Search(ctx, "ZephyrTokenAlpha", &scope, 10); len(hits) != 0 {
		t.Fatalf("stale token still searchable after update: %+v", hits)
	}
	if hits, _ := s.Search(ctx, "QuasarTokenBeta", &scope, 10); len(hits) == 0 {
		t.Fatal("updated token not searchable")
	}

	// Delete proposal accepted: topic file is removed, so search must find nothing.
	id3, err := s.Propose(ctx, wfmemory.Proposal{Scope: scope, Action: wfmemory.ActionDelete, Target: "token-policy", Text: "token-policy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(ctx, id3); err != nil {
		t.Fatalf("accept delete proposal failed: %v", err)
	}
	if hits, _ := s.Search(ctx, "QuasarTokenBeta", &scope, 10); len(hits) != 0 {
		t.Fatalf("deleted memory still searchable (stale FTS rows): %+v", hits)
	}

	// Reopen store on disk and confirm FTS index still agrees.
	_ = s.Close()
	s2, err := wfmemory.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if hits, _ := s2.Search(ctx, "QuasarTokenBeta", &scope, 10); len(hits) != 0 {
		t.Fatalf("deleted memory reappeared after reopen: %+v", hits)
	}
}
