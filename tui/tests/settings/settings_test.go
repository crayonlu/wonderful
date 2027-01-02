package settings_test

import (
	"testing"

	"github.com/crayonlu/wonderful/tui/settings"
)

func TestSettingsStateTabsFilterAndActions(t *testing.T) {
	s := settings.NewState(map[string]string{"ui.theme": "terminal", "ui.compact_mode": "false"})
	if s.Tab != settings.TabAppearance || len(s.Visible()) < 15 {
		t.Fatalf("initial continuous list wrong: tab=%d visible=%d", s.Tab, len(s.Visible()))
	}
	// Bool activate toggles and returns typed bool action.
	vis := s.Visible()
	foundCompact := -1
	for i, idx := range vis {
		if s.Rows[idx].Key == "ui.compact_mode" {
			foundCompact = i
			break
		}
	}
	if foundCompact < 0 {
		t.Fatal("Compact mode row not found in Appearance")
	}
	s.Selected = foundCompact
	act := s.Activate()
	if act == nil || act.Value != true {
		t.Fatalf("Bool toggle action = %+v", act)
	}

	// Enum detail chooser flow: Edit opens chooser, Activate (Space) quick-cycles.
	s.Filter = "Shortcut hints"
	s.Filtering = false
	s.Selected = 0
	r := s.SelectedRow()
	if r == nil || r.Key != "ui.shortcut_hints" {
		t.Fatalf("filtered selection = %+v", r)
	}
	if s.Edit() != nil || !s.Choosing {
		t.Fatal("Enum Edit did not open chooser detail view")
	}
	s.Move(1)
	ch := s.CommitChoice()
	if ch == nil || ch.Value != "minimal" || s.Choosing {
		t.Fatalf("CommitChoice = %+v choosing=%v", ch, s.Choosing)
	}

	// Filter searches across all tabs and Esc-like clear resets.
	s.Filter = "multiline"
	vis = s.Visible()
	if len(vis) == 0 || s.Rows[vis[0]].Key != "ui.multiline_default" {
		t.Fatalf("cross-tab filter for multiline failed: %+v", vis)
	}

	// Int step + text commit with clamping.
	s.Filter = "Scroll speed"
	s.Filtering = false
	s.Selected = 0
	v, ok := s.CycleStep(s.SelectedRow(), 1)
	if !ok || v != "55" {
		t.Fatalf("scroll speed step = %q %v", v, ok)
	}
	if s.Edit() != nil || !s.EditInt {
		t.Fatal("Int Edit did not enter edit mode")
	}
	s.EditBuf = "999"
	ia := s.CommitIntEdit()
	if ia == nil || ia.Value != int64(100) {
		t.Fatalf("CommitIntEdit clamp = %+v", ia)
	}
}
