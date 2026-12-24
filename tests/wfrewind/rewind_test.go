package wfrewind_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrewind"
)

func code(err error) wfcore.WFCode { return wfcore.CodeOf(err) }

func newStore(t *testing.T, workdir string, mutate func(*wfrewind.Config)) (*wfrewind.Store, *wfdurable.Session, wfrewind.Config) {
	t.Helper()
	cfg := wfrewind.DefaultConfig()
	cfg.ShadowDir = t.TempDir()
	if mutate != nil {
		mutate(&cfg)
	}
	st, err := wfrewind.Open(cfg, workdir)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	sess, err := mgr.Open("rw")
	if err != nil {
		t.Fatal(err)
	}
	st.AttachSession(sess, wfdurable.RootConversationID)
	return st, sess, cfg
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

// AC-01: restore(Both) brings files back byte-for-byte and never touches the
// user's .git.
func TestRestoreRoundtripAndGitIsolation(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "alpha")
	write(t, ws, "sub/b.txt", "beta")
	write(t, ws, ".git/HEAD", "ref: refs/heads/main\n")
	before := read(t, ws, ".git/HEAD")

	st, sess, _ := newStore(t, ws, nil)
	id, err := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Checkpoint(context.Background(), uint64(id)); err != nil {
		t.Fatal(err)
	}

	write(t, ws, "a.txt", "changed")
	os.Remove(filepath.Join(ws, "sub/b.txt"))
	write(t, ws, "c.txt", "new")

	if _, err := st.Restore(context.Background(), wfrewind.RestoreRequest{To: uint64(id), Scope: wfrewind.ScopeFiles}); code(err) != wfcore.WF7203 {
		t.Fatalf("dirty worktree restore = %v, want WF7203", err)
	}
	if _, err := st.Restore(context.Background(), wfrewind.RestoreRequest{To: uint64(id), Scope: wfrewind.ScopeBoth, Force: true}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, ws, "a.txt"); got != "alpha" {
		t.Fatalf("a.txt = %q", got)
	}
	if got := read(t, ws, "sub/b.txt"); got != "beta" {
		t.Fatalf("b.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(ws, "c.txt")); !os.IsNotExist(err) {
		t.Fatal("restore kept a file created after the checkpoint")
	}
	if got := read(t, ws, ".git/HEAD"); got != before {
		t.Fatal("restore touched the user .git")
	}
	if entries, _ := os.ReadDir(filepath.Join(ws, ".git")); len(entries) != 1 {
		t.Fatalf(".git grew: %v", entries)
	}
	if !strings.Contains(st.Dir(), "shadow") && st.Dir() == filepath.Join(ws, ".git") {
		t.Fatal("shadow repository lives in the user repo")
	}
}

// AC-02: each irreversible kind yields a structured disclosure.
func TestDisclosureKinds(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "x")
	st, sess, _ := newStore(t, ws, nil)
	id, _ := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "go")
	if _, err := st.Checkpoint(context.Background(), uint64(id)); err != nil {
		t.Fatal(err)
	}
	// Record four side-effecting tool calls after the checkpoint.
	calls := []message.ItemToolCall{
		{ID: "c1", Name: "shell", Arguments: json.RawMessage(`{"command":"ssh host 'git push'"}`)},
		{ID: "c2", Name: "shell", Arguments: json.RawMessage(`{"command":"sleep 100","run_in_background":true}`)},
		{ID: "c3", Name: "spawn_task", Arguments: json.RawMessage(`{"prompt":"x"}`)},
		{ID: "c4", Name: "mcp_github_create_issue", Arguments: json.RawMessage(`{}`)},
	}
	if _, err := sess.Commit(context.Background(), func(tx *wfdurable.Tx) error {
		items := make([]message.Message, 0, len(calls))
		for _, c := range calls {
			items = append(items, c)
		}
		tx.Append(wfdurable.RootConversationID, wfdurable.KindAssistant, 1, items, nil)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	disclosures, err := st.Restore(context.Background(), wfrewind.RestoreRequest{To: uint64(id), Scope: wfrewind.ScopeConversation})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[wfrewind.SideEffectKind]bool{}
	for _, d := range disclosures {
		kinds[d.Kind] = true
		if d.Line != "side effect not reverted" {
			t.Fatalf("line = %q", d.Line)
		}
	}
	for _, want := range []wfrewind.SideEffectKind{
		wfrewind.SideShellRemote, wfrewind.SideBackground, wfrewind.SideSubagent, wfrewind.SideMcpWrite,
	} {
		if !kinds[want] {
			t.Fatalf("missing disclosure %s: %+v", want, disclosures)
		}
	}
}

// AC-03: undo returns to the pre-restore state exactly.
func TestUndoIsExact(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "one")
	st, sess, _ := newStore(t, ws, nil)
	id, _ := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "t")
	if _, err := st.Checkpoint(context.Background(), uint64(id)); err != nil {
		t.Fatal(err)
	}
	write(t, ws, "a.txt", "two")
	write(t, ws, "b.txt", "extra")
	if _, err := st.Restore(context.Background(), wfrewind.RestoreRequest{To: uint64(id), Scope: wfrewind.ScopeFiles, Force: true}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, ws, "a.txt"); got != "one" {
		t.Fatalf("after restore = %q", got)
	}
	if err := st.UndoRestore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, ws, "a.txt"); got != "two" {
		t.Fatalf("after undo = %q", got)
	}
	if got := read(t, ws, "b.txt"); got != "extra" {
		t.Fatalf("undo lost b.txt = %q", got)
	}
	if err := st.UndoRestore(context.Background()); code(err) != wfcore.WF7203 {
		t.Fatalf("second undo = %v, want WF7203", err)
	}
}

