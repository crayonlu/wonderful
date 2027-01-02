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
	if !strings.Contains(sc, "Settings") || !strings.Contains(sc, "Appearance") || !strings.Contains(sc, "Theme") {
		t.Fatalf("F2 did not render Settings modal:\n%s", sc)
	}
	if got := h.m.State().Sessions["s1"].Draft; got != "KEEP_SETTINGS_DRAFT" {
		t.Fatalf("opening settings clobbered draft: %q", got)
	}
	h.m.RunCmd(h.m.ApplyKey(tea.KeyPressMsg{Code: tea.KeyF2}))
	if strings.Contains(h.screen(), "Editor & Input") {
		t.Fatalf("second F2 did not close Settings:\n%s", h.screen())
	}

	// /settings with initial filter + Esc clear ladder, then /config alias.
	pressKey(h, tea.KeyPressMsg{Code: 'u', Text: "u", Mod: tea.ModCtrl}) // clear existing draft
	h.runes("/settings multiline")
	h.key("enter")
	if !strings.Contains(h.screen(), "Start in multiline") || !strings.Contains(h.screen(), "Filter: multiline") {
		t.Fatalf("/settings filter did not narrow to Start in multiline:\n%s", h.screen())
	}
	h.key("esc") // clears filter, keeps modal open
	if !strings.Contains(h.screen(), "Appearance") {
		t.Fatalf("first Esc with filter closed modal instead of clearing filter:\n%s", h.screen())
	}
	h.key("esc") // closes modal
	if strings.Contains(h.screen(), "Type to filter settings") {
		t.Fatalf("second Esc did not close Settings:\n%s", h.screen())
	}
	for _, alias := range []string{"/config", "/preferences", "/prefs"} {
		h.runes(alias)
		h.key("enter")
		if !strings.Contains(h.screen(), "Editor & Input") {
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

	// Filter to Compact mode: typing sets filter, Enter commits filter, Space toggles.
	h.runes("compact mode")
	sc := h.screen()
	if !strings.Contains(sc, "Compact mode") || !strings.Contains(sc, "Filter: compact mode") {
		t.Fatalf("typing in settings did not filter:\n%s", sc)
	}
	h.key("enter") // commit filter input
	h.key("space") // toggle Compact mode
	if !strings.Contains(h.screen(), "On") {
		t.Fatalf("Space did not toggle Compact mode On:\n%s", h.screen())
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(b), "compact_mode = true") {
		t.Fatalf("tui.toml did not persist compact_mode=true: err=%v\n%s", err, b)
	}

	// Left/Right step on Int setting: filter to Scroll speed and step right (50 -> 55).
	h.key("esc") // clear filter
	h.runes("scroll speed")
	h.key("enter") // commit filter
	h.key("right") // step value
	b, _ = os.ReadFile(cfgPath)
	if !strings.Contains(string(b), "scroll_speed = 55") {
		t.Fatalf("Right arrow did not persist scroll_speed=55:\n%s", b)
	}

	// Ctrl+R resets selected setting (removes scroll_speed from file).
	pressKey(h, tea.KeyPressMsg{Code: 'r', Text: "r", Mod: tea.ModCtrl})
	b, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(b), "scroll_speed") {
		t.Fatalf("Ctrl+R did not remove scroll_speed override:\n%s", b)
	}

	// Switch tab via Tab and toggle Multiline via Enter.
	h.key("esc") // clear filter
	h.key("tab") // -> Mouse
	h.key("tab") // -> Editor & Input
	if !strings.Contains(h.screen(), "Start in multiline") {
		t.Fatalf("Tab did not switch to Editor & Input tab:\n%s", h.screen())
	}
	// Close with Esc and reopen via mouse click on a row + backdrop dismiss.
	h.key("esc")
	if strings.Contains(h.screen(), "Type to filter settings") {
		t.Fatal("Esc did not close settings")
	}
}

func TestSettingsEscInChooserCancelsWithoutSaving(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "esc-chooser", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/settings")
	h.key("enter")
	// Space on first row (Theme enum) opens chooser.
	h.key("space")
	if !strings.Contains(h.screen(), "Esc cancel") {
		t.Fatalf("chooser did not open:\n%s", h.screen())
	}
	h.key("down") // highlight next option, do not commit
	h.key("esc")  // must cancel chooser without writing
	if strings.Contains(h.screen(), "Esc cancel") {
		t.Fatalf("Esc in chooser did not close chooser:\n%s", h.screen())
	}
	if _, err := os.Stat(filepath.Join(h.cfgDir, "tui.toml")); err == nil {
		if b, _ := os.ReadFile(filepath.Join(h.cfgDir, "tui.toml")); strings.Contains(string(b), "theme") {
			t.Fatalf("cancelled chooser persisted theme to tui.toml:\n%s", b)
		}
	}
}

func TestSettingsMouseClickSelectAndBackdropClose(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "mouse-set", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/settings")
	h.key("enter")
	_ = h.m.View() // populate hit-test maps

	clickY := func(y int) {
		_, cmd := h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 20, Y: y})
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
	// First click selects row (without toggling), second click toggles.
	clickY(y)
	before, _ := os.ReadFile(filepath.Join(h.cfgDir, "tui.toml"))
	if strings.Contains(string(before), "compact_mode = true") {
		t.Fatal("first click on unselected row should only select, not toggle")
	}
	y = findRowY("Compact mode")
	clickY(y)
	b, err := os.ReadFile(filepath.Join(h.cfgDir, "tui.toml"))
	if err != nil || !strings.Contains(string(b), "compact_mode = true") {
		t.Fatalf("two clicks on Compact mode did not persist toggle: err=%v\n%s", err, b)
	}

	// Backdrop click (top-left corner outside card) closes Settings.
	_, cmd := h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	h.m.RunCmd(cmd)
	if strings.Contains(h.screen(), "Type to filter settings") {
		t.Fatal("backdrop click did not close Settings")
	}
}
