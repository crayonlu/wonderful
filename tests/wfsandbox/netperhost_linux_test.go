//go:build linux

package wfsandbox_test

import (
	"net"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsandbox"
)

// BF-0502-NET-PERHOST: with a per-host allowlist the Linux backend keeps the
// shared network namespace and enforces the allowlist with a seccomp
// user-notification supervisor: an allowlisted ip:port connects, every other
// destination is refused with EPERM.

func listenLocal(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return ln.Addr().String()
}

func dialConfined(t *testing.T, probe, probeDir string, pol wfcore.SandboxPolicy, addr string) error {
	t.Helper()
	sb := wfsandbox.NewForTest(wfsandbox.Options{Profile: wfcore.ProfileWorkspace}, nil, nil)
	cmd := exec.Command(probe, addr)
	if err := sb.Confine(cmd, pol); err != nil {
		t.Fatalf("confine: %v", err)
	}
	return cmd.Run()
}

func TestConformanceNetAllowlistPerHost(t *testing.T) {
	if !wfsandbox.TestHookSeccompNotifAvailable() {
		t.Skip("kernel lacks seccomp user notification")
	}
	allowedAddr := listenLocal(t)
	deniedAddr := listenLocal(t)
	probe := buildNetProbe(t)
	probeDir := canonicalPath(filepath.Dir(probe))

	pol := wfcore.SandboxPolicy{
		Profile:       wfcore.ProfileWorkspace,
		WritableRoots: []string{probeDir},
		NetDenyAll:    false,
		NetAllow:      []string{allowedAddr},
	}
	if err := dialConfined(t, probe, probeDir, pol, allowedAddr); err != nil {
		t.Fatalf("allowlisted %s was refused: %v", allowedAddr, err)
	}
	if err := dialConfined(t, probe, probeDir, pol, deniedAddr); err == nil {
		t.Fatalf("destination %s outside the allowlist connected", deniedAddr)
	}
}

// A hostname in net.allow resolves at confine time, matching the macOS SBPL
// backend's ip:port rule semantics.
func TestConformanceNetAllowlistResolvesHostname(t *testing.T) {
	if !wfsandbox.TestHookSeccompNotifAvailable() {
		t.Skip("kernel lacks seccomp user notification")
	}
	allowedAddr := listenLocal(t)
	deniedAddr := listenLocal(t)
	_, port, err := net.SplitHostPort(allowedAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, deniedPort, err := net.SplitHostPort(deniedAddr)
	if err != nil {
		t.Fatal(err)
	}
	probe := buildNetProbe(t)
	probeDir := canonicalPath(filepath.Dir(probe))

	pol := wfcore.SandboxPolicy{
		Profile:       wfcore.ProfileWorkspace,
		WritableRoots: []string{probeDir},
		NetAllow:      []string{"localhost:" + port},
	}
	if err := dialConfined(t, probe, probeDir, pol, allowedAddr); err != nil {
		t.Fatalf("localhost:%s was refused: %v", port, err)
	}
	if err := dialConfined(t, probe, probeDir, pol, "127.0.0.1:"+deniedPort); err == nil {
		t.Fatalf("port %s outside the allowlist connected", deniedPort)
	}
}

// Policy-level guard: a per-host allowlist is no longer rejected with WF6100
// on Linux, while deny_all_else combined with a non-empty allow is.
func TestNetAllowlistPolicyAcceptedOnLinux(t *testing.T) {
	if !wfsandbox.TestHookSeccompNotifAvailable() {
		t.Skip("kernel lacks seccomp user notification")
	}
	ws := t.TempDir()
	pol := wfcore.SandboxPolicy{
		Profile:       wfcore.ProfileWorkspace,
		WritableRoots: []string{ws},
		NetAllow:      []string{"127.0.0.1:9"},
	}
	if _, err := wfsandbox.TestHookBwrapArgs(pol); err != nil {
		t.Fatalf("per-host allowlist rejected: %v", err)
	}
	conflict := pol
	conflict.NetDenyAll = true
	if _, err := wfsandbox.TestHookBwrapArgs(conflict); wfcore.CodeOf(err) != wfcore.WF6100 {
		t.Fatalf("conflicting deny_all_else+allow error = %v, want WF6100", err)
	}
}
