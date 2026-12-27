package docslint_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "check-issues.sh")); err != nil {
		t.Fatalf("repo root not found at %s: %v", root, err)
	}
	return root
}

func runLint(t *testing.T, script string, extraEnv []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(filepath.Join(repoRoot(t), "scripts", script), args...)
	cmd.Env = append(os.Environ(), extraEnv...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

// issueFixture copies the real 0902 spec into a temp root so a single rule can
// be broken without disturbing any other check.
func issueFixture(t *testing.T, root string, transform func([]string) []string) {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "issues", "0902-docs-lint.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(src), "\n"), "\n")
	lines = transform(lines)
	dir := filepath.Join(root, "issues")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0902-fixture.md"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func filterLines(lines []string, drop func(string) bool) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if !drop(l) {
			out = append(out, l)
		}
	}
	return out
}

func assertFailContains(t *testing.T, out string, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected non-zero exit; output:\n%s", out)
	}
	if !strings.Contains(out, want) {
		t.Fatalf("expected %q in lint output:\n%s", want, out)
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

// writeRefsRepo materializes a tiny pinned checkout under root/refs so citation
// and SHA-drift checks run without cloning any external repository.
func writeRefsRepo(t *testing.T, root, name string, files map[string]string, wrongSHA bool) {
	t.Helper()
	repo := filepath.Join(root, "refs", name)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "init", "-q")
	for rel, content := range files {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "-c", "user.name=fixture", "-c", "user.email=fixture@example.com", "commit", "-q", "-m", "fixture")
	sha := strings.TrimSpace(gitRun(t, repo, "rev-parse", "HEAD"))
	if wrongSHA {
		sha = strings.Repeat("a", 40)
	}
	lock, err := json.MarshalIndent(map[string]any{
		"refs": map[string]any{name: map[string]string{"sha": sha}},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "refs", "LOCK.json"), lock, 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeDoc(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC-0902-1: a missing required section must fail with MISSING[...].
func TestCheckIssuesMissingSection(t *testing.T) {
	root := t.TempDir()
	issueFixture(t, root, func(lines []string) []string {
		return filterLines(lines, func(l string) bool { return l == "## 5. 验证方法" })
	})
	out, err := runLint(t, "check-issues.sh", []string{"WF_LINT_ROOT=" + root})
	assertFailContains(t, out, err, "MISSING[## 5. 验证方法]")
}

// AC-0902-2: an issue with no AC rows must fail.
func TestCheckIssuesNoACRows(t *testing.T) {
	root := t.TempDir()
	issueFixture(t, root, func(lines []string) []string {
		return filterLines(lines, func(l string) bool { return strings.HasPrefix(l, "| AC-") })
	})
	out, err := runLint(t, "check-issues.sh", []string{"WF_LINT_ROOT=" + root})
	assertFailContains(t, out, err, "NO AC ROWS")
}

// AC-0902-3: the title must use '# NNNN — <title>' with an em dash.
func TestCheckIssuesBadTitle(t *testing.T) {
	root := t.TempDir()
	issueFixture(t, root, func(lines []string) []string {
		lines[0] = "# 0902 - docs.lint (wrong dash)"
		return lines
	})
	out, err := runLint(t, "check-issues.sh", []string{"WF_LINT_ROOT=" + root})
	assertFailContains(t, out, err, "BAD TITLE")
}

// AC-0902-4: out-of-range citation line numbers must fail with LINE OOR.
func TestCheckDocsLineOOR(t *testing.T) {
	root := t.TempDir()
	writeRefsRepo(t, root, "pi", map[string]string{"sample.txt": "one\ntwo\nthree\n"}, false)
	writeDoc(t, root, "docs/a.md", "# A\n\nSee refs/pi/sample.txt:99\n")
	out, err := runLint(t, "check-docs.sh", []string{"WF_LINT_ROOT=" + root})
	assertFailContains(t, out, err, "LINE OOR")
}

// AC-0902-5: a relative markdown link to a missing file must fail.
func TestCheckDocsBrokenLink(t *testing.T) {
	root := t.TempDir()
	writeRefsRepo(t, root, "pi", map[string]string{"sample.txt": "one\n"}, false)
	writeDoc(t, root, "docs/a.md", "# A\n\n[missing](nope.md)\n")
	out, err := runLint(t, "check-docs.sh", []string{"WF_LINT_ROOT=" + root})
	assertFailContains(t, out, err, "BROKEN LINK")
}

// AC-0902-6: LOCK.json SHA drift must fail unless --allow-drift is given.
func TestCheckDocsLockSHADrift(t *testing.T) {
	root := t.TempDir()
	writeRefsRepo(t, root, "pi", map[string]string{"sample.txt": "one\n"}, true)
	writeDoc(t, root, "docs/a.md", "# A\n")
	env := []string{"WF_LINT_ROOT=" + root}
	out, err := runLint(t, "check-docs.sh", env)
	assertFailContains(t, out, err, "line numbers may drift, re-baseline per docs/007")
	if !strings.Contains(out, "WF9002") {
		t.Fatalf("expected WF9002 drift code:\n%s", out)
	}
	out, err = runLint(t, "check-docs.sh", env, "--allow-drift")
	if err != nil {
		t.Fatalf("--allow-drift should pass; output:\n%s", out)
	}
}

// AC-0902-7: both lints pass on the real repository.
func TestDocsLintsPassOnRepo(t *testing.T) {
	root := repoRoot(t)
	if out, err := runLint(t, "check-issues.sh", nil); err != nil {
		t.Fatalf("check-issues.sh failed on repo:\n%s", out)
	}
	if out, err := runLint(t, "check-docs.sh", nil, "--allow-missing-refs"); err != nil {
		t.Fatalf("check-docs.sh --allow-missing-refs failed on repo:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "refs", "pi", ".git")); os.IsNotExist(err) {
		out, err := runLint(t, "check-docs.sh", nil)
		assertFailContains(t, out, err, "WF9001")
	}
}
