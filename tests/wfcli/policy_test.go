package wfcli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
)

const policyRequirements = `[requirements]
plugin_abi = 1
lock = ["policy.approval_mode"]

[requirements.values]
"policy.approval_mode" = "ask"
`

func setupPolicy(t *testing.T) (cfgPath, reqPath string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath = filepath.Join(dir, "wf.toml")
	if err := os.WriteFile(cfgPath, []byte("[plugins]\npreset = \"headless\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reqPath = filepath.Join(dir, "requirements.toml")
	if err := os.WriteFile(reqPath, []byte(policyRequirements), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_CONFIG", cfgPath)
	t.Setenv("WF_MANAGED", reqPath)
	t.Setenv("WF_HOME", filepath.Join(dir, "home"))
	return cfgPath, reqPath
}

// AC-01/AC-04: `wf policy` reports the frozen sources and lock set.
func TestPolicyShowJSON(t *testing.T) {
	setupPolicy(t)
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"policy", "show", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	var sum wfpolicy.Summary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatalf("output is not a Summary: %v\n%s", err, out.String())
	}
	if len(sum.Locks) != 1 || sum.Locks[0] != "policy.approval_mode" {
		t.Fatalf("locks = %v", sum.Locks)
	}
	if got := sum.Provenance["policy.approval_mode"]; got != "managed" {
		t.Fatalf("provenance = %q", got)
	}
	if !sum.ProjectTrusted {
		t.Fatal("no project resources: the run should be trusted")
	}
}

func TestPolicyLocksText(t *testing.T) {
	setupPolicy(t)
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"policy", "locks"}, &out, &errb); code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	if strings.TrimSpace(out.String()) != "policy.approval_mode = ask" {
		t.Fatalf("locks = %q", out.String())
	}
}

// AC-01: a trusted project that writes a locked key makes the CLI fail.
func TestPolicyCLIRejectsProjectOverride(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".wf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".wf", "config.toml"),
		[]byte("[policy]\napproval_mode = \"yolo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	setupPolicy(t)
	t.Setenv("WF_TRUST_PROJECT", "1")

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"policy", "show"}, &out, &errb); code != 1 {
		t.Fatalf("code = %d, want 1; stdout = %s", code, out.String())
	}
	if !strings.Contains(errb.String(), "WF6501") {
		t.Fatalf("stderr = %s", errb.String())
	}
}
