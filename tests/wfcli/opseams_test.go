package wfcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// opCall runs `wf op call <id> --args <json>` and parses the {ok,result} envelope.
func opCall(t *testing.T, id, args string) map[string]any {
	t.Helper()
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"op", "call", id, "--args", args}, &out, &errb)
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("id=%s code=%d bad json %v: out=%s stderr=%s", id, code, err, out.String(), errb.String())
	}
	if ok, _ := env["ok"].(bool); !ok {
		t.Fatalf("id=%s not ok: %v", id, env)
	}
	return env
}

// BF-0004-SEAMS: memory.search/memory.add/memory.flush now reach a real
// wfmemory.Store instead of WF8103.
func TestOpSeamsMemory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WF_MEMORY_USER_DIR", filepath.Join(dir, "user"))
	t.Setenv("WF_MEMORY_PROJECT_DIR", filepath.Join(dir, "project"))
	t.Setenv("WF_CONFIG", "")

	added := opCall(t, "memory.add", `{"title":"topic","body":"remember this fact"}`)
	res, _ := added["result"].(map[string]any)
	if res["id"] == nil || res["id"] == "" {
		t.Fatalf("memory.add result = %v", added)
	}

	searched := opCall(t, "memory.search", `{"query":"remember"}`)
	sres, _ := searched["result"].(map[string]any)
	hits, _ := sres["hits"].([]any)
	if len(hits) == 0 {
		t.Fatalf("memory.search found nothing: %v", searched)
	}

	flushed := opCall(t, "memory.flush", `{}`)
	if flushed["result"] == nil {
		t.Fatalf("memory.flush = %v", flushed)
	}
}

// schedule.add/list/remove now hit the same durable scheduler `wf schedule` uses.
func TestOpSeamsSchedule(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WF_SCHEDULE_PATH", filepath.Join(dir, "schedule.json"))

	added := opCall(t, "schedule.add", `{"prompt":"say hi","every":"1h"}`)
	ares, _ := added["result"].(map[string]any)
	id, _ := ares["id"].(string)
	if id == "" {
		t.Fatalf("schedule.add result = %v", added)
	}

	listed := opCall(t, "schedule.list", `{}`)
	lres, _ := listed["result"].(map[string]any)
	rules, _ := lres["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("schedule.list = %v", listed)
	}

	removed := opCall(t, "schedule.remove", `{"id":"`+id+`"}`)
	rres, _ := removed["result"].(map[string]any)
	if rres["removed"] != id {
		t.Fatalf("schedule.remove = %v", removed)
	}
}

// skill.list now runs the same discovery `wf skill list` uses.
func TestOpSeamsSkillList(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("WF_CONFIG", "")
	got := opCall(t, "skill.list", `{}`)
	res, _ := got["result"].(map[string]any)
	if _, ok := res["skills"]; !ok {
		t.Fatalf("skill.list = %v", got)
	}
}

// usage.get now reads the same token ledger `wf usage` reads, instead of WF8103.
func TestOpSeamsUsage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WF_USAGE_LEDGER", filepath.Join(dir, "usage.sqlite"))
	t.Setenv("WF_CONFIG", "")
	got := opCall(t, "usage.get", `{}`)
	res, _ := got["result"].(map[string]any)
	if _, ok := res["day"]; !ok {
		t.Fatalf("usage.get = %v", got)
	}
}

// turn.submit now drives the same HeadlessRun engine entry point wf run uses.
func TestOpSeamsTurnSubmit(t *testing.T) {
	prev := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = prev }()
	var gotPrompt string
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		gotPrompt = req.Prompt
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
	}
	got := opCall(t, "turn.submit", `{"prompt":"hello seam"}`)
	res, _ := got["result"].(map[string]any)
	if res["exit"] != string(wfcore.ExitStop) {
		t.Fatalf("turn.submit = %v", got)
	}
	if gotPrompt != "hello seam" {
		t.Fatalf("prompt not forwarded: %q", gotPrompt)
	}
}

// turn.steer/turn.interrupt still report WF8103: they need a turn already
// running in this process, which `wf op call` (one process per call) never
// has. This is the documented BF-0004-SEAMS boundary, not an oversight.
func TestOpSeamsTurnSteerStillUnavailable(t *testing.T) {
	prev := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = prev }()
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
	}
	var out, errb bytes.Buffer
	code := wfcli.Run([]string{"op", "call", "turn.steer", "--args", `{"text":"hi"}`}, &out, &errb)
	if code != 1 {
		t.Fatalf("code = %d out=%s", code, out.String())
	}
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	e, _ := env["error"].(map[string]any)
	if e["code"] != "WF8103" {
		t.Fatalf("error = %v", env)
	}
}

// plan.enter now drives a real plan-mode headless turn.
func TestOpSeamsPlanEnter(t *testing.T) {
	prev := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = prev }()
	approved := true
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		if !req.Plan {
			t.Fatalf("plan.enter did not set Plan=true: %+v", req)
		}
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop, PlanApproved: &approved}, nil
	}
	got := opCall(t, "plan.enter", `{"goal":"ship the feature"}`)
	res, _ := got["result"].(map[string]any)
	if res["approved"] != true {
		t.Fatalf("plan.enter = %v", got)
	}
}

// workflow.run now drives the same wfworkflow.Engine `wf workflow run` uses.
func TestOpSeamsWorkflowRun(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "wf.json")
	const def = `{"name":"demo","nodes":[{"id":"a","kind":"agent","prompt":"first"}]}`
	if err := os.WriteFile(file, []byte(def), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WF_WORKFLOW_DIR", filepath.Join(dir, "state"))

	prev := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = prev }()
	wfcli.HeadlessRun = func(ctx context.Context, req wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
	}
	got := opCall(t, "workflow.run", `{"path":"`+filepath.ToSlash(file)+`"}`)
	res, _ := got["result"].(map[string]any)
	if res["passed"] != true {
		t.Fatalf("workflow.run = %v", got)
	}
}
