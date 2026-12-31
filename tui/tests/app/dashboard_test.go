package app_test

import (
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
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
	h.key("/")
	h.runes("beta")
	screen := h.screen()
	if !strings.Contains(screen, "╭ Search ") || !strings.Contains(screen, "› beta") || !strings.Contains(screen, "beta-session") {
		t.Fatalf("search filter not applied:\n%s", screen)
	}
	if strings.Contains(screen, "alpha-session") || strings.Contains(screen, "gamma-session") {
		t.Fatalf("search filter did not exclude other sessions:\n%s", screen)
	}
	h.key("esc") // closes search (filter remains for the next ladder step)
	h.key("esc") // clears filter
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

func TestAppDashboardDeleteDoubleConfirm(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)
	h.selectDashboardRow("alpha-session")

	h.key("delete")
	if h.rpc.callCount("session/delete") != 0 {
		t.Fatal("single Delete must not delete the session")
	}
	h.clock = h.clock.Add(1e9) // 1s later, inside the 2s window
	h.key("delete")
	dels := h.rpc.callsOf("session/delete")
	if len(dels) != 1 || dels[0].Params["sessionId"] != "s1" || dels[0].Params["confirm"] != true {
		t.Fatalf("double-confirm delete did not fire correctly: %+v", dels)
	}

	// Expired window: another session must not be deleted.
	h.selectDashboardRow("beta-session")
	h.key("delete")
	h.clock = h.clock.Add(3 * 1e9)
	h.key("delete")
	if h.rpc.callCount("session/delete") != 1 {
		t.Fatalf("expired delete window still deleted: %+v", h.rpc.callsOf("session/delete"))
	}
}

func TestAppDashboardDetailCycle(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)
	h.selectDashboardRow("alpha-session")
	h.key("enter")
	if h.m.State().View != reducer.ViewSession || h.m.State().ActiveSessionID != "s1" {
		t.Fatalf("Enter did not open first session: view=%v active=%q",
			h.m.State().View, h.m.State().ActiveSessionID)
	}
	h.key("]")
	if h.m.State().ActiveSessionID != "s2" {
		t.Fatalf("] did not cycle to second session: %q", h.m.State().ActiveSessionID)
	}
	h.key("[")
	if h.m.State().ActiveSessionID != "s1" {
		t.Fatalf("[ did not cycle back: %q", h.m.State().ActiveSessionID)
	}
}

func TestAppInlineDiffExpandedToolCard(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "diff-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc1",
			"title":         "edit main.go",
			"status":        "completed",
			"content": []any{
				map[string]any{"type": "diff", "path": "main.go", "oldText": "old line\n", "newText": "new line\n"},
			},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	if !strings.Contains(h.screen(), "± main.go") {
		t.Fatalf("collapsed tool card should keep compact diff summary:\n%s", h.screen())
	}
	h.key("esc")   // unfocus prompt -> CtxScrollback
	h.key("enter") // expand last tool card
	screen := h.screen()
	if !strings.Contains(screen, "main.go  +1 -1") || !strings.Contains(screen, "+ new line") || !strings.Contains(screen, "- old line") {
		t.Fatalf("expanded inline diff hunks not rendered:\n%s", screen)
	}
}

// TestAppDashboardEnterOpensFirstEntryFromHeaderOrMinusOne keeps Enter working
// when m.selected starts on a section header or is reset to -1 by the Esc ladder.
func TestAppDashboardEnterOpensFirstEntryFromHeaderOrMinusOne(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedThreeSessions(h)

	// Esc moves the selection to -1 (no row selected).
	h.key("esc")
	h.key("enter")
	st := h.m.State()
	if st.View != reducer.ViewSession || st.ActiveSessionID == "" {
		t.Fatalf("Enter from -1 did not open first entry: view=%v active=%q", st.View, st.ActiveSessionID)
	}
	want := st.ActiveSessionID
	h.key("esc")
	h.key("esc")   // -1 from dashboard
	h.key("enter") // still on a section header
	if got := h.m.State().ActiveSessionID; h.m.State().View != reducer.ViewSession || got != want {
		t.Fatalf("Enter from header opened %q, want %q", got, want)
	}
}

// TestAppDashboardEmptyQuit: q on an empty dashboard exits cleanly.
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
