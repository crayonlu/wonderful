package wfpolicy_test

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, trust bool) (wfconfig.Options, string) {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".wf"), 0o700); err != nil {
		t.Fatal(err)
	}
	o := wfconfig.Options{
		Home: dir, Cwd: ws, Env: map[string]string{}, TrustProject: trust,
		UserFile:     filepath.Join(dir, "user.toml"),
		ProjectFile:  filepath.Join(ws, ".wf", "config.toml"),
		ManagedFiles: []string{filepath.Join(dir, "requirements.toml")},
	}
	return o, dir
}

const lockedRequirements = `[requirements]
plugin_abi = 1
lock = ["policy.approval_mode"]

[requirements.values]
"policy.approval_mode" = "ask"
`

// AC-01: later layers win for ordinary keys, and a lock keeps the managed value.
// The env layer is lowest: a user preset beats WF_PRESET.
func TestMergePrecedenceEnvUserProjectManaged(t *testing.T) {
	o, dir := fixture(t, true)
	names := wfcore.PresetNames()
	if len(names) < 2 {
		t.Fatalf("need two presets, have %v", names)
	}
	o.Env = map[string]string{"WF_PRESET": names[0]}
	write(t, o.UserFile, "[plugins]\npreset = \""+names[1]+"\"\n[policy]\nnote = \"u\"\n")
	write(t, o.ProjectFile, "[policy]\nnote = \"p\"\n")
	write(t, o.ManagedFiles[0], lockedRequirements)

	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
	if err != nil {
		t.Fatal(err)
	}
	if pol.Config.Preset != names[1] {
		t.Fatalf("preset = %q, want user %q over env %q", pol.Config.Preset, names[1], names[0])
	}
	if got, _ := pol.InForce("policy.note"); got != "p" {
		t.Fatalf("project must win over user, got %v", got)
	}
	if got, _ := pol.InForce("policy.approval_mode"); got != "ask" {
		t.Fatalf("managed must win, got %v", got)
	}
	if prov := pol.Provenance()["policy.approval_mode"]; prov.Source != wfconfig.LayerManaged {
		t.Fatalf("locked provenance = %q", prov.Source)
	}
	if len(pol.LockList()) != 1 || pol.LockList()[0] != "policy.approval_mode" {
		t.Fatalf("locks = %v", pol.LockList())
	}
	_ = dir
}

// AC-01: any lower-layer write to a locked key fails, even with the same value.
func TestProjectCannotOverrideLockedKey(t *testing.T) {
	for _, val := range []string{"yolo", "ask"} {
		o, _ := fixture(t, true)
		write(t, o.ProjectFile, "[policy]\napproval_mode = \""+val+"\"\n")
		write(t, o.ManagedFiles[0], lockedRequirements)
		_, err := wfpolicy.Load(wfpolicy.Options{Config: o})
		if wfcore.CodeOf(err) != wfcore.WF6501 {
			t.Fatalf("value %q: error = %v, want WF6501", val, err)
		}
	}
}

// AC-01: a lock with no managed value is a malformed requirements file.
func TestLockWithoutValueIsWF6500(t *testing.T) {
	o, _ := fixture(t, true)
	write(t, o.ManagedFiles[0], "[requirements]\nlock = [\"policy.approval_mode\"]\n")
	if _, err := wfpolicy.Load(wfpolicy.Options{Config: o}); wfcore.CodeOf(err) != wfcore.WF6500 {
		t.Fatalf("error = %v, want WF6500", err)
	}
}

func TestMalformedRequirementsIsWF6500(t *testing.T) {
	cases := map[string]string{
		"bad abi":      "[requirements]\nplugin_abi = 9\n",
		"lock type":    "[requirements]\nlock = \"policy.x\"\n",
		"bad key":      "[requirements]\nlock = [\"policy..x\"]\n",
		"unknown":      "[requirements]\nsurprise = 1\n",
		"values shape": "[requirements]\nvalues = [1]\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			o, _ := fixture(t, true)
			write(t, o.ManagedFiles[0], body)
			if _, err := wfpolicy.Load(wfpolicy.Options{Config: o}); wfcore.CodeOf(err) != wfcore.WF6500 {
				t.Fatalf("error = %v, want WF6500", err)
			}
		})
	}
}

