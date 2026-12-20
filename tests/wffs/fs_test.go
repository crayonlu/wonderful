package wffs_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wffs"
)

func service(t *testing.T, root string) *wffs.Service {
	t.Helper()
	s, err := wffs.New(root, wffs.Config{Freshness: true, PathLock: true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadLineNumbersOneBased(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "a\nb\nc\n")
	s := service(t, dir)
	out, err := s.Read(context.Background(), wffs.ReadReq{Path: "a.txt", Offset: 2, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Content, "     2→b") || out.StartLine != 2 || out.EndLine != 2 || out.Total != 3 {
		t.Fatalf("read = %+v content=%q", out, out.Content)
	}
	if _, err := s.Read(context.Background(), wffs.ReadReq{Path: "a.txt", Offset: 9}); wfcore.CodeOf(err) != wfcore.WF3207 {
		t.Fatalf("offset out of range = %v", err)
	}
}

func TestEditCrlfPreservesUntouchedBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeFile(t, path, "prefix\r\nold\r\nsuffix\r\n")
	s := service(t, dir)
	_, _ = s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
	if _, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", OldText: "old", NewText: "new"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "prefix\r\nnew\r\nsuffix\r\n" {
		t.Fatalf("untouched CRLF changed: %q", got)
	}
}

func TestEditAmbiguousReturnsWF3201(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "foo\nfoo\n")
	s := service(t, dir)
	_, _ = s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
	_, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", OldText: "foo", NewText: "bar"})
	if wfcore.CodeOf(err) != wfcore.WF3201 {
		t.Fatalf("want WF3201, got %v", err)
	}
}

func TestEditsAtomicOverlapAndNoChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeFile(t, path, "abcdef")
	s := service(t, dir)
	_, _ = s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
	_, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", Edits: []wffs.Edit{{OldText: "abc", NewText: "x"}, {OldText: "bcd", NewText: "y"}}})
	if wfcore.CodeOf(err) != wfcore.WF3206 {
		t.Fatalf("want WF3206, got %v", err)
	}
	_, err = s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", Edits: []wffs.Edit{{OldText: "abc", NewText: "x"}, {OldText: "zzz", NewText: "y"}}})
	if wfcore.CodeOf(err) != wfcore.WF3205 {
		t.Fatalf("want WF3205, got %v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "abcdef" {
		t.Fatalf("failed edit wrote partial file: %q", got)
	}
}

func TestEditTierLineNumberPrefix(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeFile(t, path, "foo\n")
	s := service(t, dir)
	read, _ := s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
	if !strings.Contains(read.Content, "     1→foo") {
		t.Fatalf("read format = %q", read.Content)
	}
	out, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", OldText: "     1→foo", NewText: "bar"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Tiers[0] != wffs.MatchLineNumberPrefix {
		t.Fatalf("tier = %v", out.Tiers[0])
	}
	got, _ := os.ReadFile(path)
	if string(got) != "bar\n" {
		t.Fatalf("file = %q", got)
	}
}

func TestEditTierUnicodeAndTrailing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeFile(t, path, "café   \n")
	s := service(t, dir)
	_, _ = s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
	// NFD "cafe\u0301" matches NFC file content via the unicode tier.
	if _, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", OldText: "cafe\u0301", NewText: "tea"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "tea   \n" {
		t.Fatalf("unicode edit = %q", got)
	}
}

func TestPathLockCollapsesEquivalentPaths(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alias")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	s := service(t, dir)
	a, err := s.CanonicalKey("real/x.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CanonicalKey("alias/x.txt")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.CanonicalKey("real/../real/x.txt")
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a != c {
		t.Fatalf("keys not canonical: %q %q %q", a, b, c)
	}
}

func TestPathOutsideAndNotFound(t *testing.T) {
	dir := t.TempDir()
	s := service(t, dir)
	if _, err := s.CanonicalKey("../outside"); wfcore.CodeOf(err) != wfcore.WF3202 {
		t.Fatalf("outside = %v", err)
	}
	_, err := s.Read(context.Background(), wffs.ReadReq{Path: "missing.txt"})
	if wfcore.CodeOf(err) != wfcore.WF3207 {
		t.Fatalf("missing = %v", err)
	}
}

func TestFreshnessGuard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	writeFile(t, path, "old\n")
	s := service(t, dir)
	_, _ = s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
	if err := os.WriteFile(path, []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", OldText: "external", NewText: "new"})
	if wfcore.CodeOf(err) != wfcore.WF3203 {
		t.Fatalf("want WF3203, got %v", err)
	}
}

func TestWriteCreatesParents(t *testing.T) {
	dir := t.TempDir()
	s := service(t, dir)
	if _, err := s.Write(context.Background(), wffs.WriteReq{Path: "a/b/c.txt", Content: []byte("hello")}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "a/b/c.txt"))
	if string(got) != "hello" {
		t.Fatalf("write = %q", got)
	}
}

func TestProptestEditPreservesUntouchedBytes(t *testing.T) {
	for i := 0; i < 300; i++ {
		prefix := strings.Repeat("p\r\n", i%4)
		suffix := strings.Repeat("s\r\n", i%3)
		body := prefix + "MID\r\n" + suffix
		dir := t.TempDir()
		path := filepath.Join(dir, "a.txt")
		writeFile(t, path, body)
		s := service(t, dir)
		_, _ = s.Read(context.Background(), wffs.ReadReq{Path: "a.txt"})
		if _, err := s.Edit(context.Background(), wffs.EditReq{Path: "a.txt", OldText: "MID", NewText: "NEW"}); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		want := prefix + "NEW\r\n" + suffix
		if string(got) != want {
			t.Fatalf("case %d: got %q want %q", i, got, want)
		}
	}
}
