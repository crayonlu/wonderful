package wfrun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zendev-sh/goai/provider"

	_ "github.com/crayonlu/wonderful/internal/plugins/all"
	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// writeConfig points the provider plugin at the fake server.
func writeConfig(t *testing.T, baseURL string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "wf.toml")
	body := fmt.Sprintf(`[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "fake/model"

[plugins.options.provider.goai.providers.fake]
kind = "openai"
base_url = %q
model = "fake/model"
api_key_env = "WF_FAKE_KEY"
`, baseURL)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// sandboxEnv isolates one run: config, key, session db, credentials.
func sandboxEnv(t *testing.T, cfgPath string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("WF_CONFIG", cfgPath)
	t.Setenv("WF_FAKE_KEY", "test-key")
	t.Setenv("WF_SESSION_DIR", filepath.Join(dir, "sessions"))
	t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(dir, "credentials.toml"))
	t.Setenv("WF_USAGE_LEDGER", filepath.Join(dir, "usage.sqlite"))
	t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
	// Isolate prompt discovery from the repository's own instruction files.
	t.Setenv("WF_WORKSPACE", t.TempDir())
	// A sandboxed HOME keeps ~/.claude/settings.json and ~/.wf out of tests.
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("WF_HOOKS_CONFIG", "")
	wfprovider.ResetModelsForTest()
	t.Cleanup(wfprovider.ResetModelsForTest)
}

func run(t *testing.T, req wfcli.HeadlessRequest, w *wfheadless.Writer) (wfcli.HeadlessResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req.Sink = w
	resp, err := wfrun.Run(ctx, req)
	if err == nil {
		if resp.PlanApproved != nil {
			w.SetPlanApproved(*resp.PlanApproved)
		}
		_, _ = w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage)
	}
	return resp, err
}

// A headless run goes through the real graph: provider, engine, durable
// session, tools.
func TestRunExecutesOneTurn(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 9, Output: 2, Total: 11})))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "s1")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "hi", SessionID: "s1"}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if resp.Usage.InputTokens != 9 || resp.Usage.OutputTokens != 2 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal(out.Bytes(), &rr); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out.String())
	}
	if rr.Text != "pong" || rr.SessionID != "s1" {
		t.Fatalf("result = %+v", rr)
	}
	if rr.StopReason != wfheadless.StopReasonStop || rr.ExitCode != 0 {
		t.Fatalf("stop/exit = %s/%d", rr.StopReason, rr.ExitCode)
	}
	if rr.Usage.TotalTokens != 11 {
		t.Fatalf("usage total = %d, want 11", rr.Usage.TotalTokens)
	}
	if p.Hits() != 1 {
		t.Fatalf("provider hits = %d", p.Hits())
	}
	if !strings.Contains(string(p.Bodies()[0]), `"role":"user"`) {
		t.Fatalf("prompt missing from request: %s", p.Bodies()[0])
	}
}

// The durable conversation resumes: a second run with the same id sees the
// first turn in its request.
func TestRunResumesSameSession(t *testing.T) {
	ok := func(text string) wftestkit.Step {
		return wftestkit.TextStep(wftestkit.SSEOpenAIText(text, "stop", nil))
	}
	p := wftestkit.StartFakeProvider(t, ok("one"), ok("two"))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_SESSION_ID", "s2")

	for _, want := range []string{"one", "two"} {
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "s2")
		resp, err := run(t, wfcli.HeadlessRequest{Prompt: "again", SessionID: "s2"}, w)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Exit != wfcore.ExitStop {
			t.Fatalf("exit = %s", resp.Exit)
		}
		if got := strings.TrimSpace(out.String()); got != want {
			t.Fatalf("text = %q, want %q", got, want)
		}
	}
	bodies := p.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
	// Runtime-context pinned first + two real user prompts on wire.
	if got := strings.Count(bodies[1], `"role":"user"`); got != 3 {
		t.Fatalf("second request user messages = %d, want 3 (context + 2 prompts): %s", got, bodies[1])
	}
	if strings.Count(bodies[1], `\u003cruntime-context\u003e`) != 1 {
		t.Fatalf("expected exactly one runtime-context block: %s", bodies[1])
	}
	var decoded struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(bodies[1]), &decoded); err != nil {
		t.Fatal(err)
	}
	lastUser := ""
	for _, m := range decoded.Messages {
		if m.Role == "user" {
			lastUser = m.Content
		}
	}
	if lastUser != "again" {
		t.Fatalf("last user message = %q, want real prompt %q", lastUser, "again")
	}
	if strings.Count(bodies[1], `\u003cruntime-context\u003e`) != 1 || !strings.Contains(bodies[1], `"content":"one"`) {
		t.Fatalf("second request lost history or kept stale runtime-context: %s", bodies[1])
	}
}

// AC-306-08: ask_user under a non-interactive run answers immediately with
// no_response, publishes the pair, and the turn continues.
func TestAskUnderHeadlessRun(t *testing.T) {
	ask := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "ask_user",
		`{"questions":[{"id":"q1","question":"proceed?","options":[{"label":"yes"},{"label":"no"}]}]}`))
	done := wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil))
	p := wftestkit.StartFakeProvider(t, ask, done)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatStreamJSON, &out, "s3")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "go", SessionID: "s3"}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if !resp.AskedUser {
		t.Fatal("AskedUser is false after ask_user ran")
	}
	stream := out.String()
	for _, want := range []string{`"type":"question_asked"`, `"type":"question_answered"`, `"outcome":"no_response"`, `"type":"run_result"`} {
		if !strings.Contains(stream, want) {
			t.Fatalf("stream missing %s:\n%s", want, stream)
		}
	}
	if p.Hits() != 2 {
		t.Fatalf("provider hits = %d, want 2 (question then answer)", p.Hits())
	}
}

