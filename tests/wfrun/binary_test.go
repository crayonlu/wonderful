package wfrun_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

var (
	buildOnce sync.Once
	binPath   string
	binErr    error
)

func wfBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "wf-run-e2e-")
		if err != nil {
			binErr = err
			return
		}
		out := filepath.Join(dir, "wf")
		cmd := exec.Command("go", "build", "-o", out, "../../cmd/wf")
		if b, err := cmd.CombinedOutput(); err != nil {
			binErr = &buildErr{err: err, out: string(b)}
			return
		}
		binPath = out
	})
	if binErr != nil {
		t.Fatalf("build wf: %v", binErr)
	}
	return binPath
}

type buildErr struct {
	err error
	out string
}

func (b *buildErr) Error() string { return b.err.Error() + "\n" + b.out }

// runBinary wires the config and sandbox env for one invocation.
func runBinary(t *testing.T, baseURL string, sb *wftestkit.Sandbox, args ...string) *wftestkit.RunResult {
	t.Helper()
	cfg := writeConfig(t, baseURL)
	extra := map[string]string{
		"WF_CONFIG":              cfg,
		"WF_FAKE_KEY":            "test-key",
		"WF_SESSION_DIR":         filepath.Join(sb.Tmp, "sessions"),
		"WF_CREDENTIALS_PATH":    filepath.Join(sb.Config, "credentials.toml"),
		"WF_ASK_HEADLESS_POLICY": "no_response",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), args, sb, extra)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// AC-0701-07: a real process exits with the mapped code, emits valid NDJSON,
// and reports non-zero usage.
func TestBinaryRunJSONUsage(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 9, Output: 2, Total: 11})))
	sb := wftestkit.NewSandbox(t)

	res := runBinary(t, p.BaseURL(), sb,
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "s1")
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal([]byte(res.Stdout), &rr); err != nil {
		t.Fatalf("stdout is not a RunResult: %v\n%s", err, res.Stdout)
	}
	if rr.Text != "pong" || rr.SessionID != "s1" {
		t.Fatalf("result = %+v", rr)
	}
	if rr.StopReason != wfheadless.StopReasonStop || rr.ExitCode != 0 {
		t.Fatalf("stop/exit = %s/%d", rr.StopReason, rr.ExitCode)
	}
	if rr.Usage.TotalTokens == 0 || rr.Usage.InputTokens == 0 {
		t.Fatalf("usage not populated: %+v", rr.Usage)
	}
	if p.Hits() != 1 {
		t.Fatalf("provider hits = %d", p.Hits())
	}
}

// The exit code of the process equals run_result.exit_code for the error path.
func TestBinaryRunQuotaExitCode(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(429, `{"error":{"message":"quota exceeded for this free model","type":"rate_limit_exceeded_error"}}`))
	sb := wftestkit.NewSandbox(t)

	res := runBinary(t, p.BaseURL(), sb,
		"run", "--prompt", "hi", "--output-format", "json", "--session-id", "s2")
	if res.ExitCode != 1 {
		t.Fatalf("exit = %d, want 1 (stderr %s)", res.ExitCode, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "WF2001") {
		t.Fatalf("stderr = %q, want WF2001", res.Stderr)
	}
	if p.Hits() != 1 {
		t.Fatalf("quota must not retry: hits = %d", p.Hits())
	}
}

// A tool loop is bounded by --max-turns and exits 3.
func TestBinaryRunMaxTurnsExit3(t *testing.T) {
	loop := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "read", `{"path":"does-not-exist.txt"}`))
	loop.RepeatLast = true
	p := wftestkit.StartFakeProvider(t, loop)
	sb := wftestkit.NewSandbox(t)

	res := runBinary(t, p.BaseURL(), sb,
		"run", "--prompt", "loop", "--output-format", "json", "--max-turns", "2", "--session-id", "s3")
	if res.ExitCode != 3 {
		t.Fatalf("exit = %d, want 3 (stderr %s)", res.ExitCode, res.Stderr)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal([]byte(res.Stdout), &rr); err != nil {
		t.Fatalf("stdout: %v\n%s", err, res.Stdout)
	}
	if rr.StopReason != wfheadless.StopReasonMaxTurns || rr.ExitCode != 3 {
		t.Fatalf("result = %+v", rr)
	}
}

