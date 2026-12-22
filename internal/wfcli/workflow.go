package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsubagent"
	"github.com/crayonlu/wonderful/internal/wfworkflow"
)

// runWorkflow implements `wf workflow validate|run`.
func runWorkflow(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return wfErrOut(stderr, "usage: wf workflow validate|run --file F [--json]")
	}
	cmd := args[0]
	file, jsonOut := "", false
	width := 0
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--file" && i+1 < len(args):
			file = args[i+1]
			i++
		case args[i] == "--json":
			jsonOut = true
		case args[i] == "--max-width" && i+1 < len(args):
			fmt.Sscanf(args[i+1], "%d", &width)
			i++
		default:
			return wfErrOut(stderr, "unknown flag "+args[i])
		}
	}
	if file == "" {
		return wfErrOut(stderr, "--file is required")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintf(stderr, "wf: workflow: %v\n", err)
		return 1
	}
	def, err := wfworkflow.Parse(raw)
	if err != nil {
		fmt.Fprintf(stderr, "wf: workflow: %v\n", err)
		return 1
	}
	eng := wfworkflow.New(wfworkflow.Options{MaxLayerWidth: width, StateDir: workflowStateDir()})
	switch cmd {
	case "validate":
		topo, err := eng.Validate(def)
		if err != nil {
			fmt.Fprintf(stderr, "wf: workflow: %v\n", err)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{
				"name": def.Name, "hash": wfworkflow.GraphHash(def), "layers": topo.Layers, "order": topo.Order,
			})
		} else {
			fmt.Fprintf(stdout, "%s: %d nodes, %d layers, graph %s\n", def.Name, len(def.Nodes), len(topo.Layers), wfworkflow.GraphHash(def))
		}
		return 0
	case "run":
		if HeadlessRun == nil {
			fmt.Fprintln(stderr, "wf: workflow: no headless runner configured")
			return 1
		}
		out, err := eng.Run(context.Background(), def, workflowAgent(def.Name))
		if err != nil {
			fmt.Fprintf(stderr, "wf: workflow: %v\n", err)
			return 1
		}
		if jsonOut {
			writeJSON(stdout, map[string]any{"name": def.Name, "passed": out.Passed, "state": out.State})
		} else {
			fmt.Fprintf(stdout, "%s: passed=%t\n", def.Name, out.Passed)
		}
		if !out.Passed {
			return 1
		}
		return 0
	default:
		return wfErrOut(stderr, "unknown workflow command "+cmd)
	}
}

func workflowStateDir() string {
	if d := os.Getenv("WF_WORKFLOW_DIR"); d != "" {
		return d
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".wonderful", "workflows")
	}
	return ""
}

// workflowAgent runs one node through the headless runner and captures text.
func workflowAgent(workflow string) wfworkflow.Agent {
	return func(ctx context.Context, kind wfsubagent.Kind, name, prompt string) (string, error) {
		var b strings.Builder
		sink := sinkFunc(func(_ context.Context, ev wfcore.AgentEvent) error {
			if d, ok := ev.(wfcore.TextDelta); ok {
				b.WriteString(d.Text)
			}
			return nil
		})
		resp, err := HeadlessRun(ctx, HeadlessRequest{
			Prompt: prompt, SessionID: "wf-" + sanitize(workflow) + "-" + sanitize(name),
			Sink: sink,
		})
		if err != nil {
			return "", err
		}
		if resp.Exit != wfcore.ExitStop {
			return b.String(), fmt.Errorf("node %s ended with %s", name, resp.Exit)
		}
		return b.String(), nil
	}
}

type sinkFunc func(context.Context, wfcore.AgentEvent) error

func (f sinkFunc) OnAgent(ctx context.Context, ev wfcore.AgentEvent) error { return f(ctx, ev) }

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}

func wfErrOut(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: workflow: %s\n", msg)
	return 2
}

var _ = json.Marshal
