package wfcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func TestSearchJSON(t *testing.T) {
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Open("aaaaaaaa-1111")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUser(context.Background(), wfdurable.RootConversationID, "deploy the service"); err != nil {
		t.Fatal(err)
	}
	_ = mgr.Close()

	t.Setenv("WF_CONFIG", "")
	t.Setenv("WF_SESSION_DIR", dir)
	t.Setenv("WF_SESSION_INDEX", filepath.Join(t.TempDir(), "index.sqlite"))

	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"search", "--json", "deploy"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var payload struct {
		Hits []struct {
			SessionID string `json:"session_id"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if len(payload.Hits) != 1 || payload.Hits[0].SessionID != "aaaaaaaa-1111" {
		t.Fatalf("hits = %+v", payload.Hits)
	}
}

func TestSearchEmptyQueryIsExit2(t *testing.T) {
	t.Setenv("WF_CONFIG", "")
	var out, errb bytes.Buffer
	if code := wfcli.Run([]string{"search"}, &out, &errb); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}
