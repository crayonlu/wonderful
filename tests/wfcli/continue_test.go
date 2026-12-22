package wfcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func makeContinueSession(t *testing.T, dir, id string, cwd string, done bool) {
	t.Helper()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open(id)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	if err := s.SetAgent(ctx, conv, wfdurable.AgentState{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(ctx, conv, "finish the migration"); err != nil {
		t.Fatal(err)
	}
	status := "pending"
	if done {
		status = "done"
	}
	if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.todo", 1, map[string]any{
			"items": []map[string]any{{"id": "t1", "content": "migrate handlers", "status": status}},
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestContinueDryRunJSON(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	makeContinueSession(t, dir, "s1", wd, false)
	t.Setenv("WF_SESSION_DIR", dir)

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"continue", "--session-id", "s1", "--dry-run", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var payload struct {
		SessionID    string `json:"session_id"`
		Message      string `json:"message"`
		DryRun       bool   `json:"dry_run"`
		PrefixBefore string `json:"prefix_before"`
		PrefixAfter  string `json:"prefix_after"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if payload.SessionID != "s1" || !payload.DryRun || payload.Message == "" {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.PrefixBefore != payload.PrefixAfter {
		t.Fatalf("prefix changed: %s vs %s", payload.PrefixBefore, payload.PrefixAfter)
	}
}

func TestContinueInjectsOneMessage(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	makeContinueSession(t, dir, "s1", wd, false)
	t.Setenv("WF_SESSION_DIR", dir)

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"continue", "--session-id", "s1", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open("s1")
	if err != nil {
		t.Fatal(err)
	}
	entries := s.Entries(wfdurable.RootConversationID)
	users := 0
	for _, e := range entries {
		if e.Kind == wfdurable.KindUser {
			users++
		}
	}
	if users != 2 { // the original prompt plus one continuation
		t.Fatalf("user entries = %d, want 2", users)
	}
}

func TestContinueListJSON(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	makeContinueSession(t, dir, "s1", wd, false)
	t.Setenv("WF_SESSION_DIR", dir)

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"continue", "--list", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var payload struct {
		Candidates []struct {
			SessionID string `json:"session_id"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if len(payload.Candidates) == 0 || payload.Candidates[0].SessionID != "s1" {
		t.Fatalf("candidates = %+v", payload.Candidates)
	}
}

func TestContinueCompleteDoesNotInject(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	makeContinueSession(t, dir, "s1", wd, true)
	t.Setenv("WF_SESSION_DIR", dir)

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"continue", "--session-id", "s1"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	mgr, _ := wfdurable.OpenManager(dir)
	defer mgr.Close()
	s, _ := mgr.Open("s1")
	users := 0
	for _, e := range s.Entries(wfdurable.RootConversationID) {
		if e.Kind == wfdurable.KindUser {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("complete session gained a user message: %d", users)
	}
	if _, err := os.Stat(filepath.Join(dir, "s1.db")); err != nil {
		t.Fatal(err)
	}
}
