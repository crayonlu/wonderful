package app_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func installPickerHandler(h *harness) {
	h.rpc.setHandler("_com.wonderful/op/call", func(params map[string]any) any {
		op, _ := params["op"].(string)
		switch op {
		case "op.list":
			return map[string]any{"ok": true, "result": []map[string]any{
				{"id": "model.list"}, {"id": "model.set"}, {"id": "effort.set"},
			}}
		case "model.list":
			return map[string]any{"ok": true, "result": map[string]any{
				"models": []map[string]any{
					{"id": "fake/model", "name": "fake/model"},
					{"id": "claude-sonnet-4-5", "name": "claude-sonnet-4-5"},
					{"id": "gpt-4o", "name": "gpt-4o"},
				},
			}}
		case "model.set":
			args, _ := json.Marshal(params["args"])
			return map[string]any{"ok": true, "result": json.RawMessage(args)}
		case "effort.set":
			args, _ := json.Marshal(params["args"])
			return map[string]any{"ok": true, "result": json.RawMessage(args)}
		default:
			return map[string]any{"ok": true, "result": map[string]any{}}
		}
	})
}

func TestAppModelPickerFuzzyFilterAndSelect(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "picker-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/model")
	h.key("enter")
	if len(h.rpc.opCalls("model.list")) != 1 {
		t.Fatalf("bare /model did not call model.list: %+v", h.rpc.opCalls("model.list"))
	}
	if len(h.rpc.opCalls("model.set")) != 0 {
		t.Fatalf("bare /model must not send an empty model.set: %+v", h.rpc.opCalls("model.set"))
	}
	screen := h.screen()
	for _, want := range []string{"Choose model", "● fake/model", "▌ ", "claude-sonnet-4-5", "gpt-4o"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("model picker missing %q:\n%s", want, screen)
		}
	}

	// Fuzzy subsequence "cs45" narrows the list to claude-sonnet-4-5 only.
	h.runes("cs45")
	screen = h.screen()
	if !strings.Contains(screen, "Filter: cs45▏") || !strings.Contains(screen, "claude-sonnet-4-5") {
		t.Fatalf("fuzzy filter did not match claude-sonnet-4-5:\n%s", screen)
	}
	if strings.Contains(screen, "gpt-4o") || strings.Contains(screen, "● fake/model") {
		t.Fatalf("fuzzy filter did not narrow items:\n%s", screen)
	}
	h.key("enter")
	calls := h.rpc.opCalls("model.set")
	if len(calls) != 1 {
		t.Fatalf("Enter did not call model.set: %+v", calls)
	}
	args, _ := json.Marshal(calls[0].Params["args"])
	if string(args) != `{"model":"claude-sonnet-4-5"}` {
		t.Fatalf("model.set args = %s", args)
	}
	if strings.Contains(h.screen(), "Choose model") {
		t.Fatalf("picker did not close after Enter:\n%s", h.screen())
	}
	if got := h.m.State().Roster["s1"].ModelID; got != "claude-sonnet-4-5" {
		t.Fatalf("status bar model = %q, want claude-sonnet-4-5", got)
	}
	if !strings.Contains(h.screen(), "Model updated") || strings.Count(h.screen(), "claude-sonnet-4-5") != 1 {
		t.Fatalf("expected switch feedback and a single model label:\n%s", h.screen())
	}

	// Explicit /model <id> still routes directly with no extra model.list.
	h.runes("/model gpt-4o")
	h.key("enter")
	calls = h.rpc.opCalls("model.set")
	if len(calls) != 2 || len(h.rpc.opCalls("model.list")) != 1 {
		t.Fatalf("explicit /model <id> did not route directly: %+v", calls)
	}
	args, _ = json.Marshal(calls[1].Params["args"])
	if string(args) != `{"model":"gpt-4o"}` {
		t.Fatalf("explicit model.set args = %s", args)
	}
}

func TestAppModelPickerListFormats(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result any
		want   string
	}{
		{"string array", []string{"alpha/model", "beta/model"}, "alpha/model"},
		{"items wrapper", map[string]any{"items": []map[string]any{
			{"id": "gamma/model", "name": "Gamma", "description": "fast"},
		}}, "Gamma"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.rpc.setHandler("_com.wonderful/op/call", func(params map[string]any) any {
				op, _ := params["op"].(string)
				if op == "model.list" {
					return map[string]any{"ok": true, "result": tc.result}
				}
				return map[string]any{"ok": true, "result": map[string]any{}}
			})
			h.ready()
			seedSession(h, "s1", "format-session", "/tmp", "idle")
			h.m.SelectSession("s1")
			h.runes("/model")
			h.key("enter")
			if !strings.Contains(h.screen(), tc.want) {
				t.Fatalf("model list format %q did not render %q:\n%s", tc.name, tc.want, h.screen())
			}
		})
	}
}

func TestAppEffortPickerSelectAndCancel(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "effort-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/effort")
	h.key("enter")
	screen := h.screen()
	for _, want := range []string{"Choose reasoning effort", "low", "medium", "high", "max", "▌ "} {
		if !strings.Contains(screen, want) {
			t.Fatalf("effort picker missing %q:\n%s", want, screen)
		}
	}
	h.key("down")
	h.key("down")
	h.key("enter")
	calls := h.rpc.opCalls("effort.set")
	if len(calls) != 1 {
		t.Fatalf("Enter did not call effort.set: %+v", calls)
	}
	args, _ := json.Marshal(calls[0].Params["args"])
	if string(args) != `{"effort":"high"}` {
		t.Fatalf("effort.set args = %s", args)
	}
	if strings.Contains(h.screen(), "Choose reasoning effort") {
		t.Fatalf("effort picker did not close:\n%s", h.screen())
	}

	// Re-opening marks the current effort, and Esc cancels with zero RPC calls.
	h.runes("/effort")
	h.key("enter")
	if !strings.Contains(h.screen(), "● high") {
		t.Fatalf("current effort marker missing:\n%s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Choose reasoning effort") || len(h.rpc.opCalls("effort.set")) != 1 {
		t.Fatalf("Esc did not cancel cleanly:\n%s", h.screen())
	}

	// Explicit /effort <level> still routes directly.
	h.runes("/effort max")
	h.key("enter")
	calls = h.rpc.opCalls("effort.set")
	if len(calls) != 2 {
		t.Fatalf("explicit /effort <level> did not call effort.set: %+v", calls)
	}
	args, _ = json.Marshal(calls[1].Params["args"])
	if string(args) != `{"effort":"max"}` {
		t.Fatalf("explicit effort.set args = %s", args)
	}
}
