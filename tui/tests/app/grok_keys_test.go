package app_test

import (
	"context"
	"github.com/crayonlu/wonderful/tui/app"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestGrokDashboardSearchViaCtrlSlashAndLegacyCtrlUnderscore(t *testing.T) {
	for _, chord := range []tea.KeyPressMsg{
		{Code: '/', Mod: tea.ModCtrl}, // Kitty keyboard protocol
		{Code: '_', Mod: tea.ModCtrl}, // legacy terminal 0x1f byte -> ctrl+_
	} {
		h := newHarness(t, nil)
		h.ready()
		seedThreeSessions(h)
		_, cmd := h.m.Update(chord)
		h.m.RunCmd(cmd)
		sc := h.screen()
		if !strings.Contains(sc, "╭ Search ") {
			t.Fatalf("Ctrl+/ (Code=%v) did not open search mode:\n%s", chord.Code, sc)
		}
		h.runes("beta")
		if strings.Contains(h.screen(), "alpha-session") {
			t.Fatalf("live search did not filter rows:\n%s", h.screen())
		}
		h.key("enter") // Grok Enter keeps filter
		if strings.Contains(h.screen(), "╭ Search ") || !strings.Contains(h.screen(), "Filtered: \"beta\"") {
			t.Fatalf("Enter did not keep filter & close search box:\n%s", h.screen())
		}
	}
}

func TestGrokDashboardCtrlRRenamesRowWithoutResumePicker(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "before-name", "/tmp", "idle")
	_ = h.m.View()

	h.key("down") // select s1 row
	baseListCalls := h.rpc.callCount("session/list")
	h.key("ctrl+r")
	if strings.Contains(h.screen(), "Resume session") {
		t.Fatalf("Dashboard Ctrl+R opened resume picker instead of rename:\n%s", h.screen())
	}
	if h.rpc.callCount("session/list") != baseListCalls {
		t.Fatal("Dashboard Ctrl+R must not fetch session/list for resume")
	}
	if !strings.Contains(h.screen(), "Rename:") {
		t.Fatalf("rename input not shown:\n%s", h.screen())
	}
	// Select-all / clear via Ctrl+U then type new title and Enter.
	h.key("ctrl+u")
	h.runes("after-renamed")
	h.key("enter")
	titles := h.rpc.callsOf("session/set_title")
	if len(titles) != 1 || titles[0].Params["title"] != "after-renamed" || titles[0].Params["sessionId"] != "s1" {
		t.Fatalf("rename did not send session/set_title: %+v", titles)
	}
	if h.m.State().Roster["s1"].Title != "after-renamed" || !strings.Contains(h.screen(), "after-renamed") {
		t.Fatalf("local roster title not updated immediately:\n%s", h.screen())
	}
}

