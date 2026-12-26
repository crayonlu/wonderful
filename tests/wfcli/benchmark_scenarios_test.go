package wfcli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestGrokVsWfBenchmarkHasThreeScenarios proves BF-D5.3's acceptance
// criterion: at least 3 same-scenario wf-vs-grok runs are recorded under
// benchmarks/results, each with both harnesses completing (exit_code 0) and
// carrying token usage, so the side-by-side comparison is real data, not a
// single anecdotal sample.
func TestGrokVsWfBenchmarkHasThreeScenarios(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(repoRoot, "benchmarks", "results", "*grok-vs-wf*.json"))
	if err != nil {
		t.Fatal(err)
	}
	type run struct {
		Harness  string         `json:"harness"`
		ExitCode int            `json:"exit_code"`
		Usage    map[string]any `json:"usage"`
	}
	type record struct {
		Prompt string `json:"prompt"`
		Runs   []run  `json:"runs"`
	}
	complete := 0
	for _, path := range matches {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rec record
		if err := json.Unmarshal(b, &rec); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(rec.Runs) != 2 {
			continue
		}
		ok := true
		for _, r := range rec.Runs {
			if r.ExitCode != 0 || r.Usage == nil {
				ok = false
			}
		}
		if ok {
			complete++
		}
	}
	if complete < 3 {
		t.Fatalf("found %d complete wf-vs-grok scenarios (both harnesses exit 0 with usage), want >= 3", complete)
	}
}
