package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSettingsSlashAliasesF2AndEscLadder(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "settings-sess", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("KEEP_SETTINGS_DRAFT")

	// F2 opens settings without touching draft; F2 closes it.
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyF2}))
	sc := h.screen()
	if !strings.Contains(sc, "Settings") || !strings.Contains(sc, "Appearance") || !strings.Contains(sc, "Theme") ||
		!strings.Contains(sc, "/ to search") || !strings.Contains(sc, "[✗]") {
		t.Fatalf("F2 did not render Grok-style Settings modal:\n%s", sc)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "KEEP_SETTINGS_DRAFT" {
		t.Fatalf("opening settings clobbered draft: %q", got)
	}
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyF2}))
	if strings.Contains(h.screen(), "Settings") {
		t.Fatalf("second F2 did not close Settings:\n%s", h.screen())
	}

	// /settings with initial filter + Esc clear ladder, then aliases.
	pressKey(h, tea.KeyPressMsg{Code: 'u', Text: "u", Mod: tea.ModCtrl})
	h.runes("/settings multiline")
	h.key("enter")
	sc = h.screen()
	if !strings.Contains(sc, "Start in multiline") || !strings.Contains(sc, "search: multiline") {
		t.Fatalf("/settings filter did not narrow to Start in multiline:\n%s", sc)
	}
	h.key("esc") // clears filter, keeps modal open
	if !strings.Contains(h.screen(), "Settings") || strings.Contains(h.screen(), "search: multiline") {
		t.Fatalf("first Esc with filter closed modal instead of clearing filter:\n%s", h.screen())
	}
	h.key("esc") // closes modal
	if strings.Contains(h.screen(), "Settings") {
		t.Fatalf("second Esc did not close Settings:\n%s", h.screen())
	}
	for _, alias := range []string{"/config", "/preferences", "/prefs"} {
		h.runes(alias)
		h.key("enter")
		if !strings.Contains(h.screen(), "Settings") {
			t.Fatalf("alias %s did not open Settings:\n%s", alias, h.screen())
		}
		h.key("esc")
	}
}

func TestSettingsLiveApplyPersistAndReset(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "persist-sess", "/tmp", "idle")
	h.m.SelectSession("s1")
	cfgPath := filepath.Join(h.cfgDir, "tui.toml")

	h.runes("/settings")
	h.key("enter")

	// / enters search mode, typing filters, Enter commits, Space toggles Bool.
	h.key("/")
	h.runes("compact mode")
	sc := h.screen()
	if !strings.Contains(sc, "Compact mode") || !strings.Contains(sc, "search: compact mode") {
		t.Fatalf("search did not filter to Compact mode:\n%s", sc)
	}
	h.key("enter") // commit search
	h.key("space") // Space toggle
	if !strings.Contains(h.screen(), "On") {
		t.Fatalf("Space did not toggle Compact mode On:\n%s", h.screen())
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(b), "compact_mode = true") {
		t.Fatalf("tui.toml did not persist compact_mode=true: err=%v\n%s", err, b)
	}

	// Left/Right step on Int setting: filter to Scroll speed and step right (50 -> 55).
	h.key("esc") // clear filter
	h.key("/")
	h.runes("scroll speed")
	h.key("enter") // commit search
	h.key("right")
	b, _ = os.ReadFile(cfgPath)
	if !strings.Contains(string(b), "scroll_speed = 55") {
		t.Fatalf("Right arrow did not persist scroll_speed=55:\n%s", b)
	}

	// Grok's `d` key resets selected setting (removes scroll_speed from file).
	h.key("d")
	b, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(b), "scroll_speed") {
		t.Fatalf("d did not reset scroll_speed override:\n%s", b)
	}

	// Tab jumps selection to next inline section (Mouse -> Editor & Input).
	h.key("tab")
	if !strings.Contains(h.screen(), "Scroll speed") {
		t.Fatalf("Tab from search did not land on Mouse section:\n%s", h.screen())
	}
	h.key("tab")
	if !strings.Contains(h.screen(), "Start in multiline") || !strings.Contains(h.screen(), "Editor & Input") {
		t.Fatalf("second Tab did not land on Editor & Input section:\n%s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Settings") {
		t.Fatal("Esc did not close settings")
	}
}

func TestSettingsDetailChooserViewAndEscCancel(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "chooser-detail", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/settings")
	h.key("enter")

	// Enter on Theme (Enum) opens detail chooser with breadcrumb title and descriptions.
	h.key("enter")
	sc := h.screen()
	if !strings.Contains(sc, "Settings › Theme") || !strings.Contains(sc, "Esc cancel") ||
		(!strings.Contains(sc, "●") && !strings.Contains(sc, "◉")) || !strings.Contains(sc, "Monochrome") {
		t.Fatalf("detail chooser view missing Grok elements:\n%s", sc)
	}
	h.key("down") // move cursor highlight (not committed yet)
	h.key("esc")  // cancel chooser -> back to list, nothing saved
	sc = h.screen()
	if strings.Contains(sc, "Settings › Theme") || !strings.Contains(sc, "Settings") {
		t.Fatalf("Esc did not return from detail chooser to main settings list:\n%s", sc)
	}
	if b, _ := os.ReadFile(filepath.Join(h.cfgDir, "tui.toml")); strings.Contains(string(b), "theme") {
		t.Fatalf("cancelled detail chooser wrote theme to disk:\n%s", b)
	}
}

func TestSettingsMouseClickSelectAndBackdropClose(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "mouse-set", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/settings")
	h.key("enter")
	_ = h.m.View()

	clickAt := func(x, y int) {
		_, cmd := h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
		h.m.RunCmd(cmd)
		_ = h.m.View()
	}
	findRowY := func(sub string) int {
		for i, l := range strings.Split(h.screen(), "\n") {
			if strings.Contains(l, sub) {
				return i
			}
		}
		return -1
	}

	y := findRowY("Compact mode")
	if y < 0 {
		t.Fatalf("Compact mode row not rendered:\n%s", h.screen())
	}
	clickAt(20, y) // first click selects
	before, _ := os.ReadFile(filepath.Join(h.cfgDir, "tui.toml"))
	if strings.Contains(string(before), "compact_mode = true") {
		t.Fatal("first click on unselected row should only select, not toggle")
	}
	y = findRowY("Compact mode")
	clickAt(20, y) // second click opens/edits -> Bool toggles
	b, err := os.ReadFile(filepath.Join(h.cfgDir, "tui.toml"))
	if err != nil || !strings.Contains(string(b), "compact_mode = true") {
		t.Fatalf("second click on Bool row did not persist toggle: err=%v\n%s", err, b)
	}

	// Clicking the [✗] button on the top-right border closes Settings.
	lines := strings.Split(h.screen(), "\n")
	closeX, closeY := -1, -1
	for i, l := range lines {
		if idx := strings.Index(l, "[✗]"); idx >= 0 {
			closeX, closeY = idx+1, i
			break
		}
	}
	if closeX < 0 {
		t.Fatal("[✗] close button missing from card top border")
	}
	clickAt(closeX, closeY)
	if strings.Contains(h.screen(), "Settings") {
		t.Fatal("clicking [✗] did not close Settings")
	}

	// Backdrop click also closes.
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyF2}))
	clickAt(0, 0)
	if strings.Contains(h.screen(), "Settings") {
		t.Fatal("backdrop click did not close Settings")
	}
}
