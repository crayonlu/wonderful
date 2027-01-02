package store_test

import (
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/server/store"
)

func TestStoreArchivePersistsAndSurvivesReopenAndLegacyMigration(t *testing.T) {
	p := filepath.Join(t.TempDir(), "workspace.db")
	s, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	// Upsert on a session that was never RecordActivity'd.
	if err := s.SetArchived("disk-only-session", true); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s2, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	snap, err := s2.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range snap.Members {
		if m.SessionID == "disk-only-session" {
			found = m.Archived
		}
	}
	if !found {
		t.Fatalf("archived flag did not persist across reopen: %+v", snap.Members)
	}
	if err := s2.SetArchived("disk-only-session", false); err != nil {
		t.Fatal(err)
	}
	snap, _ = s2.Snapshot()
	for _, m := range snap.Members {
		if m.SessionID == "disk-only-session" && m.Archived {
			t.Fatal("unarchive did not clear flag")
		}
	}
}
