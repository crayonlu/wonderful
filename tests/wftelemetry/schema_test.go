package wftelemetry_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wftelemetry"
)

// jsonAttrs renders the expected stored attrs_json value of a typed attribute.
func jsonAttrs(attrs map[string]wftelemetry.Attr) map[string]any {
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		switch v.K {
		case wftelemetry.AttrBool:
			out[k] = v.B
		case wftelemetry.AttrInt:
			out[k] = v.I
		default:
			out[k] = v.S
		}
	}
	return out
}

func canonicalJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// AC-9 property test (deterministic randomized, no pgregory.net/rapid dependency):
// every TelemetryEvent variant's constructor output roundtrips through SQLite
// attrs_json with the exact key set declared by the schema.
func TestEmittedEventsRoundtripThroughSchema(t *testing.T) {
	st, err := wftelemetry.OpenStore(t.TempDir(), wftelemetry.Options{QueueSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	kinds := []wftelemetry.Kind{wftelemetry.KindTool, wftelemetry.KindLLM, wftelemetry.KindTurn}
	tools := []string{"read", "write", "grep", "run_shell"}
	reasons := []wfcore.ExitKind{
		wfcore.ExitStop, wfcore.ExitInterrupted, wfcore.ExitError,
		wfcore.ExitMaxTurns, wfcore.ExitBudgetExceeded,
	}
	rng := rand.New(rand.NewSource(20261227))

	type expected struct {
		kind  wftelemetry.Kind
		attrs map[string]any
	}
	const iterations = 300
	want := make([]expected, 0, iterations)
	for i := 0; i < iterations; i++ {
		kind := kinds[rng.Intn(len(kinds))]
		var attrs map[string]wftelemetry.Attr
		switch kind {
		case wftelemetry.KindTool:
			attrs = wftelemetry.ToolAttrs(tools[rng.Intn(len(tools))], rng.Intn(2) == 0)
		case wftelemetry.KindLLM:
			attrs = wftelemetry.LLMAttrs(wfcore.Usage{
				InputTokens:      rng.Intn(5000),
				OutputTokens:     rng.Intn(2000),
				CacheReadTokens:  rng.Intn(5000),
				CacheWriteTokens: rng.Intn(1000),
				TotalTokens:      rng.Intn(8000),
			})
		case wftelemetry.KindTurn:
			attrs = wftelemetry.TurnAttrs(reasons[rng.Intn(len(reasons))])
		}
		st.Emit(wftelemetry.Event{
			Session: fmt.Sprintf("s-%d", rng.Intn(4)),
			Turn:    fmt.Sprintf("t-%d", rng.Intn(4)),
			Kind:    kind,
			Name:    "fixture",
			Start:   time.Unix(1700000000+int64(i), 0),
			Dur:     time.Duration(rng.Intn(1000)) * time.Millisecond,
			Attrs:   attrs,
		})
		want = append(want, expected{kind: kind, attrs: jsonAttrs(attrs)})
	}

	waitFor(t, "all schema events written", func() bool {
		rows, err := st.Spans()
		return err == nil && len(rows) == iterations &&
			st.DroppedAttrs() == 0 && st.Dropped() == 0
	})
	rows, err := st.Spans()
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows {
		w := want[i]
		if row.Kind != string(w.kind) {
			t.Fatalf("row %d kind = %s, want %s", i, row.Kind, w.kind)
		}
		declared := wftelemetry.SchemaAttrs(w.kind)
		if len(row.Attrs) != len(declared) {
			t.Fatalf("row %d attrs = %v, want %d schema keys %v", i, row.Attrs, len(declared), declared)
		}
		for _, k := range declared {
			if _, ok := row.Attrs[k]; !ok {
				t.Fatalf("row %d missing schema key %q in %v", i, k, row.Attrs)
			}
		}
		if got, expected := canonicalJSON(t, row.Attrs), canonicalJSON(t, w.attrs); got != expected {
			t.Fatalf("row %d attrs_json = %s, want %s", i, got, expected)
		}
	}
}

// AC-9: EmitUnchecked drops unknown attributes from attrs_json and increments
// the attribute drop counter; the checked Emit path rejects them eagerly.
func TestSchemaRejectsUnknownAttr(t *testing.T) {
	st, err := wftelemetry.OpenStore(t.TempDir(), wftelemetry.Options{QueueSize: 128})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	unknown := []string{"prompt", "tool_output", "content", "messages", "unknown_key"}
	kinds := []wftelemetry.Kind{wftelemetry.KindTool, wftelemetry.KindLLM, wftelemetry.KindTurn}
	type expected struct {
		kind  wftelemetry.Kind
		attrs map[string]any
	}
	want := make([]expected, 0, len(kinds)+1)
	wantDropped := 0

	for i, kind := range kinds {
		var attrs map[string]wftelemetry.Attr
		switch kind {
		case wftelemetry.KindTool:
			attrs = wftelemetry.ToolAttrs("read", true)
		case wftelemetry.KindLLM:
			attrs = wftelemetry.LLMAttrs(wfcore.Usage{InputTokens: 100, OutputTokens: 20})
		case wftelemetry.KindTurn:
			attrs = wftelemetry.TurnAttrs(wfcore.ExitStop)
		}
		full := make(map[string]wftelemetry.Attr, len(attrs)+len(unknown))
		for k, v := range attrs {
			full[k] = v
		}
		for _, k := range unknown {
			full[k] = wftelemetry.IDAttr("should-not-appear")
			wantDropped++
		}
		st.EmitUnchecked(wftelemetry.Event{
			Session: "s-1", Turn: fmt.Sprintf("t-%d", i), Kind: kind, Name: "fixture",
			Start: time.Unix(1700000000+int64(i), 0), Dur: time.Second, Attrs: full,
		})
		want = append(want, expected{kind: kind, attrs: jsonAttrs(attrs)})
	}

	// The checked Emit path must also drop unknown keys and count them.
	checked := wftelemetry.ToolAttrs("write", false)
	checked["tool_output"] = wftelemetry.IDAttr("should-not-appear")
	wantDropped++
	st.Emit(wftelemetry.Event{
		Session: "s-2", Turn: "t-9", Kind: wftelemetry.KindTool, Name: "write",
		Start: time.Unix(1700000010, 0), Dur: time.Second, Attrs: checked,
	})
	want = append(want, expected{kind: wftelemetry.KindTool, attrs: jsonAttrs(wftelemetry.ToolAttrs("write", false))})

	waitFor(t, "unknown attrs dropped and counted", func() bool {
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
			t.Fatalf("row %d kind = %s, want %s", i, row.Kind, w.kind)
		}
		for _, k := range wftelemetry.SchemaAttrs(w.kind) {
			if _, ok := row.Attrs[k]; !ok {
				t.Fatalf("row %d missing schema key %q in %v", i, k, row.Attrs)
			}
		}
		for _, k := range unknown {
			if _, ok := row.Attrs[k]; ok {
				t.Fatalf("row %d kept forbidden key %q: %v", i, k, row.Attrs)
			}
		}
		if got, expected := canonicalJSON(t, row.Attrs), canonicalJSON(t, w.attrs); got != expected {
			t.Fatalf("row %d attrs_json = %s, want %s", i, got, expected)
		}
	}
	if st.Dropped() != 0 {
		t.Fatalf("dropped %d events, want 0 (only attributes should be dropped)", st.Dropped())
	}
}
