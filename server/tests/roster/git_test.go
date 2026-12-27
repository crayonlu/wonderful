package roster_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/server/roster"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadGitBranchRepoWorktreeDetachedAndMissing(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"

	// Ordinary repository with a nested working directory.
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	if got := roster.ReadGitBranch(repo); got != "main" {
		t.Fatalf("repo branch = %q, want main", got)
	}
	nested := filepath.Join(repo, "a", "b", "c")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := roster.ReadGitBranch(nested); got != "main" {
		t.Fatalf("nested branch = %q, want main", got)
	}

	// Detached HEAD: 40+ hex -> 7-char short SHA.
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), sha+"\n")
	if got := roster.ReadGitBranch(repo); got != sha[:7] {
		t.Fatalf("detached branch = %q, want %q", got, sha[:7])
	}
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feature/telemetry\n")
	if got := roster.ReadGitBranch(repo); got != "feature/telemetry" {
		t.Fatalf("slashed branch = %q, want feature/telemetry", got)
	}

	// Worktree with an absolute gitdir: line.
	base := t.TempDir()
	gitdir := filepath.Join(base, "real", ".git", "worktrees", "wt1")
	writeFile(t, filepath.Join(gitdir, "HEAD"), "ref: refs/heads/worktree-1\n")
	wt := filepath.Join(base, "wt")
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: "+gitdir+"\n")
	if got := roster.ReadGitBranch(wt); got != "worktree-1" {
		t.Fatalf("worktree branch = %q, want worktree-1", got)
	}

	// Worktree with a relative gitdir: line.
	relBase := t.TempDir()
	writeFile(t, filepath.Join(relBase, "meta", "HEAD"), "ref: refs/heads/rel-branch\n")
	relWT := filepath.Join(relBase, "checkout")
	writeFile(t, filepath.Join(relWT, ".git"), "gitdir: ../meta\n")
	if got := roster.ReadGitBranch(relWT); got != "rel-branch" {
		t.Fatalf("relative worktree branch = %q, want rel-branch", got)
	}

	// Non-git directory, missing cwd, broken gitdir and malformed HEAD.
	plain := t.TempDir()
	if got := roster.ReadGitBranch(plain); got != "" {
		t.Fatalf("non-git branch = %q, want empty", got)
	}
	if got := roster.ReadGitBranch(filepath.Join(plain, "does-not-exist")); got != "" {
		t.Fatalf("missing cwd branch = %q, want empty", got)
	}
	broken := filepath.Join(t.TempDir(), "broken")
	writeFile(t, filepath.Join(broken, ".git"), "gitdir: /nonexistent/gitdir\n")
	if got := roster.ReadGitBranch(broken); got != "" {
		t.Fatalf("broken gitdir branch = %q, want empty", got)
	}
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/tags/v1.0\n")
	if got := roster.ReadGitBranch(repo); got != "" {
		t.Fatalf("non-branch ref = %q, want empty", got)
	}
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), strings.Repeat("x", 8192)+"\n")
	if got := roster.ReadGitBranch(repo); got != "" {
		t.Fatalf("oversized HEAD = %q, want empty", got)
	}

	// Deeper than 16 parents: the root .git must not be found.
	deep := t.TempDir()
	writeFile(t, filepath.Join(deep, ".git", "HEAD"), "ref: refs/heads/too-deep\n")
	cwd := deep
	for i := 0; i < 17; i++ {
		cwd = filepath.Join(cwd, "d")
	}
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := roster.ReadGitBranch(cwd); got != "" {
		t.Fatalf("beyond-16-parents branch = %q, want empty", got)
	}
}
