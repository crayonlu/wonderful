package wfcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

const workflowJSON = `{"name":"demo","nodes":[
 {"id":"a","kind":"agent","prompt":"first"},
 {"id":"b","kind":"agent","prompt":"second","reads":["a"]},
 {"id":"j","kind":"aggregate","reads":["a","b"]}
]}`

func TestWorkflowValidateAndRun(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "wf.json")
	if err := os.WriteFile(file, []byte(workflowJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_WORKFLOW_DIR", filepath.Join(dir, "state"))

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"workflow", "validate", "--file", file, "--json"}, &out, &errb); code != 0 {
		t.Fatalf("validate exit %d: %s", code, errb.String())
	}
	var v struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("json: %v", err)
	}
	if v.Name != "demo" || len(v.Hash) != 64 {
		t.Fatalf("validate = %+v", v)
	}

	old := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = old }()
	var prompts []string
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		prompts = append(prompts, req.Prompt)
		if req.Sink != nil {
			_ = req.Sink.OnAgent(ctx, wfcore.TextDelta{Text: "out:" + req.SessionID})
		}
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
	}
	out.Reset()
	errb.Reset()
	if code := wfcli.Run([]string{"workflow", "run", "--file", file, "--json"}, &out, &errb); code != 0 {
		t.Fatalf("run exit %d: %s", code, errb.String())
	}
	if len(prompts) != 2 {
		t.Fatalf("agent calls = %d, want 2", len(prompts))
	}
	if !strings.Contains(out.String(), `"passed": true`) && !strings.Contains(out.String(), `"passed":true`) {
		t.Fatalf("run output = %s", out.String())
	}
}

func TestWorkflowRejectsNonAST(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(file, []byte(`{"name":"x","nodes":[{"id":"a","kind":"eval"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"workflow", "validate", "--file", file}, &out, &errb); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}
