package wfcli

import (
	"fmt"
	"io"
	"os"

	"github.com/crayonlu/wonderful/internal/wftelemetry"
)

// runDoctor prints the telemetry ledger summary (0003): span/event counts,
// p95 LLM latency, cache hit ratio, dropped events and the busiest tools.
func runDoctor(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		case "-h", "--help":
			fmt.Fprintln(stdout, "usage: wf doctor [--json]")
			return 0
		default:
			fmt.Fprintf(stderr, "wf doctor: unknown argument %q\n", a)
			return 2
		}
	}
	cfg := wftelemetry.LoadConfig(os.Getenv("WF_CONFIG"))
	store, err := wftelemetry.OpenStore(cfg.Dir, wftelemetry.Options{})
	if err != nil {
		fmt.Fprintf(stderr, "wf doctor: %v\n", err)
		return 1
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Summary()
	if err != nil {
		fmt.Fprintf(stderr, "wf doctor: %v\n", err)
		return 1
	}
	if asJSON {
		writeJSON(stdout, sum)
		return 0
	}
	fmt.Fprintf(stdout, "telemetry: %s\n", cfg.Dir)
	fmt.Fprintf(stdout, "spans: %d\nevents: %d\ndb_bytes: %d\np95_llm_ms: %d\ncache_hit_ratio: %.3f\ndropped_events: %d\n",
		sum.Spans, sum.Events, sum.DBBytes, sum.P95LLMMs, sum.CacheHitRate, sum.Dropped)
	for i, t := range sum.TopTools {
		if i == 5 {
			break
		}
		fmt.Fprintf(stdout, "tool %s: %d\n", t.Tool, t.Count)
	}
	return 0
}