// AC-03: every failure path is typed and no success is reported.
func TestFailClosed(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "x")
	st, sess, cfg := newStore(t, ws, nil)
	if _, err := st.Restore(context.Background(), wfrewind.RestoreRequest{To: 999, Scope: wfrewind.ScopeFiles}); code(err) != wfcore.WF7201 {
		t.Fatalf("missing checkpoint = %v, want WF7201", err)
	}
	// No session: disclosure cannot be scanned.
	id, _ := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "t")
	st2, _, cfg2 := newStore(t, ws, nil)
	st2.AttachSession(nil, 0)
	_ = cfg2
	if _, err := st2.Restore(context.Background(), wfrewind.RestoreRequest{To: uint64(id), Scope: wfrewind.ScopeConversation}); err == nil {
		t.Fatal("disclosure without a session succeeded")
	}
	_ = cfg

	// Corrupt shadow repository.
	corrupt := filepath.Join(t.TempDir(), "shadow")
	cfgBad := wfrewind.DefaultConfig()
	cfgBad.ShadowDir = corrupt
	st3, err := wfrewind.Open(cfgBad, ws)
	if err != nil {
		t.Fatal(err)
	}
	dir := st3.Dir()
	st3.Close()
	if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "objects")); err != nil {
		t.Fatal(err)
	}
	if _, err := wfrewind.Open(cfgBad, ws); err == nil {
		t.Fatal("corrupt shadow repo opened successfully")
	}
}

// AC-04: a conversation rewind truncates the log and the projection follows.
func TestConversationRewindTruncates(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "x")
	st, sess, _ := newStore(t, ws, nil)
	conv := wfdurable.RootConversationID
	first, _ := sess.AppendUser(context.Background(), conv, "one")
	second, _ := sess.AppendUser(context.Background(), conv, "two")
	if _, err := st.Checkpoint(context.Background(), uint64(first)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Restore(context.Background(), wfrewind.RestoreRequest{To: uint64(first), Scope: wfrewind.ScopeConversation}); err != nil {
		t.Fatal(err)
	}
	msgs, err := sess.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, m := range msgs {
		if u, ok := m.(message.ItemUser); ok {
			texts = append(texts, itemText(u))
		}
	}
	if len(texts) != 1 || texts[0] != "one" {
		t.Fatalf("after rewind: %v (second entry %d)", texts, second)
	}
	// The log is append-only: the second entry is still there, just ignored.
	found := false
	for _, e := range sess.Entries(conv) {
		if e.ID == second {
			found = true
		}
	}
	if !found {
		t.Fatal("rewind deleted entries instead of marking them inactive")
	}
}

