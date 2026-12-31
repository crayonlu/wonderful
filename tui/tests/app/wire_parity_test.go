package app_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/theme"
)

// request delivers one server->client JSON-RPC reverse request to app.Model.
func (h *harness) request(method, id string, params any) {
	h.t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		h.t.Fatal(err)
	}
	h.m.RunCmd(h.m.ApplyInbound(client.Inbound{
		Kind: client.InboundRequest, Method: method,
		ID: json.RawMessage(id), Params: raw,
	}))
}

func notifyPlan(h *harness, id string) {
	h.t.Helper()
	h.notify("_com.wonderful/interaction/requested", map[string]any{
		"sessionId": "s1",
		"interaction": map[string]any{
			"interactionId": id, "sessionId": "s1", "kind": "plan",
			"payload": map[string]any{"planFile": "/tmp/plan.md", "planText": "# Plan\n- step one"},
		},
	})
}

func TestPlanApproveWireParityAndModalDismissal(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "plan-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	notifyPlan(h, "int-plan-1")
	if !strings.Contains(h.screen(), "Plan review — Plan ready for review") {
		t.Fatalf("plan modal not rendered:\n%s", h.screen())
	}
	h.key("tab")
	h.key("enter")
	res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) != 1 || res[0].Params["outcome"] != "approve" || res[0].Params["decision"] != "approve" {
		t.Fatalf("plan approve must send both outcome and decision: %+v", res)
	}
	if strings.Contains(h.screen(), "Plan review —") || len(h.m.State().Interactions) != 0 {
		t.Fatalf("approved plan modal left a ghost:\n%s\ninteractions=%+v", h.screen(), h.m.State().Interactions)
	}

	// Remote client resolves the open plan modal: dismiss immediately with notice.
	notifyPlan(h, "int-plan-2")
	if !strings.Contains(h.screen(), "Plan review —") {
		t.Fatalf("second plan modal not rendered:\n%s", h.screen())
	}
	h.notify("_com.wonderful/interaction/resolved", map[string]any{"interactionId": "int-plan-2"})
	if strings.Contains(h.screen(), "Plan review —") || len(h.m.State().Interactions) != 0 {
		t.Fatalf("remote-resolved plan modal left a ghost:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "Interaction resolved by another client") {
		t.Fatalf("remote resolution notice missing:\n%s", h.screen())
	}
}

func permissionRequest(id, target string) map[string]any {
	return map[string]any{
		"sessionId": "s1",
		"toolCall": map[string]any{
			"toolCallId": "call_8f3a9", "title": "fs_write " + target,
			"kind": "edit", "rawInput": target,
			"locations": []any{map[string]any{"path": target}},
		},
		"options": []any{
			map[string]any{"optionId": "allow-once", "kind": "allow_once", "name": "Allow once"},
			map[string]any{"optionId": "reject-once", "kind": "reject_once", "name": "Reject"},
		},
		"_meta": map[string]any{
			"com.wonderful/interactionId": id,
			"com.wonderful/target":        target,
		},
	}
}

func TestPermissionModalShowsRealCommandAndDismissesImmediately(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "perm-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.request("session/request_permission", `"req-1"`, permissionRequest("int-perm-1", "/workspace/auth.go"))
	screen := h.screen()
	if !strings.Contains(screen, "/workspace/auth.go") {
		t.Fatalf("permission modal did not show real command path:\n%s", screen)
	}
	if strings.Contains(screen, "call_8f3a9") {
		t.Fatalf("permission modal leaked opaque ToolCallID as command:\n%s", screen)
	}
	h.key("enter")
	res := h.rpc.callsOf("_com.wonderful/interaction/resolve")
	if len(res) != 1 || res[0].Params["optionId"] != "allow-once" {
		t.Fatalf("permission approval not sent: %+v", res)
	}
	if strings.Contains(h.screen(), "Permission required") || len(h.m.State().Interactions) != 0 {
		t.Fatalf("approved permission modal left a ghost:\n%s", h.screen())
	}

	h.request("session/request_permission", `"req-2"`, permissionRequest("int-perm-2", "/workspace/other.go"))
	h.notify("_com.wonderful/interaction/resolved", map[string]any{"interactionId": "int-perm-2"})
	if strings.Contains(h.screen(), "Permission required") || len(h.m.State().Interactions) != 0 {
		t.Fatalf("remote-resolved permission modal left a ghost:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "Interaction resolved by another client") {
		t.Fatalf("remote resolution notice missing:\n%s", h.screen())
	}
}

func TestPromptCtxExceedsTenSecondsAndPinUsesWorkspaceMethod(t *testing.T) {
	if app.PromptTimeout <= 10*time.Second {
		t.Fatalf("PromptTimeout = %v, must exceed 10s", app.PromptTimeout)
	}
	block := make(chan struct{})
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/prompt", func(map[string]any) any {
			<-block
			return map[string]any{}
		})
	})
	h.ready()
	seedThreeSessions(h)

	h.key("ctrl+g")
	groups := h.rpc.callsOf("_com.wonderful/workspace/grouping")
	if len(groups) != 1 || groups[0].Params["grouping"] != "cwd" {
		t.Fatalf("Ctrl+G grouping persistence missing: %+v", groups)
	}
	h.key("down")
	h.key("ctrl+t")
	pins := h.rpc.callsOf("_com.wonderful/workspace/pin")
	if len(pins) != 1 || pins[0].Params["pinned"] != true {
		t.Fatalf("Ctrl+T did not use workspace/pin: %+v", pins)
	}
	if len(h.rpc.callsOf("_com.wonderful/dashboard/pin")) != 0 {
		t.Fatal("Ctrl+T still called legacy dashboard/pin")
	}

	// In-flight session/prompt must cancel promptly when the model closes.
	h.m.SelectSession("s1")
	h.runes("long turn")
	cmd := h.m.ApplyKey(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("Enter did not submit session/prompt")
	}
	done := make(chan struct{})
	go func() {
		_ = cmd()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("session/prompt returned before model close")
	case <-time.After(120 * time.Millisecond):
	}
	_ = h.m.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("session/prompt did not cancel when model closed")
	}
	close(block)
}

