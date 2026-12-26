// Package wfcli: `wf acp` is the terminal entry point for the ACP (Agent
// Client Protocol) server, so an editor can dial a real engine instead of the
// fake provider the 0702 tests use (BF-0702-WFRUN).
package wfcli

import (
	"context"
	"fmt"
	"io"

	"github.com/crayonlu/wonderful/internal/wfacp"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// runAcp speaks ACP JSON-RPC over stdin/stdout until EOF, routing every
// session/prompt through the same HeadlessRun engine wiring `wf run` uses
// (cmd/wf/main.go sets HeadlessRun = wfrun.Run).
func runAcp(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			fmt.Fprintln(stdout, "usage: wf acp  (speaks ACP JSON-RPC over stdin/stdout)")
			return 0
		}
	}
	if HeadlessRun == nil {
		fmt.Fprintln(stderr, "wf: acp: no engine wired")
		return 1
	}
	srv := wfacp.New(acpPrompter)
	if err := srv.Serve(context.Background(), stdin, stdout); err != nil && err != io.EOF {
		fmt.Fprintf(stderr, "wf: acp: %v\n", err)
		return 1
	}
	return 0
}

// acpPrompter adapts HeadlessRun (the same engine entry point `wf run` and
// `wf continue` use) to wfacp.Prompter: one prompt call, its AgentEvents
// forwarded live via emit instead of buffered for a single headless result.
func acpPrompter(ctx context.Context, sessionID, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error) {
	resp, err := HeadlessRun(ctx, HeadlessRequest{
		Prompt:    text,
		SessionID: sessionID,
		Sink:      acpEventSink{emit: emit},
	})
	if err != nil {
		return wfcore.ExitError, err
	}
	return resp.Exit, nil
}

// acpEventSink forwards every engine event straight to the ACP session's
// emit callback, which maps it to a session/update notification.
type acpEventSink struct{ emit func(wfcore.AgentEvent) }

func (s acpEventSink) OnAgent(_ context.Context, ev wfcore.AgentEvent) error {
	s.emit(ev)
	return nil
}
