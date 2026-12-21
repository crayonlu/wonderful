package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfskill"
)

func runSkill(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, "wf skill — list or read SKILL.md skills\n\nUsage:\n  wf skill list [--json]\n  wf skill show <name>\n")
		return 2
	}
	cfg, err := wfskill.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cwd, _ := os.Getwd()
	s := wfskill.Open(cfg, cwd)
	ctx := context.Background()
	switch args[0] {
	case "list":
		sums, err := s.Discover(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		jsonOut := len(args) > 1 && args[1] == "--json"
		if jsonOut {
			b, _ := json.Marshal(sums)
			fmt.Fprintln(stdout, string(b))
			return 0
		}
		for _, sk := range sums {
			fmt.Fprintf(stdout, "%s\t%s\t%s\n", sk.Name, sk.Origin, oneLine(sk.Description, 100))
		}
		return 0
	case "show":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "wf skill show: name is required")
			return 2
		}
		body, err := s.Load(ctx, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprint(stdout, strings.TrimRight(body.Markdown, "\n")+"\n")
		return 0
	default:
		fmt.Fprintf(stderr, "wf skill: unknown subcommand %q\n", args[0])
		return 2
	}
}
