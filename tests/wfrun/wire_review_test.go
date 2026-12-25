package wfrun_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

func sseChunk(obj string) string { return "data: " + obj + "\n\n" }

func sseChunkDelta(delta string, finish string) string {
	f := "null"
	if finish != "" {
		f = `"` + finish + `"`
	}
	return sseChunk(fmt.Sprintf(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`, delta, f))
}

func withUsage(sse string, prompt, completion int) string {
	usageChunk := sseChunk(fmt.Sprintf(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, prompt, completion, prompt+completion))
	if strings.Contains(sse, "data: [DONE]") {
		return strings.Replace(sse, "data: [DONE]", usageChunk+"data: [DONE]", 1)
	}
	return sse + usageChunk
}

func sseParallelReads() string {
	var b strings.Builder
	b.WriteString(sseChunkDelta(`{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read","arguments":""}},{"index":1,"id":"call_b","type":"function","function":{"name":"read","arguments":""}}]}`, ""))
	b.WriteString(sseChunkDelta(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":"}},{"index":1,"function":{"arguments":"{\"path\":\""}}]}`, ""))
	b.WriteString(sseChunkDelta(`{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\"}"}},{"index":1,"function":{"arguments":"b.txt\"}"}}]}`, ""))
	b.WriteString(sseChunkDelta(`{}`, "tool_calls"))
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// Parallel tool calls with interleaved argument deltas, tool result redaction,
// and cross-process session resume, all inspected by a strict recording proxy.
func TestWireStrictProxyParallelResumeAndRedaction(t *testing.T) {
	secret := "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"
	up := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(sseParallelReads()),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("First answer", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("Resumed answer", "stop", nil)))
	proxy := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)
	sandboxEnv(t, writeConfig(t, proxy.BaseURL()+"/v1"))
	ws := os.Getenv("WF_WORKSPACE")
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("alpha contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "b.txt"), []byte("token is "+secret), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_SESSION_ID", "wire-r")

	for _, prompt := range []string{"read both files", "summarize again"} {
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "wire-r")
		resp, err := run(t, wfcli.HeadlessRequest{Prompt: prompt, SessionID: "wire-r", Retries: 1}, w)
		if err != nil || resp.Exit != wfcore.ExitStop {
			t.Fatalf("run prompt=%q exit=%v err=%v proxyRejections=%v", prompt, resp.Exit, err, rejectedSummaries(proxy))
		}
	}

	proxy.RequireStrictClean(t)
	wftestkit.PersistCaptures(proxy, t.TempDir(), "parallel-resume")

	// Check native tools on every request and system prefix byte-stability.
	bodies := proxy.RequestBodies()
	if len(bodies) != 3 {
		t.Fatalf("expected 3 requests through proxy (2 in turn 1 + 1 in resume), got %d", len(bodies))
	}
	var firstSys string
	for i, body := range bodies {
		var req struct {
			System   string           `json:"system"`
			Messages []map[string]any `json:"messages"`
			Tools    []map[string]any `json:"tools"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		if len(req.Tools) == 0 {
			t.Fatalf("req %d has no native tools", i)
		}
		sys := req.Messages[0]["content"].(string)
		if i == 0 {
			firstSys = sys
		} else if sys != firstSys {
			t.Fatalf("system prefix changed across requests (index %d)", i)
		}
	}

	// Redaction must happen before the request leaves the process: the raw
	// request body for the post-tool model call must not contain the secret.
	joined := string(proxy.RequestBodies()[1])
	if strings.Contains(joined, secret) {
		t.Fatal("raw provider HTTP request leaked secret from read tool result")
	}
	if !strings.Contains(joined, "[REDACTED:") {
		t.Fatalf("expected redaction placeholder on wire: %s", joined[:min(400, len(joined))])
	}
}

func rejectedSummaries(p *wftestkit.RecordingProxy) []string {
	var out []string
	for _, c := range p.Captures() {
		if c.Rejected {
			out = append(out, strings.Join(c.StrictWhy, "; "))
		}
	}
	return out
}

// Schema-invalid tool arguments from the model are handled through registry
// validation/repair without producing malformed tool messages on the wire.
func TestWireStrictProxyInvalidToolArgsStillPair(t *testing.T) {
	badJSON := sseChunkDelta(`{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"unclosed"}}]}`, "tool_calls") + "data: [DONE]\n\n"
	up := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(badJSON),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("recovered", "stop", nil)))
	proxy := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)
	sandboxEnv(t, writeConfig(t, proxy.BaseURL()+"/v1"))
	ws := os.Getenv("WF_WORKSPACE")
	_ = os.WriteFile(filepath.Join(ws, "x.txt"), []byte("hi"), 0o600)

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "inv")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "go", SessionID: "inv", Retries: 0}, w)
	if err != nil || resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit=%v err=%v rejections=%v", resp.Exit, err, rejectedSummaries(proxy))
	}
	proxy.RequireStrictClean(t)
}

