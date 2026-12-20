package wfcli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestModelsJSON(t *testing.T) {
	code, out, errs := run("models", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var snap struct {
		Date   string `json:"date"`
		Models []struct {
			ID   string `json:"id"`
			Wire string `json:"wire"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	if snap.Date != "2026-12-21" || len(snap.Models) == 0 || snap.Models[0].ID != "qiniu/conatus-free" {
		t.Fatalf("bad catalog: %+v", snap)
	}
	if !strings.Contains(out, `"wire": "openai-completions"`) {
		t.Fatalf("wire missing: %s", out)
	}
}
