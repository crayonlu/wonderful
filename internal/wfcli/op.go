package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// runOp is the CLI binding for core.control. It never parses slash commands;
// `wf op call turn.submit --args '{"prompt":"/compact"}'` sends the text as-is.
func runOp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: wf op list|describe <id>|call <id> [--args JSON]|serve")
		return 2
	}
	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "list":
		specs := wfcontrol.Ops()
		writeJSON(stdout, map[string]any{
			"control": wfcontrol.ControlSchema,
			"ops":     specs,
		})
		return 0
	case "describe":
		if len(rest) != 1 {
			fmt.Fprintln(stderr, "usage: wf op describe <id>")
			return 2
		}
		s, ok := wfcontrol.SpecOf(rest[0])
		if !ok {
			fmt.Fprintf(stderr, "WF8101: unknown operation %s\n", rest[0])
			return 1
		}
		writeJSON(stdout, s)
		return 0
	case "call":
		return runOpCall(rest, stdout, stderr)
	case "serve":
		return runOpServe(stdout, stderr)
	default:
		fmt.Fprintf(stderr, "wf: op: unknown subcommand %q\n", cmd)
		return 2
	}
}

func runOpCall(args []string, stdout, stderr io.Writer) int {
	var id, raw string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--args":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "--args needs a JSON value")
				return 2
			}
			raw = args[i+1]
			i++
		default:
			if id == "" {
				id = args[i]
			}
		}
	}
	if id == "" {
		fmt.Fprintln(stderr, "usage: wf op call <id> [--args JSON]")
		return 2
	}
	if raw == "" {
		raw = "{}"
	}
	cx := &wfcontrol.ControlCtx{
		Surface: wfcontrol.SurfaceCLI,
		Caps:    wfcore.CapFSWrite | wfcore.CapNetEgress | wfcore.CapProcSpawn | wfcore.CapSecrets,
	}
	wireRealSeams(cx)
	cleanup := attachSessionForOp(cx, stderr)
	defer cleanup()
	res, err := wfcontrol.Dispatch(context.Background(), id, json.RawMessage(raw), cx)
	if err != nil {
		code := wfcore.CodeOf(err)
		if code == "" {
			code = wfcore.WF8100
		}
		writeJSON(stdout, map[string]any{"ok": false, "error": map[string]any{
			"code": string(code), "message": err.Error(),
		}})
		return 1
	}
	writeJSON(stdout, map[string]any{"ok": true, "result": json.RawMessage(res)})
	return 0
}

// attachSessionForOp binds the session named by WF_SESSION_ID when
// WF_SESSION_DIR is set. Without them the ControlCtx runs sessionless, and ops
// that need a session report WF8103 rather than inventing one.
func attachSessionForOp(cx *wfcontrol.ControlCtx, stderr io.Writer) func() {
	dir := os.Getenv("WF_SESSION_DIR")
	if dir == "" {
		return func() {}
	}
	id := os.Getenv("WF_SESSION_ID")
	if id == "" {
		id = "root"
	}
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		fmt.Fprintf(stderr, "wf: op: session manager: %v\n", err)
		return func() {}
	}
	sess, err := mgr.Open(id)
	if err != nil {
		fmt.Fprintf(stderr, "wf: op: open session %s: %v\n", id, err)
		_ = mgr.Close()
		return func() {}
	}
	cx.Session = sess
	cx.Conv = wfdurable.RootConversationID
	return func() {
		_ = sess.Close()
		_ = mgr.Close()
	}
}

func runOpServe(stdout, stderr io.Writer) int {
	cx := &wfcontrol.ControlCtx{
		Surface: wfcontrol.SurfaceSDK,
		Caps:    wfcore.CapFSWrite | wfcore.CapNetEgress | wfcore.CapProcSpawn,
	}
	wireRealSeams(cx)
	if err := wfcontrol.ServeJSONLines(context.Background(), os.Stdin, stdout, func() *wfcontrol.ControlCtx { return cx }); err != nil {
		fmt.Fprintf(stderr, "wf op serve: %v\n", err)
		return 1
	}
	return 0
}
