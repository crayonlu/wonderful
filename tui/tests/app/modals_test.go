package app_test

import (
	"strings"
	"testing"
)

func TestAppPlanReviewModalResolution(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "plan-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.notify("_com.wonderful/interaction/requested", map[string]any{
		"sessionId": "s1",
		"interaction": map[string]any{
			"interactionId": "int-plan-1", "sessionId": "s1", "kind": "plan",
			"payload": map[string]any{"planFile": "/tmp/plan.md", "planText": "# Plan\n- step one"},
		},
	})
	screen := h.screen()
	if !strings.Contains(screen, "Plan review — Plan ready for review") || !strings.Contains(screen, "- step one") {
		t.Fatalf("plan review modal not rendered:\n%s", screen)
	}

	// Preview -> Prompt -> Approve.
	h.key("tab")
	h.key("enter")
	res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) != 1 || res[0].Params["decision"] != "approve" || res[0].Params["interactionId"] != "int-plan-1" {
		t.Fatalf("approve decision not sent: %+v", res)
	}

	// Empty plan placeholder via dedicated plan_review notification.
	h.notify("_com.wonderful/session/plan_review", map[string]any{
		"sessionId": "s1", "interactionId": "int-plan-2", "planFile": "/tmp/plan.md", "planText": "",
	})
	if !strings.Contains(h.screen(), "No plan written") {
		t.Fatalf("empty plan placeholder missing:\n%s", h.screen())
	}
	// Request changes with a comment.
	h.key("tab")
	h.key("down")
	h.key("enter")
	h.runes("use SQLite")
	h.key("enter")
	res = h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) != 2 || res[1].Params["decision"] != "request_changes" ||
		!strings.Contains(res[1].Params["comment"].(string), "SQLite") {
		t.Fatalf("request_changes decision not sent: %+v", res)
	}
}

func TestAppRewindPickerConfirmResultAndUndo(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("_com.wonderful/rewind/list", func(map[string]any) any {
			return map[string]any{
				"points": []map[string]any{
					{"entryId": 11, "createdAt": "2026-12-27T09:00:00Z", "numFileSnapshots": 2, "promptPreview": "first prompt"},
					{"entryId": 22, "createdAt": "2026-12-27T09:05:00Z", "numFileSnapshots": 1, "promptPreview": "second prompt"},
				}, "canUndo": true,
			}
		})
		r.setHandler("_com.wonderful/rewind/preview", func(map[string]any) any {
			return map[string]any{"files": []string{"a.txt", "b.txt"}}
		})
		r.setHandler("_com.wonderful/rewind/to", func(map[string]any) any {
			return map[string]any{"success": true, "revertedFiles": []string{"a.txt"}, "canUndo": true}
		})
		r.setHandler("_com.wonderful/rewind/undo", func(map[string]any) any {
			return map[string]any{"success": true, "canUndo": false}
		})
	})
	h.ready()
	seedSession(h, "s1", "rewind-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/rewind")
	h.key("enter")
	if h.rpc.callCount("_com.wonderful/rewind/list") != 1 {
		t.Fatal("rewind/list not called")
	}
	screen := h.screen()
	if !strings.Contains(screen, "Rewind — choose a checkpoint") || !strings.Contains(screen, "first prompt") {
		t.Fatalf("rewind picker not shown:\n%s", screen)
	}

	h.key("down")
	h.key("enter") // confirm + preview
	previews := h.rpc.callsOf("_com.wonderful/rewind/preview")
	if len(previews) != 1 || previews[0].Params["targetEntryId"] != float64(22) {
		t.Fatalf("rewind/preview not called for selected checkpoint: %+v", previews)
	}
	if !strings.Contains(h.screen(), "Rewind — confirm") {
		t.Fatalf("rewind confirm not shown:\n%s", h.screen())
	}
	h.key("s") // scope: both -> files
	h.key("f") // force: true
	h.key("enter")
	tos := h.rpc.callsOf("_com.wonderful/rewind/to")
	if len(tos) != 1 || tos[0].Params["scope"] != "files" || tos[0].Params["force"] != true {
		t.Fatalf("rewind/to params wrong: %+v", tos)
	}
	if !strings.Contains(h.screen(), "Rewind — done") {
		t.Fatalf("rewind result not shown:\n%s", h.screen())
	}
	h.key("u")
	if h.rpc.callCount("_com.wonderful/rewind/undo") != 1 {
		t.Fatal("rewind/undo not called")
	}
	h.key("esc") // result -> picker
	h.key("esc") // close modal
	if strings.Contains(h.screen(), "Rewind —") {
		t.Fatalf("rewind modal still open:\n%s", h.screen())
	}
}
