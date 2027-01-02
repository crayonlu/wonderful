package app_test

import (
	"strings"
	"testing"
)

func seedThreeSessions(h *harness) {
	h.t.Helper()
	for _, s := range []struct{ id, title, cwd, activity string }{
		{"s1", "alpha-session", "/tmp/alpha", "idle"},
		{"s2", "beta-session", "/tmp/beta", "idle"},
		{"s3", "gamma-session", "/tmp/gamma", "working"},
	} {
		row := map[string]any{
			"sessionId": s.id, "title": s.title, "cwd": s.cwd,
			"activity": s.activity, "modelId": "fake/model",
			"lastChangeUnixMs": h.clock.UnixMilli(),
		}
		h.rpc.mu.Lock()
		h.rpc.roster = append(h.rpc.roster, row)
		h.rpc.mu.Unlock()
		h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{row}})
	}
}

func TestAppDashboardSearchAndEscLadder(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)

	h.key("down")
	if !strings.Contains(h.screen(), "▌ ") {
		t.Fatalf("no row selected:\n%s", h.screen())
	}
	h.key("ctrl+/")
	h.runes("beta")
	screen := h.screen()
	if !strings.Contains(screen, "╭ Search ") || !strings.Contains(screen, "› beta") || !strings.Contains(screen, "beta-session") {
		t.Fatalf("search filter not applied:\n%s", screen)
	}
	if strings.Contains(screen, "alpha-session") || strings.Contains(screen, "gamma-session") {
		t.Fatalf("search filter did not exclude other sessions:\n%s", screen)
	}
	h.key("enter") // Grok: Enter confirms search, keeping filter active
	h.key("esc")   // Grok: Esc on list with filter clears filter
	if strings.Contains(h.screen(), "╭ Search ") {
		t.Fatalf("Esc ladder did not close search:\n%s", h.screen())
	}
	if !strings.Contains(h.screen(), "alpha-session") {
		t.Fatalf("Esc did not restore full roster:\n%s", h.screen())
	}
}

func TestAppDashboardGroupingAndPin(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)

	h.key("ctrl+g")
	if !strings.Contains(h.screen(), "/tmp/alpha") || !strings.Contains(h.screen(), "/tmp/beta") {
		t.Fatalf("Ctrl+G did not group by directory:\n%s", h.screen())
	}
	groups := h.rpc.callsOf("_com.wonderful/workspace/grouping")
	if len(groups) != 1 || groups[0].Params["grouping"] != "cwd" {
		t.Fatalf("Ctrl+G did not persist grouping: %+v", groups)
	}
	h.key("down")
	h.key("ctrl+t")
	pins := h.rpc.callsOf("_com.wonderful/workspace/pin")
	if len(pins) != 1 || pins[0].Params["pinned"] != true {
		t.Fatalf("Ctrl+T did not call workspace/pin: %+v", pins)
	}
	if !strings.Contains(h.screen(), "Pinned") {
		t.Fatalf("pinned group not shown:\n%s", h.screen())
	}
}

func TestAppDashboardWorkingCancelNeverDeletes(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)

	// gamma-session is the working row.
	h.selectDashboardRow("gamma-session")
	h.key("ctrl+x")
	h.key("ctrl+x")
	if h.rpc.callCount("session/cancel") == 0 {
		t.Fatalf("Ctrl+X did not cancel working session: %+v", h.rpc.callsOf("session/cancel"))
	}
	cancels := h.rpc.callsOf("session/cancel")
	if cancels[0].Params["sessionId"] != "s3" {
		t.Fatalf("cancelled wrong session: %+v", cancels)
	}
	if h.rpc.callCount("session/delete") != 0 {
		t.Fatalf("working session was deleted: %+v", h.rpc.callsOf("session/delete"))
	}
}

func TestAppDashboardCtrlXArchiveDoubleConfirm(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)
	h.selectDashboardRow("alpha-session")

	h.key("ctrl+x")
	if h.rpc.callCount("_com.wonderful/workspace/archive") != 0 {
		t.Fatal("single Ctrl+X must not archive an idle session")
	}
	if !strings.Contains(h.screen(), "Press Ctrl+X again to archive") {
		t.Fatalf("first Ctrl+X did not arm archive banner:\n%s", h.screen())
	}
	h.clock = h.clock.Add(1e9) // 1s later, inside the 2s window
	h.key("ctrl+x")
	archs := h.rpc.callsOf("_com.wonderful/workspace/archive")
	if len(archs) != 1 || archs[0].Params["sessionId"] != "s1" || archs[0].Params["archived"] != true {
		t.Fatalf("double Ctrl+X did not call workspace/archive: %+v", archs)
	}
	// Archived row disappears from Dashboard but is NOT session/delete'd.
	if strings.Contains(h.screen(), "alpha-session") {
		t.Fatalf("archived session still rendered on Dashboard:\n%s", h.screen())
	}
	if h.rpc.callCount("session/delete") != 0 {
		t.Fatal("archiving via Ctrl+X must never call session/delete")
	}
}

func TestAppDashboardEmptyQuit(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	cmd := h.m.ApplyKey(keyMsg("q"))
	if cmd == nil {
		t.Fatal("q on empty dashboard returned no quit command")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("q on empty dashboard produced no quit message")
	}
}
