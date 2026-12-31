package rewind_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func points() []rewind.RewindPointView {
	return []rewind.RewindPointView{
		{EntryID: 11, CreatedAt: "2026-12-27T10:00:00Z", FileSnapshots: 2, PromptPreview: "first prompt", HasFileChanges: true},
		{EntryID: 22, CreatedAt: "2026-12-27T10:05:00Z", FileSnapshots: 1, PromptPreview: "second prompt", HasFileChanges: true},
		{EntryID: 33, CreatedAt: "2026-12-27T10:09:00Z", FileSnapshots: 0, PromptPreview: "third prompt"},
	}
}

func TestRewindUIStateTransitions(t *testing.T) {
	s := rewind.NewUI()
	if s.Phase != rewind.PhaseLoading {
		t.Fatalf("initial phase = %v, want loading", s.Phase)
	}
	s.SetPoints(points(), true)
	if s.Phase != rewind.PhasePicker || s.Selected != 0 {
		t.Fatalf("after SetPoints: phase=%v selected=%d", s.Phase, s.Selected)
	}
	s.Move(1)
	if s.Selected != 1 {
		t.Fatalf("Move(1) selected = %d, want 1", s.Selected)
	}
	s.Move(-1)
	if s.Selected != 0 {
		t.Fatalf("Move(-1) selected = %d, want 0", s.Selected)
	}
	s.Move(-1) // wraps
	if s.Selected != 2 {
		t.Fatalf("Move(-1) wrap selected = %d, want 2", s.Selected)
	}

	// Confirm: scope cycles, force toggles.
	if !s.OpenConfirm() || s.Phase != rewind.PhaseConfirm {
		t.Fatalf("OpenConfirm phase = %v", s.Phase)
	}
	if s.Scope != rewind.ScopeBoth {
		t.Fatalf("default scope = %v", s.Scope)
	}
	s.CycleScope()
	if s.Scope != rewind.ScopeFiles {
		t.Fatalf("scope after cycle = %v, want files", s.Scope)
	}
	s.CycleScope()
	if s.Scope != rewind.ScopeConversation {
		t.Fatalf("scope after 2nd cycle = %v", s.Scope)
	}
	s.CycleScope()
	if s.Scope != rewind.ScopeBoth {
		t.Fatalf("scope after 3rd cycle = %v", s.Scope)
	}
	s.ToggleForce()
	if !s.Force {
		t.Fatal("force toggle did not set")
	}
	s.Back()
	if s.Phase != rewind.PhasePicker {
		t.Fatalf("Back phase = %v, want picker", s.Phase)
	}

	// Result success.
	s.ShowResult(rewind.RewindResultView{Success: true, Reverted: []string{"a.txt"}, CanUndo: true})
	if s.Phase != rewind.PhaseResult || !s.CanUndo || s.Hint != "rewound" {
		t.Fatalf("result state: phase=%v canUndo=%v hint=%q", s.Phase, s.CanUndo, s.Hint)
	}
	// Conflict result (not applied).
	s.ShowResult(rewind.RewindResultView{Success: false, Conflicts: []string{"a.txt"}, Error: "worktree changed"})
	if s.Phase != rewind.PhaseResult || s.CanUndo || s.Hint == "" {
		t.Fatalf("conflict result: phase=%v canUndo=%v hint=%q", s.Phase, s.CanUndo, s.Hint)
	}
	// Empty point list cannot confirm.
	empty := rewind.NewUI()
	empty.SetPoints(nil, false)
	if empty.OpenConfirm() {
		t.Fatal("confirm opened without a checkpoint")
	}
}

func render(t *testing.T, s *rewind.UIState, w, h int) string {
	t.Helper()
	out := rewind.Render(s, w, h, theme.Terminal())
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("rendered %d lines, want %d", len(lines), h)
	}
	for i, l := range lines {
		if textutil.Width(l) != w {
			t.Fatalf("line %d width %d != %d: %q", i, textutil.Width(l), w, l)
		}
	}
	return out
}

func TestRewindPickerAndResultGolden(t *testing.T) {
	dir := filepath.Join("..", "testdata", "rewind")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	picker := rewind.NewUI()
	picker.SetPoints(points(), true)
	picker.Move(1)
	outPicker := render(t, picker, 80, 12) + "\n"

	result := rewind.NewUI()
	result.SetPoints(points(), true)
	result.ShowResult(rewind.RewindResultView{
		Success:     true,
		Reverted:    []string{"a.txt", "pkg/b.go"},
		Disclosures: []string{"side effect not reverted: shell command"},
		CanUndo:     true,
		PromptText:  "first prompt",
	})
	outResult := render(t, result, 80, 12) + "\n"

	cases := []struct {
		name, got string
	}{
		{"rewind_picker_80x12.golden", outPicker},
		{"rewind_result_80x12.golden", outResult},
	}
	for _, c := range cases {
		p := filepath.Join(dir, c.name)
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(p, []byte(c.got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
		}
		if string(want) != c.got {
			t.Fatalf("golden mismatch %s:\n--- want ---\n%s\n--- got ---\n%s", c.name, want, c.got)
		}
	}
}
