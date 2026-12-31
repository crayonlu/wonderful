package app_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestSessionLifecycleCommandsDoNotPrompt(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("_com.wonderful/rewind/list", func(map[string]any) any {
			return map[string]any{"points": []map[string]any{
				{"entryId": 1, "createdAt": "2026-12-31T09:00:00Z", "numFileSnapshots": 0, "promptPreview": "first"},
			}, "canUndo": false}
		})
	})
	h.ready()
	seedSession(h, "s1", "lifecycle-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/fork")
	h.key("enter")
	forks := h.rpc.callsOf("_com.wonderful/session/fork")
	if len(forks) != 1 || forks[0].Params["sessionId"] != "s1" {
		t.Fatalf("/fork did not call session/fork: %+v", forks)
	}
	if h.m.State().ActiveSessionID != "s-forked" {
		t.Fatalf("/fork did not switch to the new session: %q", h.m.State().ActiveSessionID)
	}

	h.m.SelectSession("s1")
	h.runes("/clone")
	h.key("enter")
	if got := h.rpc.callCount("_com.wonderful/session/fork"); got != 2 {
		t.Fatalf("/clone fork calls = %d, want 2", got)
	}

	h.m.SelectSession("s1")
	h.runes("/delete")
	h.key("enter")
	if h.rpc.callCount("session/delete") != 0 {
		t.Fatalf("first /delete must not delete: %+v", h.rpc.callsOf("session/delete"))
	}
	if !strings.Contains(h.screen(), "/delete") {
		t.Fatalf("first /delete missing confirm notice:\n%s", h.screen())
	}
	h.runes("/delete")
	h.key("enter")
	dels := h.rpc.callsOf("session/delete")
	if len(dels) != 1 || dels[0].Params["sessionId"] != "s1" || dels[0].Params["confirm"] != true {
		t.Fatalf("confirmed /delete did not call session/delete: %+v", dels)
	}
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("confirmed /delete did not return to dashboard: %v", h.m.State().View)
	}

	seedSession(h, "s2", "busy-session", "/tmp", "working")
	h.m.SelectSession("s2")
	h.runes("/delete")
	h.key("enter")
	if h.rpc.callCount("session/delete") != 1 {
		t.Fatalf("busy /delete issued session/delete: %+v", h.rpc.callsOf("session/delete"))
	}
	if !strings.Contains(h.screen(), "cannot delete a working or needs_input session") {
		t.Fatalf("busy /delete missing existing error:\n%s", h.screen())
	}

	h.m.SelectSession("s1")
	for _, cmd := range []string{"/sessions", "/home", "/welcome"} {
		h.m.SelectSession("s1")
		h.runes(cmd)
		h.key("enter")
		if h.m.State().View != reducer.ViewDashboard {
			t.Fatalf("%s did not open dashboard: %v", cmd, h.m.State().View)
		}
	}

	h.m.SelectSession("s1")
	h.runes("/undo")
	h.key("enter")
	if h.rpc.callCount("_com.wonderful/rewind/list") != 1 {
		t.Fatalf("/undo did not open rewind")
	}
	h.key("esc")

	h.runes("/title Renamed")
	h.key("enter")
	renames := h.rpc.opCalls("session.rename")
	if len(renames) != 1 {
		t.Fatalf("/title did not call session.rename: %+v", h.rpc.opCalls("session.rename"))
	}

	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("lifecycle slash leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
}

func TestUnknownSlashDoesNotPrompt(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "unknown-slash", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/not-a-real-command")
	h.key("enter")
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("unknown slash leaked to session/prompt: %+v", h.rpc.callsOf("session/prompt"))
	}
	if !strings.Contains(h.screen(), "Unknown command") {
		t.Fatalf("unknown slash missing notice:\n%s", h.screen())
	}

	h.runes("/usr/bin/env")
	h.key("enter")
	calls := h.rpc.callsOf("session/prompt")
	if len(calls) != 1 {
		t.Fatalf("path-like slash should stay a prompt, got %d calls", len(calls))
	}
}
