package wfcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
)

func TestRunRejectsUnknownFormat(t *testing.T) {
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"run", "--prompt", "x", "--output-format", "xml"}, &out, &errb)
	if code == 0 || !strings.Contains(errb.String(), "WF8001") {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
}

func TestRunStreamJSONThroughInjectedRunner(t *testing.T) {
	old := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = old }()
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		_ = req.Sink.OnAgent(ctx, wfcore.StepStarted{Gen: 0})
		_ = req.Sink.OnAgent(ctx, wfcore.TextDelta{Gen: 0, Text: "ok"})
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop, Usage: wfheadless.Usage{InputTokens: 2}}, nil
	}
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"run", "--prompt", "hi", "--output-format", "stream-json", "--session-id", "s1"}, &out, &errb)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	last := map[string]any{}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if last["type"] != "run_result" || last["stop_reason"] != "stop" || int(last["exit_code"].(float64)) != 0 {
		t.Fatalf("last=%v", last)
	}
}

func TestRunMaxTurnsExitCode(t *testing.T) {
	old := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = old }()
	wfcli.HeadlessRun = func(context.Context, wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		return wfcli.HeadlessResponse{Exit: wfcore.ExitMaxTurns}, nil
	}
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"run", "--prompt", "hi", "--output-format", "json"}, &out, &errb)
	if code != 3 {
		t.Fatalf("code=%d want 3", code)
	}
	var r wfheadless.RunResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.StopReason != wfheadless.StopReasonMaxTurns || r.ExitCode != 3 {
		t.Fatalf("result=%+v", r)
	}
}