// AC-306-08: a non-TTY run answers ask_user with no_response, publishes the
// event pair, and does not hang.
func TestBinaryAskNonTTYDoesNotBlock(t *testing.T) {
	ask := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "ask_user",
		`{"questions":[{"id":"q1","question":"proceed?","options":[{"label":"yes"},{"label":"no"}]}]}`))
	done := wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil))
	p := wftestkit.StartFakeProvider(t, ask, done)
	sb := wftestkit.NewSandbox(t)

	res := runBinary(t, p.BaseURL(), sb,
		"run", "--prompt", "go", "--output-format", "stream-json", "--session-id", "s4")
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	for _, want := range []string{`"type":"question_asked"`, `"type":"question_answered"`, `"outcome":"no_response"`} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("stream missing %s:\n%s", want, res.Stdout)
		}
	}
	if p.Hits() != 2 {
		t.Fatalf("provider hits = %d, want 2", p.Hits())
	}
}

func TestBinaryRunMissingPrompt(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("x", "stop", nil)))
	sb := wftestkit.NewSandbox(t)
	res := runBinary(t, p.BaseURL(), sb, "run", "--output-format", "json")
	if res.ExitCode == 0 {
		t.Fatal("missing prompt must fail")
	}
	if !strings.Contains(res.Stderr, "WF8003") {
		t.Fatalf("stderr = %q, want WF8003", res.Stderr)
	}
}

// AC-305-03: the real binary stops at the plan gate with exit 0 and an explicit
// plan_approved flag.
func TestBinaryRunPlanAwaitingApproval(t *testing.T) {
	sb := wftestkit.NewSandbox(t)
	ws := filepath.Join(sb.Tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	blocked := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
		`{"path":`+quotePath(filepath.Join(ws, "notes.txt"))+`,"content":"nope"}`))
	planWrite := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "write",
		`{"path":`+quotePath(filepath.Join(ws, "plan.md"))+`,"content":"# Plan\n\nGoal: test\n"}`))
	submit := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c3", "exit_plan_mode", `{}`))
	p := wftestkit.StartFakeProvider(t, blocked, planWrite, submit)

	res := runBinaryAt(t, p.BaseURL(), sb, ws,
		"run", "--prompt", "plan it", "--plan", "--output-format", "json", "--session-id", "bp1")
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal([]byte(res.Stdout), &rr); err != nil {
		t.Fatalf("stdout: %v\n%s", err, res.Stdout)
	}
	if rr.StopReason != wfheadless.StopReasonPlanAwaiting {
		t.Fatalf("stop = %s", rr.StopReason)
	}
	if rr.PlanApproved == nil || *rr.PlanApproved {
		t.Fatalf("plan_approved = %v, want false", rr.PlanApproved)
	}
	if _, err := os.Stat(filepath.Join(ws, "notes.txt")); !os.IsNotExist(err) {
		t.Fatal("plan mode must block writes outside the plan file")
	}
}

func TestBinaryRunPlanApproved(t *testing.T) {
	sb := wftestkit.NewSandbox(t)
	ws := filepath.Join(sb.Tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	planWrite := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write",
		`{"path":`+quotePath(filepath.Join(ws, "plan.md"))+`,"content":"# Plan\n\nGoal: test\n"}`))
	submit := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "exit_plan_mode", `{}`))
	implement := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c3", "write",
		`{"path":`+quotePath(filepath.Join(ws, "notes.txt"))+`,"content":"implemented"}`))
	done := wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil))
	p := wftestkit.StartFakeProvider(t, planWrite, submit, implement, done)

	res := runBinaryAt(t, p.BaseURL(), sb, ws,
		"run", "--prompt", "plan it", "--plan", "--approve", "--output-format", "json", "--session-id", "bp2")
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, stderr = %s", res.ExitCode, res.Stderr)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal([]byte(res.Stdout), &rr); err != nil {
		t.Fatal(err)
	}
	if rr.StopReason != wfheadless.StopReasonStop || rr.PlanApproved == nil || !*rr.PlanApproved {
		t.Fatalf("result = %+v", rr)
	}
	if _, err := os.Stat(filepath.Join(ws, "notes.txt")); err != nil {
		t.Fatalf("approved run did not write: %v", err)
	}
}

// runBinaryAt is runBinary with an explicit workspace.
func runBinaryAt(t *testing.T, baseURL string, sb *wftestkit.Sandbox, ws string, args ...string) *wftestkit.RunResult {
	t.Helper()
	cfg := writeConfig(t, baseURL)
	extra := map[string]string{
		"WF_CONFIG":              cfg,
		"WF_FAKE_KEY":            "test-key",
		"WF_SESSION_DIR":         filepath.Join(sb.Tmp, "sessions"),
		"WF_CREDENTIALS_PATH":    filepath.Join(sb.Config, "credentials.toml"),
		"WF_ASK_HEADLESS_POLICY": "no_response",
		"WF_WORKSPACE":           ws,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), args, sb, extra)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
