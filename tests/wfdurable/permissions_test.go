package wfdurable_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Session databases contain prompts, tool outputs, and raw resend snapshots;
// they and their WAL/SHM files must be 0600, including pre-existing 0644 files.
func TestSessionSQLiteFilesAre0600(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "perm.db")

	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Open("perm")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.AppendUser(ctx, wfdurable.RootConversationID, "private prompt")
	_ = mgr.Close()

	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := path + suffix
		if info, err := os.Stat(p); err == nil && info.Mode().Perm() != 0o600 {
			t.Fatalf("fresh %s mode = %o, want 0600", filepath.Base(p), info.Mode().Perm())
		}
	}

	// Simulate an old database created with 0644 and tighten on reopen.
	_ = os.Chmod(path, 0o644)
	mgr2, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr2.Close() }()
	if _, err := mgr2.Open("perm"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("existing 0644 database not tightened to 0600: %v info=%v", err, info)
	}
}
