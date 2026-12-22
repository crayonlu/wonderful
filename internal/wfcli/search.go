package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfsessearch"
)

// runSearch implements `wf search`: session search over the rebuildable index.
func runSearch(args []string, stdout, stderr io.Writer) int {
	q := wfcore.SessionQuery{}
	jsonOut, reindex := false, false
	configPath := os.Getenv("WF_CONFIG")
	var cwd string
	haveCwd := false
	var words []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOut = true
		case "--reindex":
			reindex = true
		case "--cwd":
			if i+1 >= len(args) {
				return searchErr(stderr, "--cwd needs a value")
			}
			i++
			cwd, haveCwd = args[i], true
		case "--limit":
			if i+1 >= len(args) {
				return searchErr(stderr, "--limit needs a number")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return searchErr(stderr, "--limit must be a positive number")
			}
			q.Limit = n
		case "--offset":
			if i+1 >= len(args) {
				return searchErr(stderr, "--offset needs a number")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return searchErr(stderr, "--offset must be >= 0")
			}
			q.Offset = n
		case "--config":
			if i+1 >= len(args) {
				return searchErr(stderr, "--config needs a file")
			}
			i++
			configPath = args[i]
		case "help", "--help", "-h":
			fmt.Fprintln(stdout, "usage: wf search [--json] [--cwd DIR] [--limit N] [--offset N] [--reindex] [--config FILE] QUERY")
			return 0
		default:
			if strings.HasPrefix(args[i], "-") {
				return searchErr(stderr, "unknown flag "+args[i])
			}
			words = append(words, args[i])
		}
	}
	q.Text = strings.TrimSpace(strings.Join(words, " "))
	if q.Text == "" {
		return searchErr(stderr, "a query is required")
	}
	if haveCwd {
		q.Cwd = &cwd
	}

	cfg, err := wfsessearch.LoadConfig(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "wf: search: %v\n", err)
		return 1
	}
	idx, err := wfsessearch.Open(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "wf: search: %v\n", err)
		return 1
	}
	defer idx.Close()

	ctx := context.Background()
	if reindex {
		if _, err := idx.Reindex(ctx); err != nil {
			fmt.Fprintf(stderr, "wf: search reindex: %v\n", err)
			return 1
		}
	} else if n, err := idx.Count(ctx); err == nil && n == 0 {
		// First use builds the cache; the sessions remain the source of truth.
		if _, err := idx.Reindex(ctx); err != nil {
			fmt.Fprintf(stderr, "wf: search reindex: %v\n", err)
			return 1
		}
	}

	hits, err := idx.Search(ctx, q)
	if err != nil {
		fmt.Fprintf(stderr, "wf: search: %v\n", err)
		return 1
	}
	if jsonOut {
		payload := struct {
			Query string              `json:"query"`
			Hits  []wfcore.SessionHit `json:"hits"`
		}{Query: q.Text, Hits: hits}
		if payload.Hits == nil {
			payload.Hits = []wfcore.SessionHit{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(stderr, "wf: search: %v\n", err)
			return 1
		}
		return 0
	}
	if len(hits) == 0 {
		fmt.Fprintln(stdout, "no sessions matched")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tUPDATED\tTITLE")
	for _, h := range hits {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", h.SessionID, timeOrEmpty(h.UpdatedAt), h.Title)
	}
	_ = tw.Flush()
	return 0
}

func timeOrEmpty(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", unix)
}

func searchErr(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: search: %s\n", msg)
	return 2
}