// Truncated tool-call batch must fail the calls without executing the tools
// and every request still passes strict pairing checks.
func TestWireStrictProxyLengthTruncatedToolCallNotExecuted(t *testing.T) {
	trunc := sseChunkDelta(`{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"write","arguments":"{\"path\":\"evil.txt\",\"content\":\"partial"}}]}`, "length") + "data: [DONE]\n\n"
	up := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(trunc),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("split into smaller writes", "stop", nil)))
	proxy := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)
	sandboxEnv(t, writeConfig(t, proxy.BaseURL()+"/v1"))
	ws := os.Getenv("WF_WORKSPACE")

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "tr")
	_, err := run(t, wfcli.HeadlessRequest{Prompt: "write", SessionID: "tr", Retries: 0}, w)
	if err != nil {
		t.Fatal(err)
	}
	if _, serr := os.Stat(filepath.Join(ws, "evil.txt")); serr == nil {
		t.Fatal("truncated write tool executed on workspace")
	}
	proxy.RequireStrictClean(t)
}

// Malformed SSE frames must surface an error cleanly and never corrupt the
// session history (next run on the same session still produces valid wire).
func TestWireStrictProxyMalformedSSEThenCleanResume(t *testing.T) {
	up := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep("data: {not-json\n\n"),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("clean", "stop", nil)))
	proxy := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)
	sandboxEnv(t, writeConfig(t, proxy.BaseURL()+"/v1"))

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "sse")
	resp1, _ := run(t, wfcli.HeadlessRequest{Prompt: "first", SessionID: "sse", Retries: 0}, w)
	if resp1.Exit == wfcore.ExitStop {
		t.Fatalf("malformed SSE reported success stop")
	}

	var out2 bytes.Buffer
	w2 := wfheadless.NewWriter(wfheadless.FormatJSON, &out2, "sse")
	resp2, err := run(t, wfcli.HeadlessRequest{Prompt: "retry", SessionID: "sse", Retries: 0}, w2)
	if err != nil || resp2.Exit != wfcore.ExitStop {
		t.Fatalf("resume after malformed SSE failed: %v exit=%v", err, resp2.Exit)
	}
	proxy.RequireStrictClean(t)
}

// Compaction during multi-turn sessions must keep head/summary/tail and
// tool_call/tool_result pairs intact on the real wire.
func TestWireStrictProxyCompactionKeepsToolPairing(t *testing.T) {
	var steps []wftestkit.Step
	for i := 0; i < 16; i++ {
		args, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("printf 'round-%d %s'", i, strings.Repeat("pad ", 900))})
		sse := withUsage(wftestkit.SSEOpenAIToolCall(fmt.Sprintf("c%d", i), "run_shell", string(args)), 2600+i*100, 60)
		steps = append(steps, wftestkit.TextStep(sse))
	}
	summaryStep := wftestkit.TextStep(wftestkit.SSEOpenAIText("SUMMARY_MARKDOWN summary of earlier work", "stop", nil))
	summaryStep.MatchSystem = "Summarise the conversation prefix"
	summaryStep.RepeatLast = true
	steps = append(steps, summaryStep)
	mainRepeat := wftestkit.TextStep(wftestkit.SSEOpenAIText("final summary answer", "stop", nil))
	mainRepeat.RepeatLast = true
	steps = append(steps, mainRepeat)
	up := wftestkit.StartFakeProvider(t, steps...)

	proxy := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)
	cfgPath := writeConfig(t, proxy.BaseURL()+"/v1")
	extra := `
[plugins.options.context.compact]
window_tokens = 2500
tail_keep = 300
reserve_tokens = 200
max_summary_tokens = 1024
`
	if err := os.WriteFile(cfgPath, []byte(readFileString(t, cfgPath)+extra), 0o600); err != nil {
		t.Fatal(err)
	}
	sandboxEnv(t, cfgPath)

	for i := 0; i < 6; i++ {
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "cmp")
		_, err := run(t, wfcli.HeadlessRequest{Prompt: fmt.Sprintf("step %d: inspect things", i), SessionID: "cmp", Retries: 0, MaxTurns: 2}, w)
		if err != nil {
			t.Fatalf("run %d err: %v rejections=%v", i, err, rejectedSummaries(proxy))
		}
	}
	proxy.RequireStrictClean(t)
	wftestkit.PersistCaptures(proxy, t.TempDir(), "compaction-loop")

	sawSummary := false
	for _, body := range proxy.RequestBodies() {
		var req struct {
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, m := range req.Messages {
			if s, ok := m.Content.(string); ok && strings.Contains(s, "<summary>") {
				sawSummary = true
			}
		}
	}
	if !sawSummary {
		t.Fatalf("compaction never triggered across %d proxy requests; bodies=%d", len(proxy.RequestBodies()), len(proxy.RequestBodies()))
	}
}

func readFileString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