func itemText(u message.ItemUser) string {
	var b strings.Builder
	for _, c := range u.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

// Checkpoint ids are unique and stable across reopen.
func TestCheckpointPersistence(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "x")
	st, sess, cfg := newStore(t, ws, nil)
	ids := []uint64{}
	for i := 0; i < 3; i++ {
		id, _ := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "t")
		if _, err := st.Checkpoint(context.Background(), uint64(id)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, uint64(id))
	}
	if len(st.Checkpoints()) != 3 {
		t.Fatalf("checkpoints = %d", len(st.Checkpoints()))
	}
	st2, err := wfrewind.Open(cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(st2.Checkpoints()) != 3 {
		t.Fatal("checkpoints did not persist")
	}
	seen := map[uint64]bool{}
	for _, cp := range st2.Checkpoints() {
		if seen[cp.UserEntryID] {
			t.Fatalf("duplicate checkpoint %d", cp.UserEntryID)
		}
		seen[cp.UserEntryID] = true
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatalf("checkpoint %d lost", id)
		}
	}
}

// BenchmarkCheckpoint measures one snapshot + commit on a small worktree.
func BenchmarkCheckpoint(b *testing.B) {
	ws := b.TempDir()
	for i := 0; i < 40; i++ {
		path := filepath.Join(ws, "dir", "file-"+string(rune('a'+i%26))+".txt")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Repeat("x", 2048)), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	cfg := wfrewind.DefaultConfig()
	cfg.ShadowDir = b.TempDir()
	st, err := wfrewind.Open(cfg, ws)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.Checkpoint(context.Background(), uint64(i+1)); err != nil {
			b.Fatal(err)
		}
	}
}

// Regression: git tree order treats a directory as "name/", so a directory "a"
// sorts after "a.txt". A plain name sort produced an undecodable tree.
func TestTreeOrderingWithDirPrefix(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "a.txt", "alpha")
	write(t, ws, "a/one.txt", "one")
	write(t, ws, "a-b.txt", "dash")
	write(t, ws, "b/two.txt", "two")

	st, sess, _ := newStore(t, ws, nil)
	id, err := sess.AppendUser(context.Background(), wfdurable.RootConversationID, "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Checkpoint(context.Background(), uint64(id)); err != nil {
		t.Fatal(err)
	}
	write(t, ws, "a.txt", "changed")
	if _, err := st.Restore(context.Background(), wfrewind.RestoreRequest{
		To: uint64(id), Scope: wfrewind.ScopeFiles, Force: true,
	}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, ws, "a.txt"); got != "alpha" {
		t.Fatalf("a.txt = %q", got)
	}
	if got := read(t, ws, "a/one.txt"); got != "one" {
		t.Fatalf("a/one.txt = %q", got)
	}
}

// Regression: two conversations in the same workspace share the shadow repo.
// Checkpoints are keyed by user entry id, which is per-session, so the scope
// must include the session or one conversation silently overwrites another.
func TestCheckpointsAreSessionScoped(t *testing.T) {
	ws := t.TempDir()
	shadow := t.TempDir()
	cfg := wfrewind.DefaultConfig()
	cfg.ShadowDir = shadow

	write := func(body string) {
		if err := os.WriteFile(filepath.Join(ws, "f.txt"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("A")
	cfgA := cfg
	cfgA.Session = "session-a"
	stA, err := wfrewind.Open(cfgA, ws)
	if err != nil {
		t.Fatal(err)
	}
	mgrA, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sessA, err := mgrA.Open("session-a")
	if err != nil {
		t.Fatal(err)
	}
	stA.AttachSession(sessA, wfdurable.RootConversationID)
	if _, err := stA.Checkpoint(context.Background(), 1); err != nil {
		t.Fatal(err)
	}

	write("B")
	cfgB := cfg
	cfgB.Session = "session-b"
	stB, err := wfrewind.Open(cfgB, ws)
	if err != nil {
		t.Fatal(err)
	}
	mgrB, err := wfdurable.OpenManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := mgrB.Open("session-b")
	if err != nil {
		t.Fatal(err)
	}
	stB.AttachSession(sessB, wfdurable.RootConversationID)
	if _, err := stB.Checkpoint(context.Background(), 1); err != nil {
		t.Fatal(err)
	}

	if got := len(stA.Checkpoints()); got != 1 {
		t.Fatalf("session-a checkpoints = %d", got)
	}
	if got := len(stB.Checkpoints()); got != 1 {
		t.Fatalf("session-b checkpoints = %d", got)
	}
	// Rewinding session-a must restore A's snapshot, not B's same-id one.
	if _, err := stA.Restore(context.Background(), wfrewind.RestoreRequest{
		To: 1, Scope: wfrewind.ScopeFiles, Force: true,
	}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(ws, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "A" {
		t.Fatalf("session-a restored %q, want A", b)
	}
}
