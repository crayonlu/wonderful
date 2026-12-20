package wfsearch_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfsearch"
)

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"src/a.go":          "package main\nfunc foo() {}\n",
		"src/b.go":          "package main\nfunc bar() { foo() }\n",
		"docs/readme.md":    "foo docs\n",
		"ignored/secret.go": "package ignored\nfunc secret() {}\n",
		".gitignore":        "ignored/\n",
	}
	for p, body := range files {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func svc(t *testing.T, dir string) *wfsearch.Service {
	t.Helper()
	s, err := wfsearch.New(dir, wfsearch.Config{RespectGitignore: true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGrepOutputModes(t *testing.T) {
	s := svc(t, repo(t))
	content, err := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content.Text, "src/a.go:2:") {
		t.Fatalf("content = %q", content.Text)
	}
	files, err := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "foo", OutputMode: wfsearch.OutputFilesWithMatches})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(files.Text, "src/a.go") || strings.Contains(files.Text, "ignored/secret.go") {
		t.Fatalf("files = %q", files.Text)
	}
	count, err := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "foo", OutputMode: wfsearch.OutputCount})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(count.Text, "src/a.go:1") {
		t.Fatalf("count = %q", count.Text)
	}
}

func TestGrepContextAndStableOrder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "x.txt"), []byte("one\ntwo\nthree\n"), 0o644)
	s := svc(t, dir)
	ctx := 1
	out, err := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "two", Context: &ctx})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "x.txt-1-one") || !strings.Contains(out.Text, "x.txt:2:two") || !strings.Contains(out.Text, "x.txt-3-three") {
		t.Fatalf("context = %q", out.Text)
	}
	again, _ := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "two", Context: &ctx})
	if out.Text != again.Text {
		t.Fatal("grep output is not stable across calls")
	}
}

func TestGrepRespectsGitignoreAndExplicitPath(t *testing.T) {
	dir := repo(t)
	s := svc(t, dir)
	out, err := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Text, "ignored/secret.go") {
		t.Fatalf("gitignored file matched by default: %q", out.Text)
	}
	p := "ignored/secret.go"
	out, err = s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "secret", Path: &p})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "ignored/secret.go") {
		t.Fatalf("explicit ignored path did not match: %q", out.Text)
	}
}

func TestGrepHeadLimitNoticeAndGlob(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for i := 0; i < 5; i++ {
		b.WriteString("foo\n")
	}
	os.WriteFile(filepath.Join(dir, "x.txt"), []byte(b.String()), 0o644)
	s := svc(t, dir)
	limit := 2
	out, err := s.Grep(context.Background(), wfsearch.GrepReq{Pattern: "foo", HeadLimit: &limit})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "3 more matches") {
		t.Fatalf("missing more notice: %q", out.Text)
	}
	g, err := s.Glob(context.Background(), wfsearch.GlobReq{Pattern: "*.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.Text, "x.txt") {
		t.Fatalf("glob = %q", g.Text)
	}
}

func TestListDirBudgetAndFuzzyDegraded(t *testing.T) {
	dir := repo(t)
	limit := 10
	s, err := wfsearch.New(dir, wfsearch.Config{RespectGitignore: true, ListDirMaxChars: limit, FuzzyDisabled: true})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.ListDir(context.Background(), wfsearch.ListDirReq{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Text) > limit+20 || out.More == 0 {
		t.Fatalf("list budget len=%d more=%d text=%q", len(out.Text), out.More, out.Text)
	}
	paths, degraded, err := s.FilenameSearch(context.Background(), "a", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !degraded || len(paths) == 0 {
		t.Fatalf("fuzzy degraded = %v paths=%v", degraded, paths)
	}
}
