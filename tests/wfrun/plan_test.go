package wfrun_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// planSteps scripts: a blocked write, the plan-file write, then exit_plan_mode.
func planSteps(t *testing.T, ws string) []wftestkit.Step {
	t.Helper()
	blocked := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
		`{"path":`+quotePath(filepath.Join(ws, "notes.txt"))+`,"content":"nope"}`))
	planWrite := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "write",
		`{"path":`+quotePath(filepath.Join(ws, "plan.md"))+`,"content":"# Plan\n\nGoal: test\n\n## Steps\n\n- [ ] one\n"}`))
	submit := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c3", "exit_plan_mode", `{}`))
	return []wftestkit.Step{blocked, planWrite, submit}
}

func quotePath(p string) string {
	b, _ := json.Marshal(p)
	return string(b)
}

// AC-305-03: headless --plan without --approve stops at the gate, writes
// nothing outside the plan file, and reports plan_approved=false with exit 0.
func TestRunPlanAwaitingApproval(t *testing.T) {
	ws := t.TempDir()
	steps := append(planSteps(t, ws),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("should not run", "stop", nil)))
	p := wftestkit.StartFakeProvider(t, steps...)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", ws)

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "p1")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "plan it", SessionID: "p1", Plan: true}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitPlanAwaitingApproval {
		t.Fatalf("exit = %s, want plan_awaiting_approval", resp.Exit)
	}
	if resp.PlanApproved == nil || *resp.PlanApproved {
		t.Fatalf("plan_approved = %v, want false", resp.PlanApproved)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal(out.Bytes(), &rr); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out.String())
	}
	if rr.StopReason != wfheadless.StopReasonPlanAwaiting || rr.ExitCode != 0 {
		t.Fatalf("stop/exit = %s/%d", rr.StopReason, rr.ExitCode)
	}
	if rr.PlanApproved == nil || *rr.PlanApproved {
		t.Fatalf("run_result plan_approved = %v", rr.PlanApproved)
	}
	if _, err := os.Stat(filepath.Join(ws, "notes.txt")); !os.IsNotExist(err) {
		t.Fatal("a write outside the plan file must be blocked in plan mode")
	}
	if _, err := os.Stat(filepath.Join(ws, "plan.md")); err != nil {
		t.Fatalf("plan file missing: %v", err)
	}
	// The run ends at the gate: the model never got another request.
	if p.Hits() != 3 {
		t.Fatalf("provider hits = %d, want 3", p.Hits())
	}
}

// With --approve the gate opens and the run continues past the submit.
func TestRunPlanApproved(t *testing.T) {
	ws := t.TempDir()
	steps := planSteps(t, ws)
	steps = append(steps,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c4", "write",
			`{"path":`+quotePath(filepath.Join(ws, "notes.txt"))+`,"content":"implemented"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	p := wftestkit.StartFakeProvider(t, steps...)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", ws)

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "p2")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "plan it", SessionID: "p2", Plan: true, Approve: true}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s, want stop", resp.Exit)
	}
	if resp.PlanApproved == nil || !*resp.PlanApproved {
		t.Fatalf("plan_approved = %v, want true", resp.PlanApproved)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal(out.Bytes(), &rr); err != nil {
		t.Fatal(err)
	}
	if rr.StopReason != wfheadless.StopReasonStop || rr.PlanApproved == nil || !*rr.PlanApproved {
		t.Fatalf("result = %+v", rr)
	}
	data, err := os.ReadFile(filepath.Join(ws, "notes.txt"))
	if err != nil {
		t.Fatalf("approved run did not write: %v", err)
	}
	if strings.TrimSpace(string(data)) != "implemented" {
		t.Fatalf("notes = %q", data)
	}
}

// --plan without the tool.todo plugin is a typed error, never a silent pass.
func TestRunPlanRequiresPlugin(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("x", "stop", nil)))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	// A config that disables the plan plugin still leaves the rest runnable.
	cfg := writeConfigNoPlan(t, p.BaseURL())
	t.Setenv("WF_CONFIG", cfg)

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "p3")
	_, err := run(t, wfcli.HeadlessRequest{Prompt: "plan", SessionID: "p3", Plan: true}, w)
	if err == nil || wfcore.CodeOf(err) != wfcore.WF1005 {
		t.Fatalf("err = %v, want WF1005", err)
	}
}

func writeConfigNoPlan(t *testing.T, baseURL string) string {
	t.Helper()
	body := `[plugins]
preset = "headless"
disable = ["tool.todo"]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = "` + baseURL + `"
model = "fake/model"
api_key_env = "WF_FAKE_KEY"
`
	path := filepath.Join(t.TempDir(), "wf.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
