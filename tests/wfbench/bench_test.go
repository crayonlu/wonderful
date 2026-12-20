package wfbench_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfbench"
)

func TestResultValidate(t *testing.T) {
	r := &wfbench.Result{
		Date: "2026-12-21", GitSHA: "abc123",
		Host:      wfbench.Host{OS: "linux", GoVersion: "go1.27"},
		Targets:   map[string]wfbench.TargetResult{"wf": {}},
		Scenarios: []string{"qa"},
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	r.GitSHA = ""
	if err := r.Validate(); err == nil {
		t.Fatal("missing git_sha must be invalid")
	}
}

func TestRunWithEchoBinary(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "result.json")
	r, err := wfbench.Run(context.Background(), wfbench.Options{Binary: "/bin/echo", Out: out, Runs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	wf := r.Targets["wf"]
	if wf.ColdStartMS == nil || wf.TTFTOverheadMS == nil {
		t.Fatalf("wf metrics missing: %+v", wf)
	}
	if r.Targets["pi"].Skipped == "" {
		t.Fatal("missing reference must be marked skipped")
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var back wfbench.Result
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(); err != nil {
		t.Fatal(err)
	}
}
