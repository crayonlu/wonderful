package app_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestModelListBelongsToOpeningChooser(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "catalogue", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/model")
	late := h.m.ApplyKey(keyMsg("enter"))
	if !strings.Contains(h.screen(), "Loading models") {
		t.Fatalf("pending list looks empty:\n%s", h.screen())
	}
	h.key("esc")
	h.runes("/effort")
	h.key("enter")
	h.m.RunCmd(late)
	if !strings.Contains(h.screen(), "Choose reasoning effort") || len(h.m.State().Sessions["s1"].Entries) != 0 {
		t.Fatalf("stale model list changed picker or transcript:\n%s", h.screen())
	}
	h.runes("low")
	screen := h.screen()
	y := findRow(screen, "Filter: low")
	if y < 0 {
		t.Fatalf("missing filter:\n%s", screen)
	}
	clickAt(h, displayColOf(strings.Split(screen, "\n")[y], "low"), y)
	if len(h.rpc.opCalls("effort.set")) != 0 || !strings.Contains(h.screen(), "Choose reasoning effort") {
		t.Fatalf("filter text acted as an option:\n%s", h.screen())
	}
}

func TestModelListDeduplicatesWithoutChangingRoutingID(t *testing.T) {
	const id = "qiniu/qiniu/conatus-free"
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "catalogue", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.rpc.setHandler("_com.wonderful/op/call", func(params map[string]any) any {
		if params["op"] == "model.list" {
			return map[string]any{"ok": true, "result": map[string]any{"models": []any{
				map[string]any{"id": id, "provider": "Qiniu"}, " " + id + " ", "fake/model",
			}}}
		}
		return map[string]any{"ok": true, "result": params["args"]}
	})
	h.runes("/model")
	h.key("enter")
	screen := h.screen()
	if strings.Count(screen, id) != 1 || strings.Contains(screen, id+" Qiniu") ||
		strings.Count(screen, "fake/model") != 1 || !strings.Contains(screen, "● fake/model") {
		t.Fatalf("duplicate labels or missing current marker:\n%s", screen)
	}
	h.key("enter")
	calls := h.rpc.opCalls("model.set")
	if len(calls) != 1 {
		t.Fatalf("expected one model switch, got %d", len(calls))
	}
	args, err := json.Marshal(calls[0].Params["args"])
	if err != nil || string(args) != `{"model":"`+id+`"}` || strings.Count(h.screen(), id) != 1 {
		t.Fatalf("switch args=%s err=%v\n%s", args, err, h.screen())
	}
}

func TestModelArgumentsFetchOncePerOpening(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "catalogue", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.rpc.setHandler("_com.wonderful/op/call", func(map[string]any) any {
		return map[string]any{"ok": true, "result": map[string]any{"models": []string{}}}
	})
	h.runes("/model custom")
	if n := len(h.rpc.opCalls("model.list")); n != 1 {
		t.Fatalf("typed filter fetched an empty list %d times", n)
	}
	h.key("esc")
	keyPress(h, ctrlRune('u'))
	h.rpc.setHandler("_com.wonderful/op/call", func(map[string]any) any {
		return map[string]any{"ok": false}
	})
	h.runes("/model ")
	if len(h.rpc.opCalls("model.list")) != 2 || strings.Contains(h.screen(), "/ arguments") ||
		!strings.Contains(h.screen(), "Enter send") {
		t.Fatalf("failed model list kept control of the keyboard:\n%s", h.screen())
	}
}

func TestUnrosteredSessionDoesNotDisplayWireProtocolAsModel(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.SelectSession("waiting")
	if strings.Contains(h.screen(), "wf.server.v1") {
		t.Fatalf("wire protocol appeared as model:\n%s", h.screen())
	}
}
