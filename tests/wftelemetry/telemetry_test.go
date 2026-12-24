package wftelemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftelemetry"
)

func openStore(t *testing.T) *wftelemetry.Store {
	t.Helper()
	st, err := wftelemetry.OpenStore(filepath.Join(t.TempDir(), "tel"), wftelemetry.Options{QueueSize: 256})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func dumpDB(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Include the WAL: writes land there before the checkpoint.
	wal, _ := os.ReadFile(path + "-wal")
	return string(b) + string(wal)
}

// The telemetry API has no free-text entry point: an identifier with spaces or
// newlines (a prompt, a path with spaces, a file body) cannot be stored.
func TestPromptTextCannotEnterTheStore(t *testing.T) {
	canary := "SECRET-PROMPT canary text with spaces\nand a newline"
	for _, attr := range []wftelemetry.Attr{
		wftelemetry.IDAttr(canary), wftelemetry.EnumAttr(canary), wftelemetry.HashAttr(canary),
	} {
		if attr.K == wftelemetry.AttrID || attr.K == wftelemetry.AttrHash || attr.S == canary {
			t.Fatalf("free text was accepted: %+v", attr)
		}
	}
	// Storing a tool whose name carries the canary must not write it verbatim.
	st := openStore(t)
	st.Emit(wftelemetry.Event{
		Session: "s1", Turn: "t1", Kind: wftelemetry.KindTool, Name: "canary",
		Attrs: wftelemetry.ToolAttrs(canary, true),
	})
	_ = st.Close()
	body := dumpDB(t, st.Path())
	if strings.Contains(body, "SECRET-PROMPT") {
		t.Fatalf("canary text reached the database")
	}
}

// One tool execution is one span with a canonical id and its duration.
func TestToolSpanDurationAndID(t *testing.T) {
	st := openStore(t)
	start := time.Now()
	st.Emit(wftelemetry.Event{
		Session: "s1", Turn: "c@1", Kind: wftelemetry.KindTool, Name: "run_shell",
		Start: start, Dur: 42 * time.Millisecond, Attrs: wftelemetry.ToolAttrs("run_shell", true),
	})
	_ = st.Close()
	sum, err := st.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if sum.Spans != 1 || sum.ByKind[string(wftelemetry.KindTool)] != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if len(sum.TopTools) != 1 || sum.TopTools[0].Tool != "run_shell" || sum.TopTools[0].TotalMs != 42 {
		t.Fatalf("top tools = %+v", sum.TopTools)
	}
}

func TestCacheHitRatioExact(t *testing.T) {
	cases := []struct {
		cached, prompt int64
		want           float64
	}{
		{50, 100, 0.5}, {0, 0, -1}, {150, 100, 1}, {0, 100, 0},
	}
	for _, c := range cases {
		if got := wftelemetry.CacheHitRatio(c.cached, c.prompt); got != c.want {
			t.Fatalf("CacheHitRatio(%d,%d) = %v, want %v", c.cached, c.prompt, got, c.want)
		}
	}
}

// A full queue drops and counts; Emit never blocks.
func TestQueueOverflowDropsAndCounts(t *testing.T) {
	st, err := wftelemetry.OpenStore(filepath.Join(t.TempDir(), "tel"), wftelemetry.Options{QueueSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 5000; i++ {
			st.Emit(wftelemetry.Event{Session: "s", Turn: "t", Kind: wftelemetry.KindTool, Name: "x",
				Attrs: wftelemetry.ToolAttrs("x", true)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Emit blocked on a full queue")
	}
	if st.Dropped() == 0 {
		t.Fatal("expected drops with a size-1 queue")
	}
}

// A closed store is fail-open: no panic, drops counted.
func TestClosedStoreIsFailOpen(t *testing.T) {
	st := openStore(t)
	_ = st.Close()
	st.Emit(wftelemetry.Event{Session: "s", Kind: wftelemetry.KindTool, Name: "x"})
	if st.Dropped() == 0 {
		t.Fatal("expected a drop after close")
	}
}

// The default exporter is none: no network, no file.
func TestDefaultExporterIsNone(t *testing.T) {
	var buf bytes.Buffer
	if e := wftelemetry.ExporterFor(wftelemetry.DefaultConfig(), &buf); e != nil {
		t.Fatalf("default exporter = %T, want nil", e)
	}
	if buf.Len() != 0 {
		t.Fatal("default exporter wrote output")
	}
}

// JSONL export carries identifiers and typed attributes only.
func TestJSONLOnlySchemaAttrs(t *testing.T) {
	var buf bytes.Buffer
	ev := wftelemetry.Event{Session: "s1", Turn: "t1", Kind: wftelemetry.KindTool, Name: "run_shell",
		Start: time.Unix(100, 0), Dur: 7 * time.Millisecond,
		Attrs: map[string]wftelemetry.Attr{
			"tool_id": wftelemetry.IDAttr("run_shell"),
			"ok":      wftelemetry.BoolAttr(true),
			"bogus":   wftelemetry.IDAttr("dropped"),
		}}
	if err := (wftelemetry.JSONL{W: &buf}).Export(context.Background(), []wftelemetry.Event{ev}); err != nil {
		t.Fatal(err)
	}
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	attrs, _ := line["attrs"].(map[string]any)
	if _, ok := attrs["bogus"]; ok {
		t.Fatalf("unknown attr exported: %v", attrs)
	}
	if attrs["tool_id"] != "run_shell" || attrs["ok"] != true {
		t.Fatalf("attrs = %v", attrs)
	}
	if line["session_id"] != "s1" || line["dur_ms"] != float64(7) {
		t.Fatalf("line = %v", line)
	}
}

// The OTLP mapping is pinned by a golden so a semconv change is visible.
func TestOTLPMappingGolden(t *testing.T) {
	ev := wftelemetry.Event{Session: "s1", Turn: "c@1", Kind: wftelemetry.KindTool, Name: "run_shell",
		Start: time.Unix(1700000000, 0), Dur: 42 * time.Millisecond,
		Attrs: wftelemetry.ToolAttrs("run_shell", true)}
	got, err := json.MarshalIndent(wftelemetry.OTelSpan(ev), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "testdata", "telemetry", "otel-mapping.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run UPDATE_GOLDEN=1): %v", err)
	}
	if strings.TrimSpace(string(got)) != strings.TrimSpace(string(want)) {
		t.Fatalf("otel mapping changed:\n%s", got)
	}
}

// A disabled sink is a no-op and creates nothing on disk.
func TestDisabledSinkIsNoop(t *testing.T) {
	dir := t.TempDir()
	svc, err := wftelemetry.NewService(wftelemetry.Config{Enabled: false, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	svc.Tool("s", "t", "x", time.Millisecond, true)
	svc.LLM("s", "t", time.Millisecond, wfcore.Usage{InputTokens: 1})
	svc.Turn("s", "t", time.Millisecond, wfcore.ExitStop)
	if _, err := os.Stat(filepath.Join(dir, "telemetry.db")); !os.IsNotExist(err) {
		t.Fatalf("disabled sink created a database: %v", err)
	}
}

// The summary is what a doctor view renders: counts, p95, top tools, cache hit.
func TestSummaryReportsCountsAndP95(t *testing.T) {
	st := openStore(t)
	base := time.Unix(1700000000, 0)
	for i, d := range []time.Duration{10, 20, 30, 40, 100} {
		st.Emit(wftelemetry.Event{Session: "s", Turn: "t", Kind: wftelemetry.KindLLM, Name: "model",
			Start: base, Dur: d * time.Millisecond,
			Attrs: wftelemetry.LLMAttrs(wfcore.Usage{InputTokens: 100, CacheReadTokens: 50 * (i + 1)})})
	}
	_ = st.Close()
	sum, err := st.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if sum.Spans != 5 {
		t.Fatalf("spans = %d", sum.Spans)
	}
	if sum.P95LLMMs != 100 {
		t.Fatalf("p95 = %d, want 100", sum.P95LLMMs)
	}
	if sum.CacheHitRate <= 0 || sum.CacheHitRate > 1 {
		t.Fatalf("cache ratio = %v", sum.CacheHitRate)
	}
}

// AC-6: the OTel mapping is a plain function, so the SDK never enters the
// dependency graph (a static binary must not pull the collector family).
func TestNoOtelSDKDependency(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "go.opentelemetry.io/otel") {
		t.Fatal("go.mod depends on the OpenTelemetry SDK; the mapping must stay a pure function")
	}
}

// Emit must be cheap enough to sit on the tool path: it is a channel send or a
// drop counter, nothing more.
func BenchmarkEmit(b *testing.B) {
	st, err := wftelemetry.OpenStore(b.TempDir(), wftelemetry.Options{QueueSize: 8192})
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	ev := wftelemetry.Event{Session: "s", Turn: "t", Kind: wftelemetry.KindTool, Name: "x",
		Attrs: wftelemetry.ToolAttrs("x", true)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.Emit(ev)
	}
}
