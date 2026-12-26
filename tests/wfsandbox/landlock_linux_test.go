//go:build linux

package wfsandbox_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsandbox"
)

// BF-0502-LANDLOCK: the Landlock layer must confine writes on its own, not
// only when bwrap's mount namespace is present. These probes run the wrapper
// directly (no bwrap) so a failure of the Landlock rules is visible.

func runLandlockWrapper(t *testing.T, rw []string, script string) (string, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"__wf_sandbox_exec", "--landlock"}
	for _, r := range rw {
		args = append(args, "--rw", r)
	}
	args = append(args, "--", "/bin/sh", "-c", script)
	cmd := exec.Command(exe, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// outsideDir returns a temp dir outside /tmp: bwrap's fresh /tmp is writable
// by policy, so a Landlock-only probe must target the root filesystem.
func outsideDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/var/tmp", "wf-landlock-out-")
	if err != nil {
		t.Skipf("no writable /var/tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestLandlockWrapperConfinesWrites(t *testing.T) {
	ws := t.TempDir()
	outside := outsideDir(t)
	inside := filepath.Join(ws, "inside.txt")
	escape := filepath.Join(outside, "escape.txt")

	if out, err := runLandlockWrapper(t, []string{ws}, "echo ok > '"+inside+"'"); err != nil {
		t.Fatalf("write inside writable root failed: %v\n%s", err, out)
	}
	if b, err := os.ReadFile(inside); err != nil || strings.TrimSpace(string(b)) != "ok" {
		t.Fatalf("inside file = %q, err=%v", b, err)
	}
	if out, err := runLandlockWrapper(t, []string{ws}, "echo no > '"+escape+"'"); err == nil {
		t.Fatalf("write outside writable root succeeded:\n%s", out)
	}
	if _, err := os.Stat(escape); !os.IsNotExist(err) {
		t.Fatalf("outside file exists after denied write: %v", err)
	}
	// Reads stay open everywhere: Landlock only narrows writes.
	if out, err := runLandlockWrapper(t, []string{ws}, "cat /etc/hostname >/dev/null"); err != nil {
		t.Fatalf("read of /etc/hostname failed: %v\n%s", err, out)
	}
}

func TestLandlockWrapperSecondRoot(t *testing.T) {
	ws := t.TempDir()
	extra := t.TempDir()
	other := outsideDir(t)
	okTarget := filepath.Join(extra, "ok.txt")
	if out, err := runLandlockWrapper(t, []string{ws, extra}, "echo ok > '"+okTarget+"'"); err != nil {
		t.Fatalf("second writable root refused: %v\n%s", err, out)
	}
	if _, err := os.Stat(okTarget); err != nil {
		t.Fatalf("second root file missing: %v", err)
	}
	if out, err := runLandlockWrapper(t, []string{ws, extra}, "echo no > '"+filepath.Join(other, "no.txt")+"'"); err == nil {
		t.Fatalf("third root write succeeded:\n%s", out)
	}
}

// BF-0502-LANDLOCK: when the kernel supports Landlock, the bwrap backend
// stacks the wrapper (Landlock) inside bwrap rather than exec'ing the command
// directly.
func TestBwrapArgsStackLandlockWrapper(t *testing.T) {
	if wfsandbox.TestHookLandlockABI() < 1 {
		t.Skip("kernel has no Landlock")
	}
	ws := t.TempDir()
	pol := wfcore.SandboxPolicy{Profile: wfcore.ProfileWorkspace, WritableRoots: []string{ws}, NetDenyAll: true}
	args, err := wfsandbox.TestHookBwrapArgs(pol)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"__wf_sandbox_exec", "--landlock", "--rw " + ws} {
		if !strings.Contains(joined, want) {
			t.Fatalf("bwrap args missing %q: %s", want, joined)
		}
	}
}