// AC-01: equal inputs produce a byte-identical effective config (determinism).
func TestConformanceMergeIsDeterministic(t *testing.T) {
	o, _ := fixture(t, true)
	write(t, o.UserFile, "[policy]\nb = 2\na = 1\n")
	write(t, o.ManagedFiles[0], lockedRequirements)
	var first []byte
	for i := 0; i < 2; i++ {
		pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
		if err != nil {
			t.Fatal(err)
		}
		path, cleanup, err := pol.WriteEffective()
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		fi, statErr := os.Stat(path)
		cleanup()
		if err != nil {
			t.Fatal(err)
		}
		if statErr != nil {
			t.Fatal(statErr)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("effective config mode = %o", fi.Mode().Perm())
		}
		if i == 0 {
			first = b
			if strings.Contains(string(b), "requirements") {
				t.Fatalf("effective config leaked the policy block:\n%s", b)
			}
			if !strings.Contains(string(b), "approval_mode") {
				t.Fatalf("effective config lost the forced value:\n%s", b)
			}
			continue
		}
		if string(first) != string(b) {
			t.Fatalf("effective config differs:\n%s\n---\n%s", first, b)
		}
	}
}

// AC-02: an untrusted project contributes no values and blocks writes.
func TestConformanceUntrustedLoadsNoResources(t *testing.T) {
	o, _ := fixture(t, false)
	write(t, o.ProjectFile, "[policy]\napproval_mode = \"project\"\n")
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pol.InForce("policy.approval_mode"); ok {
		t.Fatal("untrusted project layer was merged")
	}
	if pol.WritesAllowed() {
		t.Fatal("untrusted project must not allow writes")
	}
	if wfcore.CodeOf(pol.TrustNotice()) != wfcore.WF6503 {
		t.Fatalf("notice = %v", pol.TrustNotice())
	}
	if len(pol.ProjectResources()) == 0 {
		t.Fatal("project resources were not detected")
	}
}

// AC-02: trusting the project loads its values and allows writes.
func TestTrustingProjectLoadsResources(t *testing.T) {
	o, _ := fixture(t, true)
	write(t, o.ProjectFile, "[policy]\napproval_mode = \"project\"\n")
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := pol.InForce("policy.approval_mode"); got != "project" {
		t.Fatalf("trusted project value = %v", got)
	}
	if !pol.WritesAllowed() || pol.TrustNotice() != nil {
		t.Fatal("trusted project must allow writes")
	}
}

// AC-03: TrustedForce mirrors --trust-project for a headless caller: the project
// layer is read and writes are allowed.
func TestTrustedForceOverridesUntrusted(t *testing.T) {
	o, _ := fixture(t, false)
	write(t, o.ProjectFile, "[policy]\napproval_mode = \"project\"\n")
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o, TrustedForce: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := pol.InForce("policy.approval_mode"); got != "project" {
		t.Fatalf("value = %v, want project", got)
	}
	if !pol.WritesAllowed() || pol.TrustNotice() != nil {
		t.Fatal("TrustedForce must lift the write gate")
	}
}

// AC-04: a remote source may not write a locked key and records its risk.
func TestConformanceRemoteCannotWriteLock(t *testing.T) {
	o, _ := fixture(t, true)
	write(t, o.ManagedFiles[0], lockedRequirements)
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
	if err != nil {
		t.Fatal(err)
	}
	bad := wfpolicy.RemoteSource{Label: "control-plane", Risk: wfpolicy.RiskHigh,
		Table: map[string]any{"policy": map[string]any{"approval_mode": "yolo"}}}
	err = pol.MergeRemote(bad)
	if wfcore.CodeOf(err) != wfcore.WF6501 {
		t.Fatalf("error = %v, want WF6501", err)
	}
	if got := pol.Remote(); len(got) != 1 || got[0].Risk != wfpolicy.RiskHigh {
		t.Fatalf("remote record = %+v", got)
	}
	ok := wfpolicy.RemoteSource{Label: "control-plane", Risk: wfpolicy.RiskHigh,
		Table: map[string]any{"policy": map[string]any{"note": "remote"}}}
	if err := pol.MergeRemote(ok); err != nil {
		t.Fatal(err)
	}
	if prov := pol.Provenance()["policy.note"]; prov.Source != wfconfig.LayerRemote {
		t.Fatalf("remote provenance = %q", prov.Source)
	}
}

