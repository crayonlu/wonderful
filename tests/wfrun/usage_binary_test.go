package wfrun_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-6: `wf usage --json` reports exactly what the ledger holds for the day.
func TestBinaryUsageJSONMatchesLedger(t *testing.T) {
	sb := wftestkit.NewSandbox(t)
	ledgerPath := filepath.Join(sb.Tmp, "usage.sqlite")
	day := tokens.DayKey(time.Now().UTC())

	l, err := tokens.OpenLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Record(context.Background(), day, "fake/model", tokens.Usage{
		Prompt: 1234, Completion: 56, CacheRead: 1000,
	}, true, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := filepath.Join(sb.Config, "wf.toml")
	body := "[plugins.options.context.tokens]\nledger = " + quoteTOML(ledgerPath) + "\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t),
		[]string{"usage", "--json", "--day", day}, sb, map[string]string{"WF_CONFIG": cfg})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit %d: %s%s", res.ExitCode, res.Stdout, res.Stderr)
	}

	var payload struct {
		Day  string `json:"day"`
		Rows []struct {
			Model      string `json:"model"`
			MainInput  uint64 `json:"main_input"`
			MainOutput uint64 `json:"main_output"`
			CacheRead  uint64 `json:"cache_read"`
			Calls      uint64 `json:"calls"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &payload); err != nil {
		t.Fatalf("bad json: %v\n%s", err, res.Stdout)
	}
	if payload.Day != day {
		t.Fatalf("day = %q, want %q", payload.Day, day)
	}
	if len(payload.Rows) != 1 {
		t.Fatalf("rows = %d, want 1 (%s)", len(payload.Rows), res.Stdout)
	}
	row := payload.Rows[0]
	if row.Model != "fake/model" || row.MainInput != 1234 || row.MainOutput != 56 || row.CacheRead != 1000 || row.Calls != 1 {
		t.Fatalf("row = %+v", row)
	}
}

// AC-7: an unreadable ledger makes the CLI say "unavailable" and exit non-zero
// instead of printing a zero account.
func TestBinaryUsageUnavailableIsNotZero(t *testing.T) {
	sb := wftestkit.NewSandbox(t)
	bad := filepath.Join(sb.Tmp, "as-directory")
	if err := os.MkdirAll(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(sb.Config, "wf.toml")
	body := "[plugins.options.context.tokens]\nledger = " + quoteTOML(bad) + "\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	res, err := wftestkit.RunBinary(ctx, wfBinary(t), []string{"usage", "--json"}, sb,
		map[string]string{"WF_CONFIG": cfg})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("exit 0 for an unreadable ledger: %s", res.Stdout)
	}
	if res.Stdout != "" && json.Valid([]byte(res.Stdout)) {
		t.Fatalf("printed a zero account as JSON: %s", res.Stdout)
	}
}

func quoteTOML(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
