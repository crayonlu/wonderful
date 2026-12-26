package wfrun_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// BF-0601-EVENTS: the seven hook events that had no upstream producer are now
// fired end-to-end from real runs: PostToolUseFailure from the tool seam,
// Notification from ask_user, TaskCreated/TaskCompleted/TeammateIdle from the
// team board, SubagentStart/SubagentStop from the subagent runtime.

func hooksConfigWith(t *testing.T, baseURL string, enable []string, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wf.toml")
	quoted := make([]string, len(enable))
	for i, e := range enable {
		quoted[i] = `"` + e + `"`
	}
	body := `[plugins]
preset = "headless"
enable = [` + strings.Join(quoted, ", ") + `]

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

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

func hookLogBody(path string) string {
	return strings.ReplaceAll(path, `\`, `\\`)
}

func readHookLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("hook log %s: %v", path, err)
	}
	return string(b)
}

func TestE2EPostToolUseFailureFires(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.txt")
	failLog := filepath.Join(t.TempDir(), "failure.jsonl")
	okLog := filepath.Join(t.TempDir(), "post.jsonl")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "read", `{"path":"`+missing+`"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)))
	sandboxEnv(t, hooksConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t, `{"hooks":{`+
		`"PostToolUseFailure":[{"matcher":"^read$","command":"cat >> '`+hookLogBody(failLog)+`'"}],`+
		`"PostToolUse":[{"matcher":".*","command":"cat >> '`+hookLogBody(okLog)+`'"}]}}`))

	resp, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "read it", SessionID: "hook-ptf", Model: "fake/model", MaxTurns: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	body := readHookLog(t, failLog)
	if !strings.Contains(body, `"hook_event_name":"PostToolUseFailure"`) || !strings.Contains(body, `"tool_name":"read"`) {
		t.Fatalf("PostToolUseFailure payload = %s", body)
	}
	if b, err := os.ReadFile(okLog); err == nil && strings.TrimSpace(string(b)) != "" {
		t.Fatalf("PostToolUse fired for a failed call: %s", b)
	}
}

func TestE2ENotificationFiresOnAskUser(t *testing.T) {
	dir := t.TempDir()
	notifyLog := filepath.Join(t.TempDir(), "notify.jsonl")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "ask_user",
			`{"questions":[{"id":"q1","question":"Deploy now?"}]}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)))
	sandboxEnv(t, hooksConfig(t, p.BaseURL()))
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t,
		`{"hooks":{"Notification":[{"command":"cat >> '`+hookLogBody(notifyLog)+`'"}]}}`))

	resp, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "ask", SessionID: "hook-notify", Model: "fake/model", MaxTurns: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	body := readHookLog(t, notifyLog)
	for _, want := range []string{`"hook_event_name":"Notification"`, `"kind":"question"`, `"message":"Deploy now?"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("Notification payload missing %s: %s", want, body)
		}
	}
}

func TestE2ETeamBoardHooksFire(t *testing.T) {
	dir := t.TempDir()
	boardLog := filepath.Join(t.TempDir(), "board.jsonl")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "team_task_create", `{"subject":"ship it"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "team_task_update",
			`{"id":"task-1","expected_revision":1,"action":"reassign","to":"worker-1"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c3", "team_task_update",
			`{"id":"task-1","expected_revision":2,"action":"complete"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)))
	sandboxEnv(t, hooksConfigWith(t, p.BaseURL(),
		[]string{"hooks.claude-compat", "team.taskboard"},
		"[plugins.options.team.taskboard]\nmembers = [\"worker-1\"]\n"))
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t, `{"hooks":{`+
		`"TaskCreated":[{"command":"cat >> '`+hookLogBody(boardLog)+`'"}],`+
		`"TaskCompleted":[{"command":"cat >> '`+hookLogBody(boardLog)+`'"}],`+
		`"TeammateIdle":[{"command":"cat >> '`+hookLogBody(boardLog)+`'"}]}}`))

	resp, err := runHooked(t, wfcli.HeadlessRequest{
		Prompt: "plan it", SessionID: "hook-board", Model: "fake/model", MaxTurns: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	body := readHookLog(t, boardLog)
	for _, want := range []string{
		`"hook_event_name":"TaskCreated"`, `"task_id":"task-1"`, `"subject":"ship it"`,
		`"hook_event_name":"TaskCompleted"`,
		`"hook_event_name":"TeammateIdle"`, `"teammate":"worker-1"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("team board hook log missing %s: %s", want, body)
		}
	}
}

func TestE2ESubagentHooksFire(t *testing.T) {
	dir := t.TempDir()
	subLog := filepath.Join(t.TempDir(), "subagent.jsonl")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "spawn_task",
			`{"prompt":"child work","name":"kid","kind":"explore"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)))
	sandboxEnv(t, hooksConfigWith(t, p.BaseURL(), []string{"hooks.claude-compat", "subagent.inproc"}, ""))
	t.Setenv("WF_WORKSPACE", dir)
	t.Setenv("WF_HOOKS_CONFIG", writeHooks(t, `{"hooks":{`+
		`"SubagentStart":[{"command":"cat >> '`+hookLogBody(subLog)+`'"}],`+
		`"SubagentStop":[{"command":"cat >> '`+hookLogBody(subLog)+`'"}]}}`))

	// The nested headless run of the subagent is stubbed so the test stays
	// deterministic and does not race the fake provider's step queue.
	prev := wfcli.HeadlessRun
	wfcli.HeadlessRun = func(context.Context, wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
	}
	defer func() { wfcli.HeadlessRun = prev }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
		Prompt: "delegate", SessionID: "hook-sub", Model: "fake/model", MaxTurns: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	// SubagentStop is emitted asynchronously when the child goroutine settles.
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, _ := os.ReadFile(subLog)
		s := string(b)
		if strings.Contains(s, `"hook_event_name":"SubagentStart"`) &&
			strings.Contains(s, `"hook_event_name":"SubagentStop"`) {
			if !strings.Contains(s, `"name":"kid"`) || !strings.Contains(s, `"stop_reason":"completed"`) {
				t.Fatalf("subagent hook payload = %s", s)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("subagent hooks did not fire: %s", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
