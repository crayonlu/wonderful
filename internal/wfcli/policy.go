package wfcli

import (
	"fmt"
	"io"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
)

// runPolicy exposes the frozen pre-graph policy: which layers were read, what the
// managed layer locked and whether project resources were trusted (0602).
func runPolicy(args []string, stdout, stderr io.Writer) int {
	jsonOut := false
	var words []string
	for _, a := range args {
		switch a {
		case "--json":
			jsonOut = true
		default:
			words = append(words, a)
		}
	}
	pol, err := wfpolicy.Load(wfpolicy.Options{Config: wfconfig.DefaultOptions()})
	if err != nil {
		fmt.Fprintf(stderr, "wf: policy: %v\n", err)
		return 1
	}
	cmd := "show"
	if len(words) > 0 {
		cmd = words[0]
	}
	switch cmd {
	case "show":
		if jsonOut {
			writeJSON(stdout, pol.Auditable())
			return 0
		}
		sum := pol.Auditable()
		fmt.Fprintf(stdout, "sources: %s\n", strings.Join(sum.Sources, ", "))
		fmt.Fprintf(stdout, "locks: %d\n", len(sum.Locks))
		fmt.Fprintf(stdout, "project_trusted: %v\n", sum.ProjectTrusted)
		for _, p := range sum.ProjectFiles {
			fmt.Fprintf(stdout, "project_file: %s\n", p)
		}
		return 0
	case "locks":
		locks := pol.LockList()
		if jsonOut {
			writeJSON(stdout, locks)
			return 0
		}
		for _, key := range locks {
			val, _ := pol.InForce(key)
			fmt.Fprintf(stdout, "%s = %v\n", key, val)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "wf: policy: unknown subcommand %q\n", cmd)
		fmt.Fprintln(stderr, "usage: wf policy show|locks [--json]")
		return 2
	}
}
