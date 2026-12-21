package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfmemory"
)

func runMemory(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		memoryUsage(stderr)
		return 2
	}
	cfg, err := wfmemory.LoadConfig(os.Getenv("WF_CONFIG"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	s, err := wfmemory.Open(cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer s.Close()
	ctx := context.Background()

	switch args[0] {
	case "add":
		text := strings.TrimSpace(strings.Join(args[1:], " "))
		if text == "" {
			fmt.Fprintln(stderr, "wf memory add: text is required")
			return 2
		}
		rel, err := s.Remember(ctx, cfg.ScopeDefault, text)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s\n", rel)
		return 0

	case "read":
		scope, rest := parseScope(args[1:])
		if scope == "" {
			scope = cfg.ScopeDefault
		}
		rel := "MEMORY.md"
		if len(rest) > 0 {
			rel = rest[0]
		}
		out, err := s.View(ctx, scope, rel, nil)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprint(stdout, out)
		return 0

	case "search":
		scope, rest, jsonOut := parseScopeJSON(args[1:])
		q := strings.Join(rest, " ")
		if q == "" {
			fmt.Fprintln(stderr, "wf memory search: query is required")
			return 2
		}
		var scopePtr *wfmemory.Scope
		if scope != "" {
			scopePtr = &scope
		}
		hits, err := s.Search(ctx, q, scopePtr, 20)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if jsonOut {
			b, _ := json.Marshal(hits)
			fmt.Fprintln(stdout, string(b))
			return 0
		}
		for _, h := range hits {
			fmt.Fprintf(stdout, "%s:%d\t%s\t%s\n", h.Path, h.Line, h.Title, oneLine(h.Body, 100))
		}
		return 0

	case "review":
		return memoryReview(ctx, s, args[1:], stdout, stderr)

	case "reindex":
		rep, err := s.Reindex(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		b, _ := json.Marshal(rep)
		fmt.Fprintln(stdout, string(b))
		return 0

	case "log":
		limit := 50
		if len(args) > 1 {
			fmt.Sscanf(args[1], "%d", &limit)
		}
		evs, err := s.Events(ctx, limit)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, e := range evs {
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", e.TS.Format("2006-01-02T15:04:05Z"),
				e.Actor, e.Op, e.Path, short(e.AfterSHA))
		}
		return 0

	default:
		memoryUsage(stderr)
		return 2
	}
}

func memoryReview(ctx context.Context, s *wfmemory.Store, args []string, stdout, stderr io.Writer) int {
	var accept, reject string
	jsonOut := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--accept" && i+1 < len(args):
			accept = args[i+1]
			i++
		case args[i] == "--reject" && i+1 < len(args):
			reject = args[i+1]
			i++
		case args[i] == "--json":
			jsonOut = true
		}
	}
	if accept != "" {
		if err := s.Accept(ctx, accept); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "accepted %s\n", accept)
		return 0
	}
	if reject != "" {
		if err := s.Reject(ctx, reject); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "rejected %s\n", reject)
		return 0
	}
	list, err := s.ListInbox(ctx, nil)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOut {
		b, _ := json.Marshal(list)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	for _, p := range list {
		status := string(p.Status)
		if p.Expired {
			status += " (expired)"
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", p.ID, status, p.Scope, p.Action, oneLine(p.Text, 100))
	}
	return 0
}

func parseScope(args []string) (wfmemory.Scope, []string) {
	scope, rest, _ := parseScopeJSON(args)
	return scope, rest
}

func parseScopeJSON(args []string) (wfmemory.Scope, []string, bool) {
	var scope wfmemory.Scope
	var rest []string
	jsonOut := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--scope" && i+1 < len(args):
			scope = wfmemory.Scope(args[i+1])
			i++
		case strings.HasPrefix(args[i], "--scope="):
			scope = wfmemory.Scope(strings.TrimPrefix(args[i], "--scope="))
		case args[i] == "--json":
			jsonOut = true
		default:
			rest = append(rest, args[i])
		}
	}
	return scope, rest, jsonOut
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func memoryUsage(w io.Writer) {
	fmt.Fprint(w, `wf memory — Markdown memory with an inbox

Usage:
  wf memory add <text> [--scope user|project|session]
  wf memory read [--scope S] [path]
  wf memory search <query> [--scope S] [--json]
  wf memory review [--accept ID | --reject ID] [--json]
  wf memory reindex
  wf memory log [limit]
`)
}