// A model that keeps calling tools stops at the turn budget with max_turns.
func TestRunMaxTurns(t *testing.T) {
	loop := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "read", `{"path":"does-not-exist.txt"}`))
	loop.RepeatLast = true
	p := wftestkit.StartFakeProvider(t, loop)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "s4")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "loop", SessionID: "s4", MaxTurns: 2}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitMaxTurns {
		t.Fatalf("exit = %s, want max_turns", resp.Exit)
	}
	var rr wfheadless.RunResult
	if err := json.Unmarshal(out.Bytes(), &rr); err != nil {
		t.Fatal(err)
	}
	if rr.StopReason != wfheadless.StopReasonMaxTurns || rr.ExitCode != 3 {
		t.Fatalf("result = %+v", rr)
	}
}

// A provider failure is a typed error, not a panic.
func TestRunProviderError(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.StatusStep(429, `{"error":{"message":"quota exceeded for this free model","type":"rate_limit_exceeded_error"}}`))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "s5")
	_, err := run(t, wfcli.HeadlessRequest{Prompt: "hi", SessionID: "s5"}, w)
	if err == nil {
		t.Fatal("expected an error")
	}
	if wfcore.CodeOf(err) != wfcore.WF2001 {
		t.Fatalf("code = %v, want WF2001", wfcore.CodeOf(err))
	}
	if p.Hits() != 1 {
		t.Fatalf("quota must not retry: hits = %d", p.Hits())
	}
}

// BF-D1.1: what the provider received is exactly what the durable log
// reproduces on reopen. Both sides are projected to the same role/text/tool
// signature, because goai owns the final wire encoding.
func TestReplayEqualsRecordedRequest(t *testing.T) {
	toolStep := wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "read", `{"path":"a.txt"}`))
	done := wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil))
	p := wftestkit.StartFakeProvider(t, toolStep, done)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_SESSION_ID", "s6")

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "s6")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "read it", SessionID: "s6"}, w)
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
	sess, err := mgr.Open("s6")
	if err != nil {
		t.Fatal(err)
	}
	ctxMsgs, err := sess.Context(wfdurable.RootConversationID)
	if err != nil {
		t.Fatal(err)
	}
	replayed := canonicalSignatures(ctxMsgs)

	bodies := p.Bodies()
	if len(bodies) == 0 {
		t.Fatal("no requests recorded")
	}
	sent := wireSignatures(t, bodies[len(bodies)-1])
	// The recorded request is the committed history at that moment; the log
	// then gains the assistant message the request produced, so it is a prefix.
	if len(sent) > len(replayed) {
		t.Fatalf("sent %d messages, replayed only %d", len(sent), len(replayed))
	}
	for i := range sent {
		if sent[i] != replayed[i] {
			t.Fatalf("message %d differs: sent %q, replayed %q", i, sent[i], replayed[i])
		}
	}
}

// canonicalSignatures runs the durable context through the same ToGoAIMessages
// grouping used on the wire, then projects it to role/text/tool markers.
func canonicalSignatures(msgs []message.Message) []string {
	wire, err := message.ToGoAIMessages(msgs)
	if err != nil {
		return []string{"ERR:" + err.Error()}
	}
	return goaiSignatures(wire)
}

func goaiSignatures(wire []provider.Message) []string {
	var out []string
	for _, m := range wire {
		switch m.Role {
		case provider.RoleUser:
			var parts []string
			for _, p := range m.Content {
				if p.Type == provider.PartText {
					parts = append(parts, p.Text)
				}
			}
			out = append(out, "user:"+strings.Join(parts, "\n"))
		case provider.RoleAssistant:
			var texts, calls []string
			for _, p := range m.Content {
				switch p.Type {
				case provider.PartText:
					texts = append(texts, p.Text)
				case provider.PartToolCall:
					calls = append(calls, "call:"+p.ToolCallID+":"+p.ToolName)
				}
			}
			if len(texts) > 0 {
				out = append(out, "assistant:"+strings.Join(texts, "\n"))
			}
			out = append(out, calls...)
		case provider.RoleTool:
			for _, p := range m.Content {
				if p.Type == provider.PartToolResult {
					out = append(out, "result:"+p.ToolCallID)
				}
			}
		}
	}
	return out
}

func textOf(blocks []message.Content) string {
	var b strings.Builder
	for _, c := range blocks {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

func assistantText(a message.ItemAssistant) string {
	var b strings.Builder
	for _, c := range a.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// wireSignatures projects an OpenAI chat-completions body the same way.
func wireSignatures(t *testing.T, body string) []string {
	t.Helper()
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
			Tools   []struct {
				ID       string `json:"id"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tool_calls"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("request body: %v", err)
	}
	var out []string
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			continue
		case "user":
			out = append(out, "user:"+m.Content)
		case "assistant":
			if m.Content != "" {
				out = append(out, "assistant:"+m.Content)
			}
			for _, tc := range m.Tools {
				out = append(out, "call:"+tc.ID+":"+tc.Function.Name)
			}
		case "tool":
			out = append(out, "result:"+m.ToolCallID)
		}
	}
	return out
}
