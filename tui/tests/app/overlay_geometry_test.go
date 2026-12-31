package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestShortPaletteKeepsFrameAndClickTarget(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	seedSession(h, "s1", "compact", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/")
	for _, size := range []tea.WindowSizeMsg{
		{Width: 80, Height: 24}, {Width: 40, Height: 20}, {Width: 40, Height: 12},
	} {
		h.m.Update(size)
		screen := h.screen()
		if strings.Count(screen, "╭") != 2 || strings.Count(screen, "╰") != 2 ||
			!strings.Contains(screen, "/ commands") || !strings.Contains(screen, "▌ /compact") {
			t.Fatalf("missing frame, heading or first selection at %+v:\n%s", size, screen)
		}
	}
	// Move beyond the first page. The item's screen index is no longer its
	// catalogue index, but clicking it should still open the model picker.
	for range 4 {
		h.key("down")
	}
	screen := h.screen()
	y := findRow(screen, "▌ /model")
	if y < 0 || strings.Contains(screen, "/compact") {
		t.Fatalf("palette did not follow selection:\n%s", screen)
	}
	clickAt(h, displayColOf(strings.Split(screen, "\n")[y], "/model"), y)
	if len(h.rpc.opCalls("model.list")) != 1 || !strings.Contains(h.screen(), "Choose model") {
		t.Fatalf("wrong command at visible row %d:\n%s", y, h.screen())
	}
}

func TestBackdropAtItemHeightDoesNotActivateRow(t *testing.T) {
	h := newHarness(t, nil)
	installPickerHandler(h)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	seedSession(h, "s1", "wide", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/")
	y := findRow(h.screen(), "/model")
	if y < 0 {
		t.Fatal("missing /model row")
	}
	clickAt(h, 175, y)
	if len(h.rpc.opCalls("model.list")) != 0 || strings.Contains(h.screen(), "/ commands") {
		t.Fatal("palette backdrop activated a command or did not dismiss")
	}
	h.runes("/model")
	h.key("enter")
	y = findRow(h.screen(), "gpt-4o")
	if y < 0 {
		t.Fatal("missing model row")
	}
	clickAt(h, 175, y)
	if len(h.rpc.opCalls("model.set")) != 0 || strings.Contains(h.screen(), "Choose model") {
		t.Fatal("picker backdrop changed the model or did not dismiss")
	}
}

func TestCompactFooterKeepsContextAlarm(t *testing.T) {
	h := setupShortcutsHarness(t, 40, 20)
	h.notify("_com.wonderful/roster/changed", map[string]any{"upserted": []any{map[string]any{
		"sessionId": "s1", "title": "short", "cwd": "/tmp/work", "activity": "idle",
		"modelId": "qiniu/qiniu/conatus-free", "contextPercent": 85,
	}}})
	h.m.SelectSession("s1")
	footer := bottomBarLine(t, h, 40)
	if !strings.Contains(footer, "85% ctx") || !strings.Contains(footer, "Enter send") {
		t.Fatalf("narrow footer lost the context alarm or send action: %q", footer)
	}
}
