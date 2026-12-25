package wfrun_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// Parallel tool turn -> process-local run ends -> session reopened from SQLite
// for the next run: the parallel batch must stay ONE assistant message with two
// tool_calls on the wire, matching the pre-restart request byte-for-byte on
// that prefix slice.
func TestResumeAfterParallelToolsKeepsGroupedAssistantOnWire(t *testing.T) {
	c1args := `{"path":"a.txt"}`
	c2args := `{"path":"b.txt"}`
	parallel := sseChunkDelta(`{"tool_calls":[{"index":0,"id":"pa","type":"function","function":{"name":"read","arguments":`+jsonString(c1args)+`}},{"index":1,"id":"pb","type":"function","function":{"name":"read","arguments":`+jsonString(c2args)+`}}]}`, "") +
		sseChunkDelta(`{}`, "tool_calls") + "data: [DONE]\n\n"
	up := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(parallel),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("both read", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("after resume", "stop", nil)))
	proxy := wftestkit.StartRecordingProxy(t, up.BaseURL(), true)
	sandboxEnv(t, writeConfig(t, proxy.BaseURL()+"/v1"))
	ws := os.Getenv("WF_WORKSPACE")
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("alpha"), 0o600)
	_ = os.WriteFile(filepath.Join(ws, "b.txt"), []byte("beta"), 0o600)
	t.Setenv("WF_SESSION_ID", "rp")

	for _, prompt := range []string{"read a and b", "follow up"} {
		var out bytes.Buffer
		w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "rp")
		resp, err := run(t, wfcli.HeadlessRequest{Prompt: prompt, SessionID: "rp", Retries: 0}, w)
		if err != nil || resp.Exit != wfcore.ExitStop {
			t.Fatalf("run err=%v exit=%v rejections=%v", err, resp.Exit, rejectedSummaries(proxy))
		}
	}
	proxy.RequireStrictClean(t)
	wftestkit.PersistCaptures(proxy, t.TempDir(), "resume-parallel")

	bodies := proxy.RequestBodies()
	if len(bodies) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(bodies))
	}
	// Compare the parallel tool-call assistant in run1 req2 and run2 req1.
	extractParallel := func(body []byte) string {
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for i, m := range req.Messages {
			if m["role"] == "assistant" {
				tcs, _ := m["tool_calls"].([]any)
				if len(tcs) == 2 {
					if i+2 >= len(req.Messages) || req.Messages[i+1]["role"] != "tool" || req.Messages[i+2]["role"] != "tool" {
						t.Fatalf("parallel assistant not immediately followed by its two tool results: %+v", req.Messages)
					}
					b, _ := json.Marshal(req.Messages[i : i+3])
					return string(b)
				}
			}
		}
		return ""
	}
	inTurn := extractParallel(bodies[1])
	afterResume := extractParallel(bodies[2])
	if inTurn == "" || afterResume == "" {
		t.Fatalf("grouped parallel assistant missing: inTurn=%q afterResume=%q", inTurn, afterResume)
	}
	if inTurn != afterResume {
		t.Fatalf("replay after reopen differs from live parallel turn:\n live=%s\nreopened=%s", inTurn, afterResume)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
