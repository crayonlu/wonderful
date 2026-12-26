package wfcli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestCheckACTestsRejectsMissingFunction proves scripts/check-ac-tests.py
// (BF-D9.1) fails closed when a green AC row names a Go test that does not
// exist, and passes when every named test is defined.
func TestCheckACTestsRejectsMissingFunction(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "check-ac-tests.py"))
	if err != nil {
		t.Fatal(err)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}

	run := func(t *testing.T, issueBody, goBody string, wantExit0 bool) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "check-ac-tests.py"), script, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "issues"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "issues", "0001-fixture.md"), []byte(issueBody), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "tests", "wffixture"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tests", "wffixture", "fixture_test.go"), []byte(goBody), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(python, "check-ac-tests.py")
		cmd.Dir = dir
		out, runErr := cmd.CombinedOutput()
		gotExit0 := runErr == nil
		if gotExit0 != wantExit0 {
			t.Fatalf("exit0=%v want=%v output=%s", gotExit0, wantExit0, out)
		}
	}

	t.Run("missing function fails closed", func(t *testing.T) {
		run(t, "| AC-1 | does a thing | ✅ | `TestDoesNotExist` |\n",
			"package wffixture_test\n\nfunc TestSomethingElse(t *testing.T) {}\n", false)
	})
	t.Run("existing function passes", func(t *testing.T) {
		run(t, "| AC-1 | does a thing | ✅ | `TestDoesNotExist` |\n",
			"package wffixture_test\n\nfunc TestDoesNotExist(t *testing.T) {}\n", true)
	})
}
