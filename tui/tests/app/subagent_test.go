package app_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
)

func announceSubagent(h *harness, parentID, childID, title, state string, cancelCap bool, seq uint64) {
	h.t.Helper()
	caps := map[string]any{}
	if cancelCap {
		caps["cancel"] = true
	}
	h.notify("session/update", map[string]any{
		"sessionId": parentID,
		"update": map[string]any{
			"sessionUpdate": "subagent_update",
			"sessionId":     childID,
			"subagentId":    childID,
			"title":         title,
			"description":   "worker",
			"state":         map[string]any{"state": state},
			"capabilities":  caps,
		},
		"_meta": map[string]any{"com.wonderful/seq": seq},
	})
}

func TestAppParentSubagentCardsAndReadOnlyChild(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "p1", "parent-session", "/tmp", "idle")
	announceSubagent(h, "p1", "c1", "child-worker", "running", true, 1)
	h.m.SelectSession("p1")

	screen := h.screen()
	if !strings.Contains(screen, "Subagents (1)") || !strings.Contains(screen, "child-worker") {
		t.Fatalf("parent subagent cards not rendered:\n%s", screen)
	}

	// Select the card and open the child.
	h.key("down")
	h.key("enter")
	if h.m.State().ActiveSessionID != "c1" {
		t.Fatalf("Enter did not open child: %q", h.m.State().ActiveSessionID)
	}
	screen = h.screen()
	if !strings.Contains(screen, "child session c1 (read-only observer)") || !strings.Contains(screen, "Esc returns to parent") || !strings.Contains(screen, "Ctrl+X cancels") {
		t.Fatalf("read-only child detail not rendered:\n%s", screen)
	}

	// Typing and Enter on a child must NEVER send session/prompt.
	h.runes("help me")
	h.key("enter")
	if h.rpc.callCount("session/prompt") != 0 {
		t.Fatalf("session/prompt sent to child: %+v", h.rpc.callsOf("session/prompt"))
	}

	// Ctrl+X cancels only when capabilities.cancel is declared.
	h.key("ctrl+x")
	cancels := h.rpc.callsOf("session/cancel")
	if len(cancels) != 1 || cancels[0].Params["sessionId"] != "c1" {
		t.Fatalf("child cancel not sent: %+v", cancels)
	}

	// Esc returns to the direct parent, then to the dashboard.
	h.key("esc")
	if h.m.State().ActiveSessionID != "p1" || h.m.State().View != reducer.ViewSession {
		t.Fatalf("Esc did not return to parent: active=%q view=%v", h.m.State().ActiveSessionID, h.m.State().View)
	}
	h.key("esc")
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("second Esc did not return to dashboard: %v", h.m.State().View)
	}
}

func TestAppChildCancelRequiresCapability(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "p1", "parent-session", "/tmp", "idle")
	announceSubagent(h, "p1", "c1", "no-cancel-child", "idle", false, 1)
	h.m.SelectSession("p1")
	h.key("down")
	h.key("enter")

	if strings.Contains(h.screen(), "Ctrl+X cancels") {
		t.Fatalf("cancel bar shown without capabilities.cancel:\n%s", h.screen())
	}
	h.key("ctrl+x")
	if h.rpc.callCount("session/cancel") != 0 {
		t.Fatalf("session/cancel sent without capability: %+v", h.rpc.callsOf("session/cancel"))
	}
}

func TestAppNestedSubagentEscReturnsOneLevel(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "p1", "parent-session", "/tmp", "idle")
	announceSubagent(h, "p1", "c1", "level-one", "running", false, 1)
	announceSubagent(h, "c1", "c2", "level-two", "running", false, 2)
	h.m.SelectSession("p1")
	h.key("down")
	h.key("enter") // p1 -> c1
	if h.m.State().ActiveSessionID != "c1" {
		t.Fatalf("did not open c1: %q", h.m.State().ActiveSessionID)
	}
	// A child session itself is read-only; nested child c2 is opened directly.
	h.m.SelectSession("c2")
	if h.m.State().ActiveSessionID != "c2" {
		t.Fatalf("did not open c2: %q", h.m.State().ActiveSessionID)
	}
	h.key("esc")
	if h.m.State().ActiveSessionID != "c1" {
		t.Fatalf("Esc from c2 did not return to c1: %q", h.m.State().ActiveSessionID)
	}
	h.key("esc")
	if h.m.State().ActiveSessionID != "p1" {
		t.Fatalf("Esc from c1 did not return to p1: %q", h.m.State().ActiveSessionID)
	}
}
