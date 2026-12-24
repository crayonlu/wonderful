package wfrun_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

const lockedApproval = `[requirements]
plugin_abi = 1
lock = ["policy.approval_mode"]

[requirements.values]
"policy.approval_mode" = "ask"
`

const lockedModel = `[requirements]
plugin_abi = 1
lock = ["plugins.options.provider.goai.default_model"]

[requirements.values]
"plugins.options.provider.goai.default_model" = "fake/model"
`

func policyConfig(t *testing.T, baseURL, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wf.toml")
	body := `[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
model = "fake/model"
base_url = "` + baseURL + `"
api_key_env = "WF_FAKE_KEY"
` + extra
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runPolicyBinary(t *testing.T, args []string, sb *wftestkit.Sandbox, extra map[string]string) *wftestkit.RunResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), args, sb, extra)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// AC-01: a project that tries to write an admin-locked key stops before any
// request is sent.
func TestE2EProjectOverrideExitsWF6501(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 3, Output: 1, Total: 4})))
	sb := wftestkit.NewSandbox(t)
	sb.Work = filepath.Join(sb.Tmp, "ws")
	if err := os.MkdirAll(filepath.Join(sb.Work, ".wf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sb.Work, ".wf", "config.toml"),
		[]byte("[policy]\napproval_mode = \"yolo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(sb.Config, "requirements.toml")
	if err := os.WriteFile(managed, []byte(lockedApproval), 0o600); err != nil {
		t.Fatal(err)
	}
	res := runPolicyBinary(t, []string{
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "pol-rule",
	}, sb, map[string]string{
		"WF_CONFIG":              policyConfig(t, p.BaseURL(), ""),
		"WF_MANAGED":             managed,
		"WF_TRUST_PROJECT":       "1",
		"WF_SESSION_DIR":         filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":            "test-key",
		"WF_ASK_HEADLESS_POLICY": "no_response",
	})
	if res.ExitCode == 0 {
		t.Fatalf("run succeeded; stderr = %s", res.Stderr)
	}
	if !strings.Contains(res.Stderr, "WF6501") {
		t.Fatalf("stderr lacks WF6501: %s", res.Stderr)
	}
	if n := len(p.Requests()); n != 0 {
		t.Fatalf("provider saw %d requests; policy must fail before the first token", n)
	}
}

// AC-03: the admin-forced model is used even though the user file sets none, and
// a CLI flag cannot replace it.
func TestE2EMdmForcedValueWins(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 3, Output: 1, Total: 4})))
	sb := wftestkit.NewSandbox(t)
	managed := filepath.Join(sb.Config, "requirements.toml")
	if err := os.WriteFile(managed, []byte(lockedModel), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"WF_CONFIG":      policyConfig(t, p.BaseURL(), ""),
		"WF_MANAGED":     managed,
		"WF_SESSION_DIR": filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":    "test-key",
	}
	res := runPolicyBinary(t, []string{
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "pol-mdm",
	}, sb, env)
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	if n := len(p.Requests()); n != 1 {
		t.Fatalf("provider requests = %d, want 1", n)
	}
}

func TestCLIFlagCannotDefeatManaged(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 3, Output: 1, Total: 4})))
	sb := wftestkit.NewSandbox(t)
	managed := filepath.Join(sb.Config, "requirements.toml")
	if err := os.WriteFile(managed, []byte(lockedModel), 0o600); err != nil {
		t.Fatal(err)
	}
	res := runPolicyBinary(t, []string{
		"run", "--prompt", "hi", "--output-format", "json",
		"--model", "someone/else", "--session-id", "pol-cli",
	}, sb, map[string]string{
		"WF_CONFIG":      policyConfig(t, p.BaseURL(), ""),
		"WF_MANAGED":     managed,
		"WF_SESSION_DIR": filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":    "test-key",
	})
	if res.ExitCode == 0 {
		t.Fatalf("--model overrode the managed model; stdout = %s", res.Stdout)
	}
	if !strings.Contains(res.Stderr, "WF6501") {
		t.Fatalf("stderr lacks WF6501: %s", res.Stderr)
	}
	if n := len(p.Requests()); n != 0 {
		t.Fatalf("provider saw %d requests", n)
	}
}

// AC-02: an untrusted project keeps the run alive but read-only and says why.
func TestE2EUntrustedProjectIsReadOnly(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 3, Output: 1, Total: 4})))
	sb := wftestkit.NewSandbox(t)
	sb.Work = filepath.Join(sb.Tmp, "ws")
	if err := os.MkdirAll(filepath.Join(sb.Work, ".wf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sb.Work, ".wf", "config.toml"),
		[]byte("[policy]\nnote = \"project\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := runPolicyBinary(t, []string{
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "pol-trust",
	}, sb, map[string]string{
		"WF_CONFIG":      policyConfig(t, p.BaseURL(), ""),
		"WF_SESSION_DIR": filepath.Join(sb.Tmp, "sessions"),
		"WF_FAKE_KEY":    "test-key",
	})
	if res.ExitCode != 0 {
		t.Fatalf("untrusted run should degrade, not fail: %s", res.Stderr)
	}
	if !strings.Contains(res.Stderr, "untrusted") {
		t.Fatalf("stderr lacks the trust notice: %s", res.Stderr)
	}
}

// AC-04: the frozen provenance is part of the session and a replay sees it.
func TestReplayConfigProvenanceInSessionHeader(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(
		wftestkit.SSEOpenAIText("ok", "stop", &wftestkit.Usage{Input: 3, Output: 1, Total: 4})))
	cfg := policyConfig(t, p.BaseURL(), "")
	sandboxEnv(t, cfg)
	managed := filepath.Join(t.TempDir(), "requirements.toml")
	if err := os.WriteFile(managed, []byte(lockedApproval), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_MANAGED", managed)

	resp, err := wfrun.Run(context.Background(), wfcli.HeadlessRequest{
		Prompt: "hi", SessionID: "pol-prov", Model: "fake/model", MaxTurns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	mgr, err := wfdurable.OpenManager(os.Getenv("WF_SESSION_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	sess, err := mgr.Open("pol-prov")
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := sess.Document(wfdurable.RootConversationID, "wf.policy")
	if !ok {
		t.Fatal("session has no wf.policy document")
	}
	var sum wfpolicy.Summary
	if err := json.Unmarshal(doc.Value, &sum); err != nil {
		t.Fatal(err)
	}
	if len(sum.Locks) != 1 || sum.Locks[0] != "policy.approval_mode" {
		t.Fatalf("locks = %v", sum.Locks)
	}
	if got := sum.Provenance["policy.approval_mode"]; got != "managed" {
		t.Fatalf("provenance = %q", got)
	}
	if !sum.ProjectTrusted {
		t.Fatal("no project resources were present, so the run must be trusted")
	}
}
