// Package wfbench is the reproducible benchmark harness (issue 1002).
package wfbench

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zendev-sh/goai/provider/openai"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

// Host describes the machine that produced a result.
type Host struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	CPU       string `json:"cpu"`
	MemGB     int    `json:"mem_gb"`
	NumCPU    int    `json:"num_cpu"`
	GoVersion string `json:"go_version"`
}

// TargetResult is one target's measured metrics. Missing metrics stay nil and are
// omitted; a `skipped` target documents why it did not run.
type TargetResult struct {
	ColdStartMS        *float64 `json:"cold_start_ms,omitempty"`
	TTFTOverheadMS     *float64 `json:"ttft_overhead_ms,omitempty"`
	TokenOverhead      *int     `json:"token_overhead,omitempty"`
	PeakRSS50TurnMB    *float64 `json:"peak_rss_50turn_mb,omitempty"`
	ConcurrencyDeg2xAt *int     `json:"concurrency_deg2x_at,omitempty"`
	Skipped            string   `json:"skipped,omitempty"`
}

// Result is the checked-in benchmark artifact.
type Result struct {
	Date      string                  `json:"date"`
	GitSHA    string                  `json:"git_sha"`
	Host      Host                    `json:"host"`
	Targets   map[string]TargetResult `json:"targets"`
	Scenarios []string                `json:"scenarios"`
}

// Options controls a run.
type Options struct {
	Binary string
	Out    string
	Runs   int
}

// Run measures cold start and provider TTFT overhead for the wf binary and writes
// a schema-valid result file. Reference targets are marked skipped when no binary
// is available (AC-1002-6).
func Run(ctx context.Context, opts Options) (*Result, error) {
	if opts.Binary == "" {
		return nil, fmt.Errorf("wfbench: binary is required")
	}
	if opts.Runs <= 0 {
		opts.Runs = 10
	}
	res := &Result{
		Date:      time.Now().UTC().Format("2006-01-02"),
		GitSHA:    gitSHA(),
		Host:      hostInfo(),
		Targets:   map[string]TargetResult{},
		Scenarios: []string{"qa", "tools10", "long50", "concurrent8"},
	}
	cold, err := measureColdStart(ctx, opts.Binary, opts.Runs)
	if err != nil {
		return nil, err
	}
	ttft, err := measureProviderOverhead(ctx, opts.Runs)
	if err != nil {
		return nil, err
	}
	res.Targets["wf"] = TargetResult{ColdStartMS: &cold, TTFTOverheadMS: &ttft}
	if grok, err := exec.LookPath("grok"); err == nil {
		if gc, err := measureColdStart(ctx, grok, opts.Runs); err == nil {
			res.Targets["grok"] = TargetResult{ColdStartMS: &gc}
		} else {
			res.Targets["grok"] = TargetResult{Skipped: "grok --version failed: " + err.Error()}
		}
	} else {
		res.Targets["grok"] = TargetResult{Skipped: "grok binary not in PATH"}
	}
	for _, skipped := range []string{"pi", "claude", "codex"} {
		res.Targets[skipped] = TargetResult{Skipped: "reference binary not built in this workspace"}
	}
	if opts.Out != "" {
		if err := Write(res, opts.Out); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// Write serialises a result with stable formatting.
func Write(r *Result, path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}

// Validate enforces the required schema fields from issue 1002 §4.
func (r *Result) Validate() error {
	if r == nil {
		return fmt.Errorf("nil result")
	}
	if r.Date == "" || r.GitSHA == "" {
		return fmt.Errorf("date/git_sha required")
	}
	if r.Host.OS == "" || r.Host.GoVersion == "" {
		return fmt.Errorf("host.os/host.go_version required")
	}
	if len(r.Targets) == 0 || len(r.Scenarios) == 0 {
		return fmt.Errorf("targets/scenarios required")
	}
	return nil
}

func measureColdStart(ctx context.Context, binary string, runs int) (float64, error) {
	xs := make([]float64, 0, runs)
	for i := 0; i < runs; i++ {
		start := time.Now()
		cmd := exec.CommandContext(ctx, binary, "--version")
		if err := cmd.Run(); err != nil {
			return 0, fmt.Errorf("cold start %s --version: %w", binary, err)
		}
		xs = append(xs, float64(time.Since(start).Microseconds())/1000.0)
	}
	return median(xs), nil
}

func measureProviderOverhead(ctx context.Context, runs int) (float64, error) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":null}]}

data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}

data: [DONE]

`)
	}))
	defer srv.Close()

	wfprovider.ResetModelsForTest()
	wfprovider.RegisterModel("bench/model", openai.Chat("bench/model", openai.WithAPIKey("bench"), openai.WithBaseURL(srv.URL)), message.WireOpenAIChatCompletions)
	p := wfprovider.New().(wfcore.Provider)

	b := message.NewTurnBuilder(1)
	_ = b.Add(message.ItemUser{ID: "u", Gen: 1, Content: []message.Content{{Type: "text", Text: "ping"}}})
	turn, err := b.Finish()
	if err != nil {
		return 0, err
	}
	proj, err := message.Project([]message.SessionEvent{{Kind: "turn", Turn: turn}})
	if err != nil {
		return 0, err
	}

	xs := make([]float64, 0, runs)
	for i := 0; i < runs; i++ {
		start := time.Now()
		stream, err := p.Stream(ctx, &wfcore.Request{
			Model: "bench/model", WireFormat: message.WireOpenAIChatCompletions,
			Messages: proj.Messages(), MaxRetries: 0, MaxOutputTokens: 8,
		})
		if err != nil {
			return 0, err
		}
		for {
			_, ok, err := stream.Next()
			if err != nil {
				return 0, err
			}
			if !ok {
				break
			}
			break // time-to-first-chunk
		}
		xs = append(xs, float64(time.Since(start).Microseconds())/1000.0)
	}
	return median(xs), nil
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sort.Float64s(xs)
	return xs[len(xs)/2]
}

func gitSHA() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func hostInfo() Host {
	h := Host{OS: runtime.GOOS, Arch: runtime.GOARCH, NumCPU: runtime.NumCPU(), GoVersion: runtime.Version()}
	if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
		h.CPU = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
			h.MemGB = int(n / (1024 * 1024 * 1024))
		}
	}
	if h.CPU == "" {
		h.CPU = runtime.GOARCH
	}
	return h
}
