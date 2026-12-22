package wfdurable_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func fill(t *testing.T, s *wfdurable.Session, n int) {
	t.Helper()
	conv := wfdurable.RootConversationID
	for i := 0; i < n; i++ {
		mustCommit(t, s, func(tx *wfdurable.Tx) error {
			tx.Append(conv, wfdurable.KindUser, 1, userEntry(string(rune('a'+i%26))), nil)
			return nil
		})
	}
}

func TestIncrementalLoadKeepsContextExactWithReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	fill(t, s, 50)
	mustCommit(t, s, func(tx *wfdurable.Tx) error {
		tx.Append(wfdurable.RootConversationID, wfdurable.KindReset, 1, nil, nil)
		return nil
	})
	fill(t, s, 550)
	want := ctxJSON(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2, err := wfdurable.Open(st2)
	if err != nil {
		t.Fatal(err)
	}
	if got := ctxJSON(t, s2); got != want {
		t.Fatalf("context drift after incremental load:\n got %s\nwant %s", got, want)
	}
	entries := s2.Entries(wfdurable.RootConversationID)
	if len(entries) > 600 {
		t.Fatalf("loaded %d entries, expected a tail", len(entries))
	}
	if entries[0].Kind != wfdurable.KindReset {
		t.Fatalf("first loaded entry = %s, want reset floor", entries[0].Kind)
	}
	first := entries[0].Seq
	page, err := s2.EntriesPage(wfdurable.RootConversationID, first, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range page {
		if e.Seq >= first {
			t.Fatalf("page returned entry at/after floor: %d", e.Seq)
		}
	}
}

func TestContextPagesWithoutReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	fill(t, s, 600)
	want := ctxJSON(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	s2, err := wfdurable.Open(st2)
	if err != nil {
		t.Fatal(err)
	}
	if got := ctxJSON(t, s2); got != want {
		t.Fatalf("context drift after paging:\n got %s\nwant %s", got, want)
	}
	entries := s2.Entries(wfdurable.RootConversationID)
	if len(entries) != 512 {
		t.Fatalf("tail = %d, want 512", len(entries))
	}
	page, err := s2.EntriesPage(wfdurable.RootConversationID, entries[0].Seq, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 10 {
		t.Fatalf("page = %d, want 10", len(page))
	}
	if page[len(page)-1].Seq >= entries[0].Seq {
		t.Fatal("page did not return older entries")
	}
}

func TestIdleUnloadReopens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	mgr, err := wfdurable.OpenManagerWithOptions(dir, wfdurable.ManagerOptions{
		MaxOpenSessions: 8, Retention: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.OpenDetached("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(context.Background(), wfdurable.RootConversationID, "hello"); err != nil {
		t.Fatal(err)
	}
	mgr.Reap(time.Now().Add(time.Hour))
	if got := mgr.Stats().OpenSessions; got != 0 {
		t.Fatalf("open sessions = %d, want 0 after reap", got)
	}
	s2, err := mgr.Open("a")
	if err != nil {
		t.Fatal(err)
	}
	entries := s2.Entries(wfdurable.RootConversationID)
	if len(entries) != 1 {
		t.Fatalf("reopened entries = %d", len(entries))
	}
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestResidentCapEvictsUnattached(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	mgr, err := wfdurable.OpenManagerWithOptions(dir, wfdurable.ManagerOptions{
		MaxOpenSessions: 2, Retention: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		s, err := mgr.OpenDetached(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AppendUser(context.Background(), wfdurable.RootConversationID, id); err != nil {
			t.Fatal(err)
		}
	}
	if got := mgr.Stats().OpenSessions; got > 2 {
		t.Fatalf("resident = %d, want <= 2", got)
	}
	for _, id := range []string{"a", "b", "c"} {
		s, err := mgr.Open(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(s.Entries(wfdurable.RootConversationID)); got != 1 {
			t.Fatalf("session %s entries = %d", id, got)
		}
	}
	_ = mgr.Close()
}

func TestEntriesPageMemory(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	fill(t, s, 20)
	entries := s.Entries(wfdurable.RootConversationID)
	page, err := s.EntriesPage(wfdurable.RootConversationID, entries[10].Seq, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 5 || page[len(page)-1].Seq >= entries[10].Seq {
		t.Fatalf("page = %+v", page)
	}
	if _, err := json.Marshal(page); err != nil {
		t.Fatal(err)
	}
}

func TestDeferredDocsVisibleBeforeStore(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	seed := wfdurable.AgentState{Model: "m1"}
	if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.agent", 1, seed)
	}); err != nil {
		t.Fatal(err)
	}
	live := map[string]any{"run": "r1"}
	if _, err := s.CommitWith(context.Background(), func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.live", 2, live)
	}, wfdurable.CommitOptions{Persist: wfdurable.PersistDeferred}); err != nil {
		t.Fatal(err)
	}
	d, ok := s.Document(conv, "wf.live")
	if !ok || len(d.Value) == 0 {
		t.Fatal("deferred document not visible")
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Memory storage does not reopen, but the document is applied immediately;
	// verify the pending queue emptied.
	if n := s.TestPendingReqCount(); n != 0 {
		t.Fatalf("unexpected pending %d", n)
	}
}

func TestDeferredWithinMSFlushes(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	if _, err := s.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.agent", 1, map[string]any{"m": "1"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitWith(context.Background(), func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.live", 1, map[string]any{"gen": 1})
	}, wfdurable.CommitOptions{Persist: wfdurable.PersistDeferred, WithinMS: 20}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if _, ok := s.Document(conv, "wf.live"); !ok {
		t.Fatal("deferred document lost")
	}
}

func TestDeferredWithEntriesFallsBackToImmediate(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	if _, err := s.CommitWith(context.Background(), func(tx *wfdurable.Tx) error {
		tx.Append(conv, wfdurable.KindUser, 1, userEntry("deferred-entry"), nil)
		return nil
	}, wfdurable.CommitOptions{Persist: wfdurable.PersistDeferred}); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Entries(conv)); got != 1 {
		t.Fatalf("entries = %d, want 1", got)
	}
}

// Deferred commits apply to updates of an already-published document; Flush
// stores them through the coordinator.
func TestDeferredUpdateFlushStores(t *testing.T) {
	s, err := wfdurable.Open(wfdurable.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.live", 1, map[string]any{"run": "r0"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitWith(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.live", 2, map[string]any{"run": "r1"})
	}, wfdurable.CommitOptions{Persist: wfdurable.PersistDeferred}); err != nil {
		t.Fatal(err)
	}
	d, ok := s.Document(conv, "wf.live")
	if !ok || !strings.Contains(string(d.Value), "r1") {
		t.Fatalf("deferred update not visible: %s", d.Value)
	}
	if err := s.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