func TestGrokTabSwitchesFocusAndCtrlBackslashTogglesDashboard(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "toggle-me", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.key("esc") // unfocus prompt if focused

	h.m.ApplyKey(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Ctrl+\\ in session did not open Dashboard: %v", h.m.State().View)
	}
	// Tab focuses dispatch input; typing goes to draft.
	h.key("tab")
	h.runes("hello dispatch")
	_ = h.m.View()
	if !strings.Contains(h.screen(), "hello dispatch") {
		t.Fatalf("Tab did not focus dispatch input:\n%s", h.screen())
	}
	// Ctrl+\ on Dashboard toggles back to the session view.
	_, cmd := h.m.Update(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	h.m.RunCmd(cmd)
	if h.m.State().View != reducer.ViewSession {
		t.Fatalf("Ctrl+\\ on Dashboard did not toggle back to session: %v", h.m.State().View)
	}
}

func TestGrokGlobalKeysCopyMultilinePasteAndArrowDashboard(t *testing.T) {
	copied := ""
	pngPath := writeSamplePNG(t)
	rawPNG, _ := os.ReadFile(pngPath)
	h := newHarnessWithConfig(t, nil, func(cfg *app.Config) {
		cfg.CopyFunc = func(s string) error { copied = s; return nil }
		cfg.PasteMediaFunc = func(ctx context.Context) ([]byte, string, error) { return rawPNG, "", nil }
	})
	h.ready()
	seedSession(h, "s1", "global-keys", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": "latest reply body"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})

	// Ctrl+O copies latest reply (same as /copy).
	h.m.ApplyKey(ctrlRune('o'))
	if copied != "latest reply body" {
		t.Fatalf("Ctrl+O copied %q, want latest reply body", copied)
	}

	// Ctrl+M in focused prompt toggles multiline instead of opening model picker.
	h.m.ApplyKey(tea.KeyPressMsg{Code: 'm', Mod: tea.ModCtrl})
	_ = h.m.View()
	if strings.Contains(h.screen(), "Choose model") || !strings.Contains(h.screen(), "Multiline mode: on") {
		t.Fatalf("Ctrl+M in prompt did not toggle multiline:\n%s", h.screen())
	}
	// Unfocus prompt -> Ctrl+M opens model picker.
	h.key("esc")
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('m')))
	if !strings.Contains(h.screen(), "Choose model") {
		t.Fatalf("Ctrl+M on scrollback did not open model picker:\n%s", h.screen())
	}
	h.key("esc")

	// Ctrl+V pastes clipboard image as attachment chip (Grok macOS/Linux paste).
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl}))
	_ = h.m.View()
	if !strings.Contains(h.screen(), "▣ 1:clip-") {
		t.Fatalf("Ctrl+V did not attach clipboard image chip:\n%s", h.screen())
	}

	// Left arrow on empty focused prompt opens Dashboard (remove draft first with Ctrl+U).
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('u')))
	_ = h.m.View()
	// Ensure prompt focused and draft empty by setting a fresh session state.
	h.m.SelectSession("s1")
	h.key("left")
	if h.m.State().View != reducer.ViewDashboard {
		t.Fatalf("Left arrow on empty prompt did not open Dashboard: %v", h.m.State().View)
	}
}

func TestGrokCtrlQDoublePressQuitsAndArchivedVisibleInResume(t *testing.T) {
	// Archived session is hidden on Dashboard but present in /resume picker.
	h := newHarness(t, func(r *fakeRPC) {
		r.setHandler("session/list", func(map[string]any) any {
			return map[string]any{"sessions": []map[string]any{
				{"sessionId": "arch-1", "title": "archived-history-task", "cwd": "/tmp", "archived": true},
			}}
		})
	})
	h.ready()
	h.notify("_com.wonderful/roster/changed", map[string]any{
		"upserted": []any{map[string]any{"sessionId": "arch-1", "title": "archived-history-task", "activity": "inactive", "archived": true}},
	})
	_ = h.m.View()
	if strings.Contains(h.screen(), "archived-history-task") {
		t.Fatalf("archived session still visible on Dashboard:\n%s", h.screen())
	}
	// Enter session view (e.g. s-main) so Ctrl+R is Grok's resume chord.
	seedSession(h, "s-live", "live-task", "/tmp", "idle")
	h.m.SelectSession("s-live")
	_ = h.m.View()
	h.m.RunCmd(h.m.ApplyKey(ctrlRune('r')))
	if !strings.Contains(h.screen(), "archived-history-task") || !strings.Contains(h.screen(), "archived") {
		t.Fatalf("archived session not findable in /resume picker:\n%s", h.screen())
	}
	h.key("enter")
	if h.rpc.callCount("session/load") == 0 {
		t.Fatal("Enter on archived session in /resume did not call session/load")
	}

	// Ctrl+Q needs two presses within 1s to quit.
	h2 := newHarness(t, nil)
	h2.ready()
	_, cmd := h2.m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	h2.m.RunCmd(cmd)
	if isQuitCmd(cmd) {
		t.Fatal("first Ctrl+Q must not quit immediately")
	}
	_, cmd = h2.m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("second Ctrl+Q within 1s returned nil quit command")
	}
	foundQuit := false
	if b, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range b {
			if _, ok := c().(tea.QuitMsg); ok {
				foundQuit = true
			}
		}
	} else if _, ok := cmd().(tea.QuitMsg); ok {
		foundQuit = true
	}
	if !foundQuit {
		t.Fatal("second Ctrl+Q did not emit tea.QuitMsg")
	}
}
