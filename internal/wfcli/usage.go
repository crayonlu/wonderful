package wfcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
)

// runUsage implements `wf usage`: the persisted (day, model) account.
func runUsage(args []string, stdout, stderr io.Writer) int {
	day := tokens.DayKey(time.Now())
	jsonOut := false
	configPath := os.Getenv("WF_CONFIG")
	model := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOut = true
		case "--day":
			if i+1 >= len(args) {
				return usageErr(stderr, "--day needs a YYYY-MM-DD value")
			}
			i++
			day = args[i]
		case "--model":
			if i+1 >= len(args) {
				return usageErr(stderr, "--model needs a value")
			}
			i++
			model = args[i]
		case "--config":
			if i+1 >= len(args) {
				return usageErr(stderr, "--config needs a file")
			}
			i++
			configPath = args[i]
		case "help", "--help", "-h":
			fmt.Fprintln(stdout, "usage: wf usage [--json] [--day YYYY-MM-DD] [--model NAME] [--config FILE]")
			return 0
		default:
			return usageErr(stderr, "unknown flag "+args[i])
		}
	}

	cfg, err := tokens.LoadConfig(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "wf: usage unavailable: %v\n", err)
		return 1
	}
	ledger, err := tokens.OpenLedger(cfg.LedgerPath)
	if err != nil {
		fmt.Fprintf(stderr, "wf: usage unavailable: %v\n", err)
		return 1
	}
	if ledger == nil {
		fmt.Fprintln(stderr, "wf: usage unavailable: persistence is disabled (context.tokens.ledger = \"none\")")
		return 1
	}
	defer ledger.Close()

	ctx := context.Background()
	daily, err := ledger.Daily(ctx, day)
	if err != nil {
		fmt.Fprintf(stderr, "wf: usage unavailable: %v\n", err)
		return 1
	}
	cache, err := ledger.Cache(ctx, day)
	if err != nil {
		fmt.Fprintf(stderr, "wf: usage unavailable: %v\n", err)
		return 1
	}
	if model != "" {
		daily = filterDaily(daily, model)
		cache = filterCache(cache, model)
	}

	if jsonOut {
		payload := struct {
			Day   string            `json:"day"`
			Rows  []tokens.DailyRow `json:"rows"`
			Cache []tokens.CacheRow `json:"cache"`
		}{Day: day, Rows: daily, Cache: cache}
		if payload.Rows == nil {
			payload.Rows = []tokens.DailyRow{}
		}
		if payload.Cache == nil {
			payload.Cache = []tokens.CacheRow{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(stderr, "wf: usage: %v\n", err)
			return 1
		}
		return 0
	}

	if len(daily) == 0 {
		fmt.Fprintf(stdout, "no usage recorded for %s\n", day)
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tCALLS\tIN\tOUT\tCACHE-READ\tCACHE-WRITE\tCOST\tPARTIAL")
	for _, r := range daily {
		cost := "n/a"
		if r.CostMissingCalls == 0 {
			cost = fmt.Sprintf("$%.4f", float64(r.CostMicros)/1_000_000)
		}
		partial := "no"
		if r.Partial() {
			partial = "yes"
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%s\t%s\n",
			r.Model, r.Calls, r.MainInput, r.MainOutput, r.CacheRead, r.CacheWrite, cost, partial)
	}
	_ = tw.Flush()
	if len(cache) > 0 {
		fmt.Fprintln(stdout)
		cw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(cw, "MODEL\tCALLS\tPROMPT\tCACHED\tHIT%\tMISSES\tMISSED-TOKENS")
		for _, r := range cache {
			// Cached tokens are a subset of the prompt. A value above the prompt
			// means the row predates the disjoint-usage fix (providers such as
			// qiniu report the uncached part as prompt_tokens); mark it rather
			// than printing an impossible hit rate.
			hit := "n/a"
			if r.PromptTokens > 0 && r.CachedTokens <= r.PromptTokens {
				hit = fmt.Sprintf("%.1f", float64(r.CachedTokens)*100/float64(r.PromptTokens))
			}
			fmt.Fprintf(cw, "%s\t%d\t%d\t%d\t%s\t%d\t%d\n",
				r.Model, r.Calls, r.PromptTokens, r.CachedTokens, hit, r.Misses, r.MissedTokens)
		}
		_ = cw.Flush()
	}
	return 0
}

func usageErr(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "wf: usage: %s\n", msg)
	return 2
}

func filterDaily(rows []tokens.DailyRow, model string) []tokens.DailyRow {
	out := rows[:0]
	for _, r := range rows {
		if r.Model == model {
			out = append(out, r)
		}
	}
	return out
}

func filterCache(rows []tokens.CacheRow, model string) []tokens.CacheRow {
	out := rows[:0]
	for _, r := range rows {
		if r.Model == model {
			out = append(out, r)
		}
	}
	return out
}
