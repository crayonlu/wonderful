package wfcredentials_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
)

// A second store opened before the first write must not overwrite the first
// process's credential: the writer reloads the file under the advisory lock.
func TestConcurrentInsertMergesSiblingWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	a, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := a.Insert(ctx, "a/key", "one"); err != nil {
		t.Fatal(err)
	}
	if err := b.Insert(ctx, "b/key", "two"); err != nil {
		t.Fatal(err)
	}
	fresh, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got := map[wfcore.CredentialRef]bool{}
	for _, ref := range fresh.Refs() {
		got[ref] = true
	}
	if !got["a/key"] || !got["b/key"] {
		t.Fatalf("lost a sibling write; refs = %v", fresh.Refs())
	}
}

// An insert blocks while another process holds the credential lock, proving the
// lock is actually acquired on the write path.
func TestInsertWaitsForCrossProcessLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	st, err := wfcredentials.OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- st.Insert(context.Background(), "k", "v") }()
	select {
	case err := <-done:
		t.Fatalf("insert completed while the lock was held (err=%v)", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	_ = lock.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("insert failed after unlock: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("insert did not proceed after the lock was released")
	}
}
