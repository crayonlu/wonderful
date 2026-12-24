package wfsandbox_test

import (
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsandbox"
)

// AC-04: the capability mask decides writable roots and network.
func TestPolicyFromCapabilityMask(t *testing.T) {
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, Workspace: "/ws", NetDenyAll: true}
	none, err := o.PolicyFor(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(none.WritableRoots) != 0 || !none.NetDenyAll {
		t.Fatalf("no caps should give no roots and no net: %+v", none)
	}
	rw, err := o.PolicyFor(wfcore.CapFSWrite)
	if err != nil {
		t.Fatal(err)
	}
	if len(rw.WritableRoots) != 1 || rw.WritableRoots[0] != "/ws" {
		t.Fatalf("workspace roots = %v", rw.WritableRoots)
	}
	if !rw.NetDenyAll {
		t.Fatal("filesystem caps must not open the network")
	}
	oAllow := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, Workspace: "/ws",
		NetDenyAll: true, NetAllow: []string{"example.com:443"}}
	netP, err := oAllow.PolicyFor(wfcore.CapNetEgress)
	if err != nil {
		t.Fatal(err)
	}
	if netP.NetDenyAll || len(netP.WritableRoots) != 0 {
		t.Fatalf("net caps leaked into fs: %+v", netP)
	}
}

// AC-04: profile off is refused unless approval is yolo.
func TestOffRequiresYolo(t *testing.T) {
	off := wfsandbox.Config{Profile: "off"}
	if err := wfsandbox.ValidateProfile(off, "ask"); wfcore.CodeOf(err) != wfcore.WF6101 {
		t.Fatalf("error = %v, want WF6101", err)
	}
	if err := wfsandbox.ValidateProfile(off, "yolo"); err != nil {
		t.Fatalf("off with yolo refused: %v", err)
	}
	if err := wfsandbox.ValidateProfile(wfsandbox.Config{Profile: "workspace"}, "ask"); err != nil {
		t.Fatalf("workspace profile refused: %v", err)
	}
}

// AC-02: network is denied by default, even when net.allow is empty.
func TestNetDenyAllDefault(t *testing.T) {
	cfg, err := wfsandbox.LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NetDenyAllElse {
		t.Fatal("net should deny everything by default")
	}
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, NetDenyAll: cfg.NetDenyAllElse, Workspace: "/ws"}
	p, _ := o.PolicyFor(wfcore.CapFSWrite | wfcore.CapNetEgress)
	if !p.NetDenyAll {
		t.Fatal("declared net must not bypass deny-all")
	}
}

// AC-04 (property): widening the mask never removes a writable root, and adding
// NetEgress never turns net off when an allowlist is configured.
func TestProptestPolicyIsMonotoneInCaps(t *testing.T) {
	rng := rand.New(rand.NewSource(21))
	profiles := []wfcore.SandboxProfile{wfcore.ProfileReadOnly, wfcore.ProfileWorkspace, wfcore.ProfileDangerFull}
	capsList := []wfcore.CapabilityMask{
		0, wfcore.CapFSWrite, wfcore.CapNetEgress, wfcore.CapFSWrite | wfcore.CapNetEgress,
	}
	for i := 0; i < 200; i++ {
		o := wfsandbox.Options{
			Profile:       profiles[rng.Intn(len(profiles))],
			WritableRoots: []string{"/root"},
			Workspace:     "/ws",
			NetDenyAll:    true,
		}
		base := capsList[rng.Intn(len(capsList))]
		wider := base | capsList[rng.Intn(len(capsList))]
		pb, _ := o.PolicyFor(base)
		pw, _ := o.PolicyFor(wider)
		if len(pw.WritableRoots) < len(pb.WritableRoots) {
			t.Fatalf("widening %v -> %v removed roots: %v -> %v", base, wider, pb.WritableRoots, pw.WritableRoots)
		}
		if pb.NetDenyAll && !wider.Has(wfcore.CapNetEgress) && !pw.NetDenyAll {
			t.Fatal("network opened without NetEgress")
		}
	}
}

// AC-03: a missing or failing backend fails closed and never runs the command.
func TestBackendFailureNeverRunsUnsandboxed(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "should-not-exist.txt")
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, WritableRoots: []string{dir}, NetDenyAll: true}
	sb := wfsandbox.NewForTest(o, nil, &wfcore.WFError{Code: wfcore.WF6102, Op: "sandbox_backend", Msg: "injected"})
	cmd := newTestCmd(target)
	var sawDenied bool
	wfsandbox.WithObserver(sb, func(ev wfcore.CapabilityEvent) {
		if _, ok := ev.(wfcore.SandboxDenied); ok {
			sawDenied = true
		}
	})
	p, err := sb.PolicyFor(wfcore.CapFSWrite)
	if err != nil {
		t.Fatal(err)
	}
	err = sb.Confine(cmd, p)
	if wfcore.CodeOf(err) != wfcore.WF6102 {
		t.Fatalf("error = %v, want WF6102", err)
	}
	if err == nil {
		_ = cmd.Run()
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatal("command ran without confinement")
	}
	if !sawDenied {
		t.Fatal("no SandboxDenied event")
	}
}

func TestLoadConfigRejectsUnknownProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wf.toml")
	if err := os.WriteFile(path, []byte("[sandbox]\nprofile = \"permissive\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := wfsandbox.LoadConfig(path)
	if wfcore.CodeOf(err) != wfcore.WF6100 && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v, want WF6100", err)
	}
}

func BenchmarkConfine(b *testing.B) {
	ws := b.TempDir()
	o := wfsandbox.Options{Profile: wfcore.ProfileWorkspace, WritableRoots: []string{ws}, NetDenyAll: true}
	sb := wfsandbox.NewForTest(o, nil, nil)
	pol, _ := sb.PolicyFor(wfcore.CapFSWrite)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmd := newTestCmd(ws + "/x")
		if err := sb.Confine(cmd, pol); err != nil {
			b.Fatal(err)
		}
	}
}