func TestRemoteRequiresLabelAndRisk(t *testing.T) {
	o, _ := fixture(t, true)
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
	if err != nil {
		t.Fatal(err)
	}
	if err := pol.MergeRemote(wfpolicy.RemoteSource{Table: map[string]any{}}); wfcore.CodeOf(err) != wfcore.WF6500 {
		t.Fatalf("error = %v, want WF6500", err)
	}
}

// AC-01/AC-03 (property): a locked key is either rejected or managed-owned.
func TestProptestLockedKeysOnlyManaged(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 200; i++ {
		o, _ := fixture(t, true)
		locked := rng.Intn(2) == 0
		lower := rng.Intn(2) == 0
		managedValue := fmt.Sprintf("v%d", rng.Intn(5))
		lowerValue := fmt.Sprintf("v%d", rng.Intn(5))

		if lower {
			write(t, o.UserFile, "[policy]\napproval_mode = \""+lowerValue+"\"\n")
		}
		if locked {
			write(t, o.ManagedFiles[0], "[requirements]\nlock = [\"policy.approval_mode\"]\n"+
				"[requirements.values]\n\"policy.approval_mode\" = \""+managedValue+"\"\n")
		} else if !lower && rng.Intn(2) == 0 {
			// Without a lock, a managed value is a 0002 pin: setting it in a lower
			// layer is WF1011, which is a different criterion.
			write(t, o.ManagedFiles[0], "[policy]\napproval_mode = \""+managedValue+"\"\n")
		}

		pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
		if locked && lower {
			if wfcore.CodeOf(err) != wfcore.WF6501 {
				t.Fatalf("iteration %d: locked+lower error = %v, want WF6501", i, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		if !locked {
			continue
		}
		got, ok := pol.InForce("policy.approval_mode")
		if !ok || got != managedValue {
			t.Fatalf("iteration %d: value = %v, want %s", i, got, managedValue)
		}
		if prov := pol.Provenance()["policy.approval_mode"]; prov.Source != wfconfig.LayerManaged {
			t.Fatalf("iteration %d: provenance = %q", i, prov.Source)
		}
	}
}

// The auditable summary must not leak absolute paths for managed sources.
func TestAuditableManagedHasNoPath(t *testing.T) {
	o, dir := fixture(t, true)
	write(t, o.ManagedFiles[0], lockedRequirements)
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: o})
	if err != nil {
		t.Fatal(err)
	}
	sum := pol.Auditable()
	if sum.Locks[0] != "policy.approval_mode" {
		t.Fatalf("locks = %v", sum.Locks)
	}
	if got := sum.Provenance["policy.approval_mode"]; got != "managed" {
		t.Fatalf("provenance = %q, want managed (no path)", got)
	}
	allowed := map[string]bool{"env": true, "user": true, "project": true, "managed": true, "remote": true}
	for key, layer := range sum.Provenance {
		if !allowed[layer] || strings.Contains(layer, "/") {
			t.Fatalf("provenance for %s = %q; the audit record must hold layer names only", key, layer)
		}
	}
	_ = dir
}

func BenchmarkMerge(b *testing.B) {
	dir := b.TempDir()
	o := wfconfig.Options{
		Home: dir, Cwd: dir, Env: map[string]string{}, TrustProject: true,
		UserFile:     filepath.Join(dir, "user.toml"),
		ManagedFiles: []string{filepath.Join(dir, "requirements.toml")},
	}
	body := "[policy]\nnote = \"u\"\n"
	if err := os.WriteFile(o.UserFile, []byte(body), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(o.ManagedFiles[0], []byte(lockedRequirements), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := wfpolicy.Load(wfpolicy.Options{Config: o}); err != nil {
			b.Fatal(err)
		}
	}
}
