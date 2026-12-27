package wfcli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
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

// writeDoctorFixture materializes a deterministic telemetry database and its
// config file, then returns the config path for `wf doctor`.
func writeDoctorFixture(t *testing.T, retentionDays int, exporter string, events []wftelemetry.Event) string {
	t.Helper()
	dir := t.TempDir()
	telDir := filepath.Join(dir, "telemetry")
	st, err := wftelemetry.OpenStore(telDir, wftelemetry.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		st.Emit(ev)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return writeConfig(t, dir, "wf.toml", fmt.Sprintf(`[plugins.options."core.telemetry"]
dir = %q
retention_days = %d
exporter = %q
`, telDir, retentionDays, exporter))
}

// doctorFixtureEvents pins the ledger used by the doctor golden: 2 sessions,
// 10 spans (4 LLM, 4 tool, 2 turn), p95 LLM = 100 ms, cache hit = 250/400.
func doctorFixtureEvents() []wftelemetry.Event {
	base := time.Unix(1700000000, 0)
	llm := func(session, turn string, dur time.Duration, cached int) wftelemetry.Event {
		return wftelemetry.Event{
			Session: session, Turn: turn, Kind: wftelemetry.KindLLM, Name: "model",
			Start: base, Dur: dur,
			Attrs: wftelemetry.LLMAttrs(wfcore.Usage{InputTokens: 100, OutputTokens: 10, CacheReadTokens: cached}),
		}
	}
	tool := func(session, turn, name string, dur time.Duration) wftelemetry.Event {
		return wftelemetry.Event{
			Session: session, Turn: turn, Kind: wftelemetry.KindTool, Name: name,
			Start: base, Dur: dur, Attrs: wftelemetry.ToolAttrs(name, true),
		}
	}
	return []wftelemetry.Event{
		llm("s-1", "t-1", 10*time.Millisecond, 25),
		llm("s-1", "t-1", 20*time.Millisecond, 50),
		llm("s-2", "t-2", 30*time.Millisecond, 75),
		llm("s-2", "t-2", 100*time.Millisecond, 100),
		tool("s-1", "t-1", "read", 10*time.Millisecond),
		tool("s-2", "t-2", "write", 50*time.Millisecond),
		tool("s-1", "t-1", "read", 20*time.Millisecond),
		tool("s-2", "t-2", "grep", 12*time.Millisecond),
		{Session: "s-1", Turn: "t-1", Kind: wftelemetry.KindTurn, Name: "turn", Start: base, Dur: 200 * time.Millisecond,
			Attrs: wftelemetry.TurnAttrs(wfcore.ExitStop)},
		{Session: "s-2", Turn: "t-2", Kind: wftelemetry.KindTurn, Name: "turn", Start: base, Dur: 300 * time.Millisecond,
			Attrs: wftelemetry.TurnAttrs(wfcore.ExitStop)},
	}
}

// AC-7 golden: the full `wf doctor --json` document matches the fixture.
func TestDoctorSummaryFixture(t *testing.T) {
	cfg := writeDoctorFixture(t, 7, "none", doctorFixtureEvents())
	t.Setenv("WF_CONFIG", cfg)
	code, out, errOut := run("doctor", "--json")
	if code != 0 {
		t.Fatalf("doctor exit %d: %s", code, errOut)
	}
	path := filepath.Join("..", "testdata", "telemetry", "doctor-summary.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.TrimSpace(out)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run UPDATE_GOLDEN=1): %v", err)
	}
	if strings.TrimSpace(out) != strings.TrimSpace(string(want)) {
		t.Fatalf("doctor summary changed:\n got %s\nwant %s", out, want)
	}
}

// AC-7 CLI e2e: `wf doctor --json` reports the counts and p95 of the stored
// ledger, along with every other contracted summary field.
func TestDoctorJSONReportsCountsAndP95(t *testing.T) {
	base := time.Unix(1700000100, 0)
	var events []wftelemetry.Event
	for _, d := range []time.Duration{10, 20, 30, 40, 100} {
		events = append(events, wftelemetry.Event{
			Session: "s-1", Turn: "t-1", Kind: wftelemetry.KindLLM, Name: "model",
			Start: base, Dur: d * time.Millisecond,
			Attrs: wftelemetry.LLMAttrs(wfcore.Usage{InputTokens: 100, CacheReadTokens: 50}),
		})
	}
	for _, tool := range []struct {
		name string
		dur  time.Duration
	}{{"read", 25 * time.Millisecond}, {"write", 35 * time.Millisecond}} {
		events = append(events, wftelemetry.Event{
			Session: "s-2", Turn: "t-2", Kind: wftelemetry.KindTool, Name: tool.name,
			Start: base, Dur: tool.dur, Attrs: wftelemetry.ToolAttrs(tool.name, true),
		})
	}
	events = append(events, wftelemetry.Event{
		Session: "s-2", Turn: "t-2", Kind: wftelemetry.KindTurn, Name: "turn",
		Start: base, Dur: 150 * time.Millisecond, Attrs: wftelemetry.TurnAttrs(wfcore.ExitStop),
	})
	cfg := writeDoctorFixture(t, 5, "jsonl", events)
	t.Setenv("WF_CONFIG", cfg)
	code, out, errOut := run("doctor", "--json")
	if code != 0 {
		t.Fatalf("doctor exit %d: %s", code, errOut)
	}
	var doc struct {
		Sessions     int64                   `json:"sessions"`
		Spans        int64                   `json:"spans"`
		Events       int64                   `json:"events"`
		DBBytes      int64                   `json:"db_bytes"`
		Retention    int64                   `json:"retention_days"`
		Exporter     string                  `json:"exporter"`
		P95LLMMs     int64                   `json:"p95_llm_ms"`
		TopTools     []wftelemetry.ToolCount `json:"top_tools"`
		CacheHitRate float64                 `json:"cache_hit_ratio"`
		USDTotal     int64                   `json:"usd_total"`
		Dropped      int64                   `json:"dropped_events"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("doctor --json is not JSON: %v\n%s", err, out)
	}
	if doc.Sessions != 2 || doc.Spans != 8 || doc.Events != 0 {
		t.Fatalf("counts = sessions:%d spans:%d events:%d, want 2/8/0", doc.Sessions, doc.Spans, doc.Events)
	}
	if doc.P95LLMMs != 100 {
		t.Fatalf("p95_llm_ms = %d, want 100", doc.P95LLMMs)
	}
	if doc.Retention != 5 || doc.Exporter != "jsonl" || doc.DBBytes <= 0 {
		t.Fatalf("config/db fields = retention:%d exporter:%q db_bytes:%d", doc.Retention, doc.Exporter, doc.DBBytes)
	}
	if len(doc.TopTools) != 2 || doc.TopTools[0].Tool != "write" || doc.TopTools[0].Count != 1 ||
		doc.TopTools[0].TotalMs != 35 || doc.TopTools[1].Tool != "read" || doc.TopTools[1].TotalMs != 25 {
		t.Fatalf("top_tools = %+v", doc.TopTools)
	}
	if doc.CacheHitRate != 0.5 || doc.USDTotal != 0 || doc.Dropped != 0 {
		t.Fatalf("derived fields = cache_hit_ratio:%v usd_total:%d dropped_events:%d", doc.CacheHitRate, doc.USDTotal, doc.Dropped)
	}
	// Every contracted field must be present in the JSON document.
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"sessions", "spans", "events", "db_bytes", "retention_days", "exporter",
		"p95_llm_ms", "top_tools", "cache_hit_ratio", "usd_total", "dropped_events"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("missing field %q in %s", k, out)
		}
	}
}
