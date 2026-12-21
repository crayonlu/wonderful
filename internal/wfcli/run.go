package wfcli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
)

// HeadlessRequest is one `wf run` invocation handed to the injected runner.
type HeadlessRequest struct {
	Prompt    string
	Model     string
	MaxTurns  int
	Retries   int
	SessionID string
	Sink      wfcore.EventSink
}

// HeadlessResponse is the runner's terminal outcome.
type HeadlessResponse struct {
	Exit  wfcore.ExitKind
	Usage wfheadless.Usage
}

// HeadlessRun is the injection point for the actual provider/engine wiring.
// A nil value makes `wf run` emit an error result.
var HeadlessRun func(ctx context.Context, req HeadlessRequest) (HeadlessResponse, error)

// newSessionID labels a run that did not pass --session-id.
func newSessionID() string {
	return fmt.Sprintf("sess-%d", time.Now().UTC().UnixNano())
}

func runRun(args []string, stdout, stderr io.Writer) int {
	var prompt, formatStr, sessionID, model string
	maxTurns := 0
	retries := 2
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "--prompt" || a == "-p") && i+1 < len(args):
			prompt = args[i+1]
			i++
		case a == "--output-format" && i+1 < len(args):
			formatStr = args[i+1]
			i++
		case a == "--session-id" && i+1 < len(args):
			sessionID = args[i+1]
			i++
		case a == "--model" && i+1 < len(args):
			model = args[i+1]
			i++
		case a == "--max-turns" && i+1 < len(args):
			fmt.Sscanf(args[i+1], "%d", &maxTurns)
			i++
		case a == "--retries" && i+1 < len(args):
			fmt.Sscanf(args[i+1], "%d", &retries)
			i++
		case strings.HasPrefix(a, "--prompt="):
			prompt = strings.TrimPrefix(a, "--prompt=")
		case strings.HasPrefix(a, "--output-format="):
			formatStr = strings.TrimPrefix(a, "--output-format=")
		}
	}
	if formatStr == "" {
		formatStr = string(wfheadless.FormatPlain)
	}
	format, err := wfheadless.ParseOutputFormat(formatStr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if sessionID == "" {
		sessionID = newSessionID()
	}
	w := wfheadless.NewWriter(format, stdout, sessionID)
	if HeadlessRun == nil {
		_, _ = w.Result(wfheadless.StopReasonError, wfheadless.Usage{})
		return wfheadless.ExitCode(wfheadless.StopReasonError)
	}
	resp, err := HeadlessRun(context.Background(), HeadlessRequest{
		Prompt: prompt, Model: model, MaxTurns: maxTurns, Retries: retries,
		SessionID: sessionID, Sink: w,
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		_, _ = w.Result(wfheadless.StopReasonError, wfheadless.Usage{})
		return wfheadless.ExitCode(wfheadless.StopReasonError)
	}
	res, _ := w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage)
	return res.ExitCode
}
