package store_test

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/server/store"
)

func openStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "workspace.db")
	s, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, p
}

func TestStoreCapacityEvictsOnlyUnpinnedInTransaction(t *testing.T) {
	s, _ := openStore(t)
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("s%03d", i)
		if _, err := s.RecordActivity([]string{id}, int64(1000+i)); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Members) != 256 {
		t.Fatalf("members = %d, want 256", len(snap.Members))
	}
	// Oldest 44 (s000..s043) evicted.
	present := map[string]bool{}
	for _, m := range snap.Members {
		present[m.SessionID] = true
		if m.Pinned {
			t.Fatal("unexpected pinned member")
		}
	}
	for i := 0; i < 44; i++ {
		if present[fmt.Sprintf("s%03d", i)] {
			t.Fatalf("oldest s%03d was not evicted", i)
		}
	}
	// Pin all 256 then try to insert 257th -> ErrStoreFull, no partial writes.
	for _, m := range snap.Members {
		if err := s.SetPinned(m.SessionID, true); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.RecordActivity([]string{"new-257"}, 999999)
	if !errors.Is(err, store.ErrStoreFull) {
		t.Fatalf("expected ErrStoreFull, got %v", err)
	}
	after, _ := s.Snapshot()
	if len(after.Members) != 256 || presentCount(after.Members, "new-257") != 0 {
		t.Fatalf("pinned members modified on full insert")
	}
}

func presentCount(ms []store.Member, id string) int {
	n := 0
	for _, m := range ms {
		if m.SessionID == id {
			n++
		}
	}
	return n
}

func TestStorePinOrderMidpointAndRebalance(t *testing.T) {
	s, _ := openStore(t)
	ids := []string{"a", "b", "c", "d"}
	for i, id := range ids {
		_, _ = s.RecordActivity([]string{id}, int64(i+1))
		if err := s.SetPinned(id, true); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ {
		if err := s.MovePinOrder("d", "a", "b"); err != nil {
			t.Fatal(err)
		}
		snap, _ := s.Snapshot()
		wantOrder := []string{"a", "d", "b", "c"}
		var lastRank int64 = -1
		var gotOrder []string
		for _, m := range snap.Members {
			if !m.Pinned {
				continue
			}
			gotOrder = append(gotOrder, m.SessionID)
			if m.PinRank <= lastRank {
				t.Fatalf("non-increasing pin_rank: %d <= %d", m.PinRank, lastRank)
			}
			lastRank = m.PinRank
		}
		if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
			t.Fatalf("iter %d order = %v, want %v", i, gotOrder, wantOrder)
		}
		// Move d right after b (nextID empty).
		if err := s.MovePinOrder("d", "b", ""); err != nil {
			t.Fatal(err)
		}
		// Then back between a and b (prevID/nextID form).
		if err := s.MovePinOrder("d", "a", "b"); err != nil {
			t.Fatal(err)
		}
	}
	// Start insertion with prevID="" nextID="a".
	if err := s.MovePinOrder("c", "", "a"); err != nil {
		t.Fatal(err)
	}
	snap, _ := s.Snapshot()
	var order []string
	for _, m := range snap.Members {
		if m.Pinned {
			order = append(order, m.SessionID)
		}
	}
	if order[0] != "c" {
		t.Fatalf("front insertion put %v first, want c", order)
	}
}

func TestStoreRefusesNewerSchemaWithoutTouchingBytes(t *testing.T) {
	s, p := openStore(t)
	_, _ = s.RecordActivity([]string{"a"}, 100)
	_ = s.Close()
	// Bump schema_version to 99 via an independent connection and close cleanly.
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE meta SET value='99' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	sumBefore := sha256.Sum256(before)

	// Open must succeed for read-only but refuse all writes with ErrNewerSchema.
	s2, err := store.Open(p)
	if err != nil {
		t.Fatalf("open for read-only newer schema failed: %v", err)
	}
	defer s2.Close()
	if _, err := s2.Snapshot(); err != nil {
		t.Fatalf("read-only snapshot failed: %v", err)
	}
	if _, err := s2.RecordActivity([]string{"b"}, 200); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("RecordActivity err = %v, want ErrNewerSchema", err)
	}
	if err := s2.SetPinned("a", true); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("SetPinned err = %v", err)
	}
	if err := s2.SetTitleOverride("a", "new"); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("SetTitleOverride err = %v", err)
	}
	after, _ := os.ReadFile(p)
	if sumBefore != sha256.Sum256(after) {
		t.Fatal("newer-schema database bytes changed")
	}
}

func TestStoreRefusesCorruptFileWithoutTruncating(t *testing.T) {
	p := filepath.Join(t.TempDir(), "workspace.db")
	garbage := []byte("NOT A SQLITE DATABASE AT ALL - KEEP ME")
	if err := os.WriteFile(p, garbage, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := store.Open(p)
	if !errors.Is(err, store.ErrUnusable) {
		t.Fatalf("expected ErrUnusable, got %v", err)
	}
	after, rerr := os.ReadFile(p)
	if rerr != nil || !bytes.Equal(after, garbage) {
		t.Fatalf("corrupt file modified: err=%v content=%q", rerr, after)
	}
}

func TestStoreTitleOverridePriority(t *testing.T) {
	s, _ := openStore(t)
	_, _ = s.RecordActivity([]string{"a"}, 100)
	_ = s.SetTitleOverride("a", "My Custom Title")
	snap, _ := s.Snapshot()
	if snap.Members[0].TitleOverride != "My Custom Title" {
		t.Fatal("title override not stored")
	}
	// origin immutable
	_ = s.SetPinned("a", true)
	_, _ = s.RecordActivity([]string{"a"}, 999)
	snap, _ = s.Snapshot()
	if snap.Members[0].Origin != "local" || !snap.Members[0].Pinned {
		t.Fatalf("origin/pin corrupted: %+v", snap.Members[0])
	}
}

func TestStoreSurvivesReopen(t *testing.T) {
	s, p := openStore(t)
	_, _ = s.RecordActivity([]string{"a", "b", "c"}, 1000)
	_ = s.SetPinned("a", true)
	_ = s.SetPinned("b", true)
	_ = s.MovePinOrder("b", "a", "")
	_ = s.SetTitleOverride("a", "Alpha")
	if err := s.SetGrouping("cwd"); err != nil {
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
	if snap.Grouping != "cwd" || len(snap.Members) != 3 {
		t.Fatalf("snapshot lost data: %+v", snap)
	}
	if snap.Members[0].SessionID != "a" || snap.Members[1].SessionID != "b" ||
		snap.Members[0].TitleOverride != "Alpha" {
		t.Fatalf("pin/title order lost: %+v", snap.Members)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("db file perm = %o, want 0600", fi.Mode().Perm())
	}
}
