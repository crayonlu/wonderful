package wftelemetry_test

import (
	"math/rand"
	"strconv"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftelemetry"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func allowedFor(k wftelemetry.Kind) map[string]bool {
	switch k {
	case wftelemetry.KindTool:
		return map[string]bool{"tool_id": true, "ok": true}
	case wftelemetry.KindLLM:
		return map[string]bool{
			"prompt_tokens": true, "completion_tokens": true, "cached_tokens": true,
			"cache_write_tokens": true, "total_tokens": true,
		}
	case wftelemetry.KindTurn:
		return map[string]bool{"reason": true}
	}
	return map[string]bool{}
}

// AC-9: every event kind's stored attrs_json keys are a subset of the schema
// for that kind, and unknown attributes passed through the unchecked sink are
// dropped and counted.
func TestTelemetryAttrSchemaProperty(t *testing.T) {
	st, err := wftelemetry.OpenStore(t.TempDir(), wftelemetry.Options{QueueSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	kinds := []wftelemetry.Kind{wftelemetry.KindTool, wftelemetry.KindLLM, wftelemetry.KindTurn}
	rng := rand.New(rand.NewSource(42))

	type expectRow struct {
		kind    wftelemetry.Kind
		wantSet map[string]bool
	}
	var want []expectRow
	wantDropped := 0

	for i := 0; i < 300; i++ {
		k := kinds[rng.Intn(len(kinds))]
		var attrs map[string]wftelemetry.Attr
		switch k {
		case wftelemetry.KindTool:
			attrs = wftelemetry.ToolAttrs("read", rng.Intn(2) == 0)
		case wftelemetry.KindLLM:
			attrs = wftelemetry.LLMAttrs(wfcore.Usage{InputTokens: 10, OutputTokens: 5})
		default:
			attrs = wftelemetry.TurnAttrs(wfcore.ExitStop)
		}
		junk := rng.Intn(3)
		for j := 0; j < junk; j++ {
			key := "unknown_key_" + strconv.Itoa(j) + "_" + strconv.Itoa(i)
			attrs[key] = wftelemetry.IntAttr(int64(j))
			wantDropped++
		}
		keep := map[string]bool{}
		for key := range allowedFor(k) {
			if _, present := attrs[key]; present {
				if rng.Intn(4) == 0 {
					delete(attrs, key)
					continue
				}
				keep[key] = true
			}
		}
		st.Emit(wftelemetry.Event{Kind: k, Name: "n", Start: time.Now(), Attrs: attrs})
		want = append(want, expectRow{kind: k, wantSet: keep})
	}

	waitFor(t, "all spans written and junk dropped", func() bool {
		rows, err := st.Spans()
		return err == nil && len(rows) == len(want) && st.DroppedAttrs() == int64(wantDropped)
	})

	rows, err := st.Spans()
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows {
		w := want[i]
		if row.Kind != string(w.kind) {
			t.Fatalf("row %d kind = %s, want %s (order mismatch)", i, row.Kind, w.kind)
		}
		if len(row.Attrs) != len(w.wantSet) {
			t.Fatalf("row %d attrs = %v, want keys %v", i, row.Attrs, w.wantSet)
		}
		for key := range row.Attrs {
			if !allowedFor(rowKind(row))[key] {
				t.Fatalf("row %d contains non-schema key %q", i, key)
			}
			if !w.wantSet[key] {
				t.Fatalf("row %d kept key %q that should have been dropped", i, key)
			}
		}
	}
}

func rowKind(s wftelemetry.StoredSpan) wftelemetry.Kind { return wftelemetry.Kind(s.Kind) }

// BF-0003-RETENTION: retention deletes individual rows older than the cutoff
// while keeping recent rows in the same database file.
func TestTelemetryPrunePerRowTTL(t *testing.T) {
	st, err := wftelemetry.OpenStore(t.TempDir(), wftelemetry.Options{QueueSize: 128})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now()
	oldTimes := []time.Time{
		now.AddDate(0, 0, -40),
		now.AddDate(0, 0, -30),
		now.AddDate(0, 0, -9),
	}
	for i, ts := range oldTimes {
		st.Emit(wftelemetry.Event{Kind: wftelemetry.KindTurn, Name: "old", Start: ts, Attrs: map[string]wftelemetry.Attr{"i": wftelemetry.IntAttr(int64(i))}})
	}
	for i := 0; i < 5; i++ {
		st.Emit(wftelemetry.Event{Kind: wftelemetry.KindTurn, Name: "recent", Start: now.Add(-time.Duration(i) * time.Minute),
			Attrs: map[string]wftelemetry.Attr{"i": wftelemetry.IntAttr(int64(i))}})
	}
	waitFor(t, "8 rows written", func() bool {
		rows, err := st.Spans()
		return err == nil && len(rows) == 8
	})

	n, err := st.PruneOlderThan(now.AddDate(0, 0, -7))
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("deleted %d rows, want 3 old rows", n)
	}
	rows, err := st.Spans()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("remaining rows = %d, want 5", len(rows))
	}
	for _, r := range rows {
		if r.Name != "recent" {
			t.Fatalf("unexpected surviving row: %+v", r)
		}
	}
}
