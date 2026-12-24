package wfcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

func TestScheduleAddListTick(t *testing.T) {
	path := t.TempDir() + "/schedule.json"
	t.Setenv("WF_SCHEDULE_PATH", path)
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"schedule", "add", "--every", "60s", "--prompt", "check", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("add exit %d: %s", code, errb.String())
	}
	out.Reset()
	if code := wfcli.Run([]string{"schedule", "list", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("list exit %d: %s", code, errb.String())
	}
	var list struct {
		Rules []struct {
			ID string `json:"id"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list.Rules) != 1 {
		t.Fatalf("list = %s (%v)", out.String(), err)
	}

	// Move the rule into the past so one tick delivers it.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	rules := state["rules"].(map[string]any)
	for _, r := range rules {
		r.(map[string]any)["next_at"] = time.Now().Add(-time.Second).Unix()
	}
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	old := wfcli.HeadlessRun
	defer func() { wfcli.HeadlessRun = old }()
	delivered := 0
	wfcli.HeadlessRun = func(context.Context, wfcli.HeadlessRequest) (wfcli.HeadlessResponse, error) {
		delivered++
		return wfcli.HeadlessResponse{Exit: wfcore.ExitStop}, nil
	}
	out.Reset()
	if code := wfcli.Run([]string{"schedule", "tick", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("tick exit %d: %s", code, errb.String())
	}
	if delivered != 1 {
		t.Fatalf("delivered = %d, want 1", delivered)
	}
	out.Reset()
	if code := wfcli.Run([]string{"schedule", "tick", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("second tick exit %d", code)
	}
	if delivered != 1 {
		t.Fatalf("rule delivered twice: %d", delivered)
	}
}

func TestScheduleRemove(t *testing.T) {
	path := t.TempDir() + "/schedule.json"
	t.Setenv("WF_SCHEDULE_PATH", path)
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"schedule", "add", "--every", "60s", "--prompt", "check", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("add exit %d: %s", code, errb.String())
	}
	var added struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out.Bytes(), &added); err != nil || added.ID == "" {
		t.Fatalf("add = %s (%v)", out.String(), err)
	}
	out.Reset()
	if code := wfcli.Run([]string{"schedule", "remove", added.ID, "--json"}, &out, &errb); code != 0 {
		t.Fatalf("remove exit %d: %s", code, errb.String())
	}
	out.Reset()
	if code := wfcli.Run([]string{"schedule", "list", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("list exit %d", code)
	}
	var list struct {
		Rules []struct {
			ID string `json:"id"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list.Rules) != 0 {
		t.Fatalf("rule survived remove: %s", out.String())
	}
	// Removing an unknown id is an error, not a silent no-op.
	errb.Reset()
	if code := wfcli.Run([]string{"schedule", "remove", "nope"}, &out, &errb); code == 0 {
		t.Fatal("removing an unknown rule succeeded")
	}
}
