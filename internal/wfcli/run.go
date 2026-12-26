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
	// Plan starts the run inside plan mode; Approve grants the gate approval
	// that headless runs cannot get from a human.
	Plan    bool
	Approve bool
	// Attachments are file paths to ingest as images or PDF pages (0207).
	Attachments []string
	// PdfPages selects PDF pages, "N" or "N-M" (1-indexed).
	PdfPages string
	Sink     wfcore.EventSink
	// ApprovalSink, when set, is called for every approval ticket the
	// approval.policy plugin opens during this call (BF-0501-FRONTEND): a
	// frontend (e.g. `wf acp`) surfaces (ticket, kind, target) to a human and
	// calls resolve(true/false) once answered. Without it the run falls back
	// to its existing stdin/headless-default behavior.
	ApprovalSink func(ticket uint64, kind, target string, resolve func(allow bool))
	// Resend redelivers the stored last request instead of starting a turn.
	Resend bool
	// TrustProject lets this run load project-owned resources (0602). Without
	// it the run degrades to read-only tools when .wf/ is present.
	TrustProject bool
}

// HeadlessResponse is the runner's terminal outcome.
type HeadlessResponse struct {
	Exit  wfcore.ExitKind
	Usage wfheadless.Usage
	// PlanApproved is set for plan runs: false means the run stopped at the
	// approval gate.
	PlanApproved *bool
	// AskedUser reports that the turn called ask_user (headless answered with
	// the configured policy). Auto-continue stops on it.
	AskedUser bool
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
	plan, approve := false, false
	trustProject := false
	var attachments []string
	pdfPages := ""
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
		case a == "--attach" && i+1 < len(args):
			attachments = append(attachments, args[i+1])
			i++
		case a == "--pdf-pages" && i+1 < len(args):
			pdfPages = args[i+1]
			i++
		case a == "--plan":
			plan = true
		case a == "--approve":
			approve = true
		case a == "--trust-project":
			trustProject = true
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
		SessionID: sessionID, Plan: plan, Approve: approve,
		Attachments: attachments, PdfPages: pdfPages, Sink: w,
		TrustProject: trustProject,
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		_, _ = w.Result(wfheadless.StopReasonError, wfheadless.Usage{})
		return wfheadless.ExitCode(wfheadless.StopReasonError)
	}
	if resp.PlanApproved != nil {
		w.SetPlanApproved(*resp.PlanApproved)
	}
	res, _ := w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage)
	return res.ExitCode
}