func TestRewindUppercaseKeysConfirmPreviewAndTranscriptReload(t *testing.T) {
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("_com.wonderful/rewind/list", func(map[string]any) any {
			return map[string]any{
				"points": []map[string]any{
					{"entryId": 11, "createdAt": "2026-12-27T09:00:00Z", "numFileSnapshots": 2, "promptPreview": "first prompt"},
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
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "FUTURE_UNDONE_TEXT"}},
		"_meta":     map[string]any{"com.wonderful/seq": 1},
	})
	if !strings.Contains(h.screen(), "FUTURE_UNDONE_TEXT") {
		t.Fatalf("stale transcript entry missing before rewind:\n%s", h.screen())
	}

	h.runes("/rewind")
	h.key("enter")
	h.key("enter") // picker -> confirm + preview
	if !strings.Contains(h.screen(), "2 affected file(s)") {
		t.Fatalf("confirm phase did not render affected files hint:\n%s", h.screen())
	}
	h.key("S") // uppercase scope
	h.key("F") // uppercase force
	h.key("enter")
	tos := h.rpc.callsOf("_com.wonderful/rewind/to")
	if len(tos) != 1 || tos[0].Params["scope"] != "files" || tos[0].Params["force"] != true {
		t.Fatalf("uppercase S/F keys did not apply: %+v", tos)
	}
	if strings.Contains(h.screen(), "FUTURE_UNDONE_TEXT") {
		t.Fatalf("rewound-away transcript entries still on screen:\n%s", h.screen())
	}
	if loads := h.rpc.callsOf("session/load"); len(loads) != 1 {
		t.Fatalf("rewind/to success did not reload transcript: %+v", loads)
	}
	h.key("U")
	if h.rpc.callCount("_com.wonderful/rewind/undo") != 1 {
		t.Fatal("uppercase U did not trigger rewind/undo")
	}
}

func TestToolGlyphAndNoticeRenderingFix(t *testing.T) {
	h := newHarnessWithConfig(t, nil, func(cfg *app.Config) { cfg.Theme = theme.Terminal() })
	h.ready()
	seedSession(h, "s1", "render-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call_update", "toolCallId": "tc1",
			"title": "main.go", "kind": "read", "status": "completed",
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update":    map[string]any{"sessionUpdate": "compaction", "summary": "summarized older context"},
		"_meta":     map[string]any{"com.wonderful/seq": 2},
	})
	raw := h.m.View().Content
	plain := ansi.Strip(raw)
	if !strings.Contains(plain, "✓ [read] main.go") || strings.Contains(plain, "│ ✓") {
		t.Fatalf("tool glyph/title rendering broken:\n%s", plain)
	}
	if strings.Contains(plain, "· · ") || strings.Contains(plain, "· ⟳ ") {
		t.Fatalf("duplicate notice prefix:\n%s", plain)
	}
	// The leading glyph and [kind] must be colored separately rather than
	// merged into one muted "│ " prefixed run.
	if !regexp.MustCompile(`\x1b\[[0-9;]*m✓\x1b\[m`).MatchString(raw) ||
		!regexp.MustCompile(`\x1b\[[0-9;]*m\[read\]\x1b\[m`).MatchString(raw) {
		t.Fatalf("tool status glyph / [kind] not colorized:\n%q", raw)
	}
	if !regexp.MustCompile(`\x1b\[[0-9;]*m⟳ \x1b\[m(?:\x1b\[[0-9;]*m)?summarized older context`).MatchString(raw) {
		t.Fatalf("compaction line not styled once:\n%q", raw)
	}
}
