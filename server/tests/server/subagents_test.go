package server_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

// TestSubagentCapabilityGateSuppressesAnnouncements: a client that did not
// declare clientCapabilities.subagents must receive zero subagent_update
// bytes, while a declaring client receives them (issue 0815 AC-1).
func TestSubagentCapabilityGateSuppressesAnnouncements(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("parent done", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("child done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	plain := h.dial(nil)
	withSub := h.dial(map[string]any{"subagents": map[string]any{}})
	sid := h.newSession(plain, "gate")
	// Both clients view the same parent session: plain has no subagents
	// capability, withSub declared it.
	withSub.mustCall("session/load", map[string]any{"sessionId": sid})
	withSub.mustCall("_com.wonderful/roster/subscribe", map[string]any{})
	plain.mustCall("_com.wonderful/roster/subscribe", map[string]any{})

	plain.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("hello")})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h.spawnViaDriver(ctx, sid, "child work")

	// Give both pumps time to deliver whatever they will deliver.
	time.Sleep(300 * time.Millisecond)
	if n := plain.count(subagentUpdate); n != 0 {
		t.Fatalf("client without subagents capability received %d subagent_update frames", n)
	}
	if n := withSub.count(subagentUpdate); n < 2 {
		t.Fatalf("client with subagents capability received %d subagent_update frames, want >= 2 (start+stop)", n)
	}
}

// TestSubagentUpdatePureMappingStates covers the ACP state/stopReason mapping
// table exactly (0815 AC-2).
func TestSubagentUpdatePureMappingStates(t *testing.T) {
	cases := []struct{ reason, state, stop string }{
		{"completed", "idle", "end_turn"},
		{"aborted", "idle", "cancelled"},
		{"error", "idle", "error"},
		{"max_tokens", "idle", "error"},
		{"weird", "unknown", ""},
	}
	for _, tc := range cases {
		state, stop := app.MapStopReason(tc.reason)
		if state != tc.state || stop != tc.stop {
			t.Errorf("MapStopReason(%q) = (%q,%q), want (%q,%q)", tc.reason, state, stop, tc.state, tc.stop)
		}
	}
	for _, st := range []string{"running", "requires_action"} {
		upd := app.ToSubagentUpdate(app.SubagentBinding{ChildSessionID: "c1", ParentSessionID: "p1", State: st})
		inner, _ := upd["state"].(map[string]any)
		if inner["state"] != st {
			t.Errorf("state %q not propagated: %+v", st, upd)
		}
		if _, has := inner["stopReason"]; has {
			t.Errorf("state %q must not carry stopReason", st)
		}
	}
	upd := app.ToSubagentUpdate(app.SubagentBinding{ChildSessionID: "c1", ParentSessionID: "p1", State: "unknown"})
	inner, _ := upd["state"].(map[string]any)
	if _, has := inner["state"]; has {
		t.Errorf("unknown state must omit the patch, got %+v", inner)
	}
	if upd["sessionId"] != "c1" {
		t.Errorf("subagent_update must carry the child as sessionId, got %v", upd["sessionId"])
	}
	meta, _ := upd["_meta"].(map[string]any)
	if meta == nil || meta["com.wonderful/subagent"] == nil {
		t.Errorf("child->parent attribution missing from _meta: %+v", upd)
	}
	// Idle with a stop reason must render stopReason in the patch.
	idle := app.ToSubagentUpdate(app.SubagentBinding{ChildSessionID: "c1", ParentSessionID: "p1", State: "idle", StopReason: "cancelled"})
	is, _ := idle["state"].(map[string]any)
	if is["state"] != "idle" || is["stopReason"] != "cancelled" {
		t.Errorf("idle+cancelled patch = %+v", is)
	}
}

// TestLateAttachReceivesChildAnnouncementBeforeChildEvents: a client attaching
// after children exist receives every announcement, parent-attributed, and all
// child stream frames come strictly after their announcement (0815 AC-3).
func TestLateAttachReceivesChildAnnouncementBeforeChildEvents(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("parent", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("child", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	early := h.dial(map[string]any{"subagents": map[string]any{}})
	sid := h.newSession(early, "late")
	early.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := h.spawnViaDriver(ctx, sid, "child"); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if n := early.waitFor(10*time.Second, subagentUpdate); n == nil {
		t.Fatal("early client never saw the announcement")
	}

	late := h.dial(map[string]any{"subagents": map[string]any{}})
	late.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	ann := late.waitFor(10*time.Second, subagentUpdate)
	if ann == nil {
		t.Fatalf("late attach received no subagent announcement; frames=%d", len(late.all()))
	}
	// Parent attribution: outer sessionId must be the direct parent.
	params, _ := ann["params"].(map[string]any)
	if params["sessionId"] != sid {
		t.Fatalf("announcement sessionId = %v, want parent %s", params["sessionId"], sid)
	}
	childID := h.srv.SubagentIDs(sid)[0]
	upd, _ := params["update"].(map[string]any)
	if upd["sessionId"] != childID {
		t.Fatalf("announcement child id = %v, want %s", upd["sessionId"], childID)
	}
	// Any child stream frame must come after its announcement.
	for i, n := range late.all() {
		if n["method"] != "session/update" {
			continue
		}
		pp, _ := n["params"].(map[string]any)
		uu, _ := pp["update"].(map[string]any)
		if uu != nil && uu["sessionUpdate"] == "subagent_child_event" && pp["sessionId"] == sid {
			annIdx := -1
			for j, m := range late.all() {
				if subagentUpdate(m) {
					annIdx = j
				}
			}
			if annIdx < 0 || annIdx > i {
				t.Fatalf("child event at %d precedes its announcement (%d)", i, annIdx)
			}
		}
	}
}

// TestChildSessionForbidsPromptLoadClose enforces ACP child-control rules.
func TestChildSessionForbidsPromptLoadClose(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("parent", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("child", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(map[string]any{"subagents": map[string]any{}})
	sid := h.newSession(c, "childctl")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := h.spawnViaDriver(ctx, sid, "child"); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if c.waitFor(10*time.Second, subagentUpdate) == nil {
		t.Fatal("no announcement")
	}
	childID := h.srv.SubagentIDs(sid)[0]
	cwd := mustAbs(t)
	for _, m := range []string{"session/prompt", "session/load", "session/resume", "session/close", "session/delete"} {
		_, perr := c.call(m, map[string]any{"sessionId": childID, "cwd": cwd, "prompt": promptText("x"), "confirm": true})
		if perr == nil {
			t.Errorf("%s on a child session must be rejected", m)
		} else if !strings.HasPrefix(perr.Data.Code, "WF") {
			t.Errorf("%s rejection must carry a WF code, got %+v", m, perr)
		}
	}
	if _, perr := c.call("session/cancel", map[string]any{"sessionId": childID}); perr != nil {
		t.Errorf("session/cancel on a child must be allowed: %+v", perr)
	}
	// Cancel must surface as idle/cancelled on the parent stream.
	n := c.waitFor(10*time.Second, func(m map[string]any) bool {
		if !subagentUpdate(m) {
			return false
		}
		p, _ := m["params"].(map[string]any)
		u, _ := p["update"].(map[string]any)
		st, _ := u["state"].(map[string]any)
		return st["state"] == "idle" && st["stopReason"] == "cancelled"
	})
	if n == nil {
		t.Fatal("child cancel did not emit idle/cancelled")
	}
}

var _ = json.Marshal
