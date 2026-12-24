package wfsandbox_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsandbox"
	"github.com/crayonlu/wonderful/internal/wfshell"
)

func newTestCmd(target string) *exec.Cmd {
	return exec.Command("/bin/sh", "-c", "echo probe > '"+target+"'")
}

// probe writes a marker and reports whether it succeeded.
func runProbe(t *testing.T, sb wfcore.Sandbox, policy wfcore.SandboxPolicy, target string) (int, bool) {
	t.Helper()
	cmd := newTestCmd(target)
	cmd.Dir = filepath.Dir(target)
	if err := sb.Confine(cmd, policy); err != nil {
		return -1, false
	}
	err := cmd.Run()
	if err != nil {
		return 1, false
	}
	_, statErr := os.Stat(target)
	return 0, statErr == nil
}

// probePolicy builds a workspace policy rooted at ws with no network.
func probePolicy(ws string) wfcore.SandboxPolicy {
	return wfcore.SandboxPolicy{
		Profile:       wfcore.ProfileWorkspace,
		WritableRoots: []string{ws},
		NetDenyAll:    true,
	}
}

// AC-01: outside the workspace writes are denied and inside they succeed, on
// whichever real backend the host provides. Runs on macOS and Linux.
func TestConformanceBackendProbeMatrix(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, WritableRoots: []string{ws}, NetDenyAll: true}
	sb := wfsandbox.NewForTest(o, nil, nil)
	t.Logf("backend under test: %s", backendName(sb))

	inTarget := filepath.Join(ws, "inside.txt")
	if code, ok := runProbe(t, sb, probePolicy(ws), inTarget); code != 0 || !ok {
		t.Fatalf("write inside workspace failed: code=%d created=%v", code, ok)
	}
	outTarget := filepath.Join(outside, "outside.txt")
	if code, ok := runProbe(t, sb, probePolicy(ws), outTarget); ok || code == 0 {
		t.Fatalf("write outside workspace succeeded: code=%d exists=%v", code, ok)
	}
}

// AC-01: a read-only profile cannot write even inside the workspace.
func TestConformanceReadOnlyDeniesInsideWrites(t *testing.T) {
	ws := t.TempDir()
	o := wfsandbox.Options{Profile: wfcore.ProfileReadOnly, NetDenyAll: true}
	sb := wfsandbox.NewForTest(o, nil, nil)
	pol := wfcore.SandboxPolicy{Profile: wfcore.ProfileReadOnly, NetDenyAll: true}
	if _, ok := runProbe(t, sb, pol, filepath.Join(ws, "ro.txt")); ok {
		t.Fatal("read-only profile allowed a write")
	}
}

// AC-01: the policy, not the probe order, decides: two writable roots both work.
func TestConformanceFsRootsMatch(t *testing.T) {
	ws := t.TempDir()
	extra := t.TempDir()
	other := t.TempDir()
	pol := probePolicy(ws)
	pol.WritableRoots = []string{ws, extra}
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace}
	sb := wfsandbox.NewForTest(o, nil, nil)
	for _, dir := range []string{ws, extra} {
		if _, ok := runProbe(t, sb, pol, filepath.Join(dir, "ok.txt")); !ok {
			t.Fatalf("expected write to %s to be allowed", dir)
		}
	}
	if _, ok := runProbe(t, sb, pol, filepath.Join(other, "no.txt")); ok {
		t.Fatalf("unexpected write allowed in %s", other)
	}
}

func backendName(sb wfcore.Sandbox) string { return string(sb.Backend()) }

// AC-02: network deny blocks even loopback, and allowing network lets it
// through — proven with a real local listener and a confined dialer.
func TestConformanceNetDenyBlocksOutbound(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().String()

	probe := buildNetProbe(t)
	// bwrap mounts a fresh tmpfs over /tmp, so the probe binary must live in a
	// bound root rather than in a temp dir.
	probeDir := canonicalPath(filepath.Dir(probe))
	polDir := probeDir
	dial := func(deny bool) bool {
		pol := wfcore.SandboxPolicy{Profile: wfcore.ProfileWorkspace, WritableRoots: []string{polDir}, NetDenyAll: deny}
		cmd := exec.Command(probe, addr)
		if err := sbForProbe().Confine(cmd, pol); err != nil {
			t.Fatalf("confine: %v", err)
		}
		return cmd.Run() == nil
	}
	_ = probeDir
	if dial(true) {
		t.Fatal("network denied but the connection succeeded")
	}
	if !dial(false) {
		t.Fatal("network allowed but the connection failed")
	}
}

func buildNetProbe(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "netprobe")
	cmd := exec.Command("go", "build", "-o", out, "../../tests/testdata/netprobe")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build netprobe: %v\n%s", err, b)
	}
	return out
}

func sbForProbe() wfcore.Sandbox {
	return sbForDir("")
}

func sbForDir(ws string) wfcore.Sandbox {
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, Workspace: ws}
	if ws != "" {
		o.WritableRoots = []string{ws}
	}
	return wfsandbox.NewForTest(o, nil, nil)
}

// AC-01: run_shell through the shell service is confined, and an outside write
// never creates its file.
func TestShellRunConfinedBySandbox(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	svc, err := wfshell.New(ws, wfshell.Config{})
	if err != nil {
		t.Fatal(err)
	}
	svc.SetSandbox(sbForDir(ws))

	// Inside the workspace works.
	if _, err := svc.Run(context.Background(), wfshell.ShellReq{Command: "echo hi > inside.txt"}); err != nil {
		t.Fatalf("inside write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "inside.txt")); err != nil {
		t.Fatalf("inside file missing: %v", err)
	}

	// Outside the workspace is blocked.
	outTarget := filepath.Join(outside, "escape.txt")
	if _, err := svc.Run(context.Background(), wfshell.ShellReq{Command: "echo hi > '" + outTarget + "'"}); err != nil {
		t.Logf("outside write error (expected in some configs): %v", err)
	}
	if _, err := os.Stat(outTarget); err == nil {
		t.Fatal("sandboxed shell wrote outside the workspace")
	}
}

func canonicalPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
