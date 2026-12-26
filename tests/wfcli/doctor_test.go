package wfcli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftelemetry"
)

// AC-7 (0003): `wf doctor --json` reports every contracted field, and the
// counts match the spans actually stored for the configured directory.
func TestDoctorJSONReportsFullSchemaAndValues(t *testing.T) {
	dir := t.TempDir()
	cfgDir := t.TempDir()
	cfg := filepath.Join(dir, "wf.toml")
	if err := os.WriteFile(cfg, []byte(`[plugins.options."core.telemetry"]
dir = "`+cfgDir+`"
retention_days = 5
exporter = "none"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Emit one known span via the service before running doctor.
	st, err := wftelemetry.OpenStore(cfgDir, wftelemetry.Options{})
	if err != nil {
		t.Fatal(err)
	}
	st.Emit(wftelemetry.Event{Kind: wftelemetry.KindLLM, Name: "llm", Start: time.Now(), Dur: 120 * time.Millisecond,
		Session: "s-1", Turn: "t-1", Attrs: map[string]wftelemetry.Attr{"prompt_tokens": wftelemetry.IntAttr(10)}})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if rows, _ := st.Spans(); len(rows) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("WF_CONFIG", cfg)
	code, out, errOut := run("doctor", "--json")
	if code != 0 {
		t.Fatalf("doctor exit %d: %s", code, errOut)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("doctor output is not JSON: %v\n%s", err, out)
	}
	for _, k := range []string{"sessions", "spans", "events", "db_bytes", "retention_days", "exporter",
		"p95_llm_ms", "top_tools", "cache_hit_ratio", "usd_total", "dropped_events"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("missing field %q in %s", k, out)
		}
	}
	if doc["retention_days"].(float64) != 5 {
		t.Fatalf("retention_days = %v, want 5", doc["retention_days"])
	}
	if doc["exporter"] != "none" {
		t.Fatalf("exporter = %v, want none", doc["exporter"])
	}
	if doc["spans"].(float64) != 1 || doc["sessions"].(float64) != 1 || doc["p95_llm_ms"].(float64) != 120 {
		t.Fatalf("counts do not match stored fixture: %s", out)
	}
}
