package wfheadless_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
)

func TestStopReasonExitCodeExhaustive(t *testing.T) {
	cases := map[wfheadless.StopReason]int{
		wfheadless.StopReasonStop: 0, wfheadless.StopReasonError: 1,
		wfheadless.StopReasonBudgetExceeded: 2, wfheadless.StopReasonMaxTurns: 3,
		wfheadless.StopReasonPlanAwaiting: 0, wfheadless.StopReasonInterrupted: 130,
		wfheadless.StopReasonTruncated: 4,
	}
	for _, r := range wfheadless.StopReasons() {
		want, ok := cases[r]
		if !ok {
			t.Fatalf("stop reason %q has no expected exit code; update the table", r)
		}
		if got := wfheadless.ExitCode(r); got != want {
			t.Fatalf("%s -> %d, want %d", r, got, want)
		}
	}
	if len(wfheadless.StopReasons()) != len(cases) {
		t.Fatalf("table has %d reasons, protocol has %d", len(cases), len(wfheadless.StopReasons()))
	}
}

func TestParseOutputFormatRejectsUnknown(t *testing.T) {
	for _, f := range []string{"plain", "json", "stream-json"} {
		if _, err := wfheadless.ParseOutputFormat(f); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if _, err := wfheadless.ParseOutputFormat("xml"); wfcore.CodeOf(err) != wfcore.WF8001 {
		t.Fatalf("err = %v, want WF8001", err)
	}
}

func feed(w *wfheadless.Writer) {
	_ = w.OnAgent(context.Background(), wfcore.StepStarted{Gen: 0})
	_ = w.OnAgent(context.Background(), wfcore.TextDelta{Gen: 0, Text: "hel"})
	_ = w.OnAgent(context.Background(), wfcore.TextDelta{Gen: 0, Text: "lo"})
	_ = w.OnAgent(context.Background(), wfcore.ToolStarted{ID: "t1"})
	_ = w.OnAgent(context.Background(), wfcore.ToolFinished{ID: "t1", OK: true})
	_ = w.OnAgent(context.Background(), wfcore.AgentTurnFinished{Gen: 0, Reason: wfcore.ExitReason{Kind: wfcore.ExitStop}})
}

func TestStreamJSONSeqDenseAndRunResultLast(t *testing.T) {
	var buf bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatStreamJSON, &buf, "sess-1")
	feed(w)
	if _, err := w.Result(wfheadless.StopReasonStop, wfheadless.Usage{InputTokens: 3}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("lines = %d: %s", len(lines), buf.String())
	}
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %d not JSON: %v", i, err)
		}
		if m["schema"] != "wf.event.v1" {
			t.Fatalf("line %d schema = %v", i, m["schema"])
		}
		if int(m["seq"].(float64)) != i {
			t.Fatalf("line %d seq = %v, want %d", i, m["seq"], i)
		}
	}
	var last map[string]any
	_ = json.Unmarshal([]byte(lines[len(lines)-1]), &last)
	if last["type"] != "run_result" || last["stop_reason"] != "stop" || int(last["exit_code"].(float64)) != 0 {
		t.Fatalf("last = %v", last)
	}
}

func TestFormatsAgreeOnTextAndUsage(t *testing.T) {
	usage := wfheadless.Usage{InputTokens: 10, OutputTokens: 5}
	var plain, js, stream bytes.Buffer
	wp := wfheadless.NewWriter(wfheadless.FormatPlain, &plain, "s")
	wj := wfheadless.NewWriter(wfheadless.FormatJSON, &js, "s")
	ws := wfheadless.NewWriter(wfheadless.FormatStreamJSON, &stream, "s")
	feed(wp)
	feed(wj)
	feed(ws)
	rp, _ := wp.Result(wfheadless.StopReasonStop, usage)
	rj, _ := wj.Result(wfheadless.StopReasonStop, usage)
	rs, _ := ws.Result(wfheadless.StopReasonStop, usage)
	if rp.Text != "hello" || rj.Text != rp.Text || rs.Text != rp.Text {
		t.Fatalf("text: %q %q %q", rp.Text, rj.Text, rs.Text)
	}
	if rp.Usage != usage || rj.Usage != usage || rs.Usage != usage {
		t.Fatalf("usage differs")
	}
	if strings.TrimSpace(plain.String()) != "hello" {
		t.Fatalf("plain = %q", plain.String())
	}
	if strings.Count(strings.TrimSpace(js.String()), "\n") != 0 {
		t.Fatalf("json mode emitted multiple lines")
	}
	var obj wfheadless.RunResult
	if err := json.Unmarshal(js.Bytes(), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.ExitCode != wfheadless.ExitCode(wfheadless.StopReasonStop) {
		t.Fatalf("exit code %d", obj.ExitCode)
	}
}

func TestStopReasonFromExit(t *testing.T) {
	cases := map[wfcore.ExitKind]wfheadless.StopReason{
		wfcore.ExitStop: wfheadless.StopReasonStop, wfcore.ExitInterrupted: wfheadless.StopReasonInterrupted,
		wfcore.ExitError: wfheadless.StopReasonError, wfcore.ExitMaxTurns: wfheadless.StopReasonMaxTurns,
		wfcore.ExitBudgetExceeded: wfheadless.StopReasonBudgetExceeded,
	}
	for k, want := range cases {
		if got := wfheadless.StopReasonFromExit(k); got != want {
			t.Fatalf("%s -> %s", k, got)
		}
	}
}
