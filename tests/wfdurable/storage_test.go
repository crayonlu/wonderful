package wfdurable_test

import (
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func sampleCommit(seq wfdurable.Seq) *wfdurable.Commit {
	return &wfdurable.Commit{
		Seq: seq,
		Entries: []wfdurable.Entry{{
			ID: wfdurable.EntryID(seq), Conversation: wfdurable.RootConversationID,
			Kind: wfdurable.KindUser, Seq: seq,
		}},
		Documents: []wfdurable.Document{{
			Conversation: wfdurable.RootConversationID, Kind: "wf.todo", Version: 1,
			Value: []byte(`{"items":[]}`),
		}},
	}
}

// The full (non-incremental) SQLite load and single/batch commit paths.
func TestSQLiteStorageLoadCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Commit(sampleCommit(1)); err != nil {
		t.Fatal(err)
	}
	if err := st.CommitBatch([]*wfdurable.Commit{sampleCommit(2), sampleCommit(3)}); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(loaded.Entries))
	}
	if len(loaded.Documents) == 0 {
		t.Fatal("documents were not loaded")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := wfdurable.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	again, err := reopened.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Entries) != 3 {
		t.Fatalf("after reopen entries = %d", len(again.Entries))
	}
}

func TestMemoryStorage(t *testing.T) {
	m := wfdurable.NewMemory()
	if err := m.Commit(sampleCommit(1)); err != nil {
		t.Fatal(err)
	}
	if err := m.CommitBatch([]*wfdurable.Commit{sampleCommit(2)}); err != nil {
		t.Fatal(err)
	}
	if got := len(m.Commits()); got != 2 {
		t.Fatalf("commits = %d", got)
	}
	st, err := m.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Entries) != 2 {
		t.Fatalf("entries = %d", len(st.Entries))
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestManagerDirDetachPin(t *testing.T) {
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	if mgr.Dir() != dir {
		t.Fatalf("Dir = %q", mgr.Dir())
	}
	s, err := mgr.Open("pin-1")
	if err != nil {
		t.Fatal(err)
	}
	mgr.Pin("pin-1", true)
	mgr.Pin("pin-1", false)
	mgr.Detach("pin-1")
	if s == nil {
		t.Fatal("session is nil")
	}
}

func TestCoordinatorStats(t *testing.T) {
	c := wfdurable.NewCoordinator(wfdurable.CoordinatorOptions{})
	stats := c.Stats()
	if stats.Commits != 0 || stats.QueueFull != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}
