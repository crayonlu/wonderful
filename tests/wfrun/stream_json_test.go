package wfrun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// D8.1: stream-json must expose the tool lifecycle, not only text deltas.
func TestStreamJSONEmitsToolEvents(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "read", `{"path":"missing.txt"}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", &wftestkit.Usage{Input: 8, Output: 2, Total: 10})),
	)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatStreamJSON, &out, "sj-tools")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
		Prompt: "read the file", SessionID: "sj-tools", Model: "fake/model", MaxTurns: 3, Sink: w,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage); err != nil {
		t.Fatal(err)
	}

	var started, finished bool
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("bad event line %q: %v", line, err)
		}
		switch ev["type"] {
		case "tool_started":
			started = true
			if ev["tool_id"] != "c1" || ev["name"] != "read" {
				t.Fatalf("tool_started payload = %v", ev)
			}
		case "tool_finished":
			finished = true
			if ev["tool_id"] != "c1" || ev["name"] != "read" || ev["ok"] == nil {
				t.Fatalf("tool_finished payload = %v", ev)
			}
		}
	}
	if !started || !finished {
		t.Fatalf("tool lifecycle missing from stream-json (started=%v finished=%v):\n%s", started, finished, out.String())
	}
}
