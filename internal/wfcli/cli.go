// Package wfcli implements the `wf` command line (thin layer over wfcore).
package wfcli

import (
	"fmt"
	"io"
	"os"

	"github.com/crayonlu/wonderful/internal/wf"
)

// Stdin is the secret input for `wf credentials add`. It defaults to the process
// stdin; the entry point and tests may replace it.
var Stdin io.Reader = os.Stdin

// Run is the whole CLI. It returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stdout)
		return 0
	}
	switch args[0] {
	case "plugins":
		return runPlugins(args[1:], stdout, stderr)
	case "models":
		return cmdModels(args[1:], stdout)
	case "config":
		return runConfigCommand(args[1:], stdout, stderr)
	case "init":
		return runInit(args[1:], Stdin, stdout, stderr)
	case "credentials":
		return runCredentials(args[1:], Stdin, stdout, stderr)
	case "policy":
		return runPolicy(args[1:], stdout, stderr)
	case "op":
		return runOp(args[1:], stdout, stderr)
	case "run":
		return runRun(args[1:], stdout, stderr)
	case "memory":
		return runMemory(args[1:], stdout, stderr)
	case "skill":
		return runSkill(args[1:], stdout, stderr)
	case "rewind":
		return runRewind(args[1:], stdout, stderr)
	case "usage":
		return runUsage(args[1:], stdout, stderr)
	case "search":
		return runSearch(args[1:], stdout, stderr)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr)
	case "continue":
		return runContinue(args[1:], stdout, stderr)
	case "workflow":
		return runWorkflow(args[1:], stdout, stderr)
	case "schedule":
		return runSchedule(args[1:], stdout, stderr)
	case "mcp":
		return runMcp(args[1:], stdout, stderr)
	case "acp":
		return runAcp(args[1:], Stdin, stdout, stderr)
	case "server":
		return runServer(args[1:], stdout, stderr)
	case "tui":
		return runTui(args[1:], stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "wf %s\n", wf.Version)
		return 0
	case "help", "--help", "-h":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "wf: unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `wf — wonderful agent harness

Usage:
  wf init [--provider KIND] [--model ID] [--base-url URL] [--api-key-env ENV] [--output PATH] [--force] [--non-interactive]
  wf plugins list [--json]
  wf plugins info <id> [--json]
  wf plugins audit [--json]
  wf plugins manifest [--json]
  wf plugins plan [--config FILE] [--json]
  wf plugins graph --json [--config FILE]
  wf plugins check FILE
  wf memory add|read|search|review|reindex|log
  wf skill list|show
  wf rewind list|to|undo
  wf usage [--json] [--day YYYY-MM-DD] [--model NAME]
  wf search [--json] [--cwd DIR] [--rebuild|--no-refresh] QUERY
  wf doctor [--json]
  wf continue [--session-id ID] [--from ID] [--list] [--auto] [--resend] [--dry-run] [--explain]
  wf plugins diff FILE_A FILE_B
  wf models [--json]
  wf config dump [--json] --config FILE
  wf config validate --config FILE
  wf credentials add|list|remove|check
  wf policy show|locks [--json]
  wf op list|describe <id>|call <id> [--args JSON]|serve
  wf run --prompt TEXT [--output-format plain|json|stream-json] [--plan] [--approve] [--attach FILE]
  wf workflow validate|run --file F [--json]
  wf schedule add|list|remove <id>|tick
  wf server [wf-server flags...]
  wf tui [wf-tui flags...]
  wf version

`)
}
