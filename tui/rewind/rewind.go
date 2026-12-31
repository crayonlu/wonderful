// Package rewind implements the rewind checkpoint picker / confirm / result UI
// state machine (issue 0827).
package rewind

import (
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// Phase is the rewind UI phase.
type Phase int

const (
	PhaseLoading Phase = iota
	PhasePicker
	PhaseConfirm
	PhaseResult
)

// Scope selects what a restore touches.
type Scope string

const (
	ScopeBoth         Scope = "both"
	ScopeFiles        Scope = "files"
	ScopeConversation Scope = "conversation"
)

// RewindPointView mirrors the server rewind/list point.
type RewindPointView struct {
	EntryID        uint64 `json:"entryId"`
	CreatedAt      string `json:"createdAt"`
	FileSnapshots  int    `json:"numFileSnapshots"`
	PromptPreview  string `json:"promptPreview"`
	HasFileChanges bool   `json:"hasFileChanges"`
}

// RewindResultView mirrors the server rewind/to result.
type RewindResultView struct {
	Success     bool     `json:"success"`
	Reverted    []string `json:"revertedFiles"`
	Clean       []string `json:"cleanFiles"`
	Conflicts   []string `json:"conflicts"`
	Disclosures []string `json:"disclosures,omitempty"`
	CanUndo     bool     `json:"canUndo"`
	PromptText  string   `json:"promptText,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// UIState is the pure rewind UI state.
type UIState struct {
	Phase    Phase
	Points   []RewindPointView
	Selected int
	Scope    Scope
	Force    bool
	Result   *RewindResultView
	CanUndo  bool
	Hint     string
}

// NewUI starts in the loading phase with the default "both" scope.
func NewUI() *UIState { return &UIState{Phase: PhaseLoading, Scope: ScopeBoth} }

// SetPoints moves to the picker phase with the loaded checkpoints.
func (s *UIState) SetPoints(points []RewindPointView, canUndo bool) {
	s.Points = points
	s.CanUndo = canUndo
	if s.Selected >= len(points) {
		s.Selected = len(points) - 1
	}
	if s.Selected < 0 {
		s.Selected = 0
	}
	s.Phase = PhasePicker
}

// Move changes the highlighted point (wrapping).
func (s *UIState) Move(delta int) {
	if s.Phase != PhasePicker || len(s.Points) == 0 {
		return
	}
	s.Selected = (s.Selected + delta + len(s.Points)) % len(s.Points)
}

// SelectedPoint returns the highlighted checkpoint.
func (s *UIState) SelectedPoint() (RewindPointView, bool) {
	if s.Selected < 0 || s.Selected >= len(s.Points) {
		return RewindPointView{}, false
	}
	return s.Points[s.Selected], true
}

// OpenConfirm moves from picker to the scope/force confirm step.
func (s *UIState) OpenConfirm() bool {
	if s.Phase != PhasePicker {
		return false
	}
	if _, ok := s.SelectedPoint(); !ok {
		s.Hint = "no checkpoint selected"
		return false
	}
	s.Phase = PhaseConfirm
	return true
}

// CycleScope rotates conversation+files -> files -> conversation.
func (s *UIState) CycleScope() {
	switch s.Scope {
	case ScopeBoth:
		s.Scope = ScopeFiles
	case ScopeFiles:
		s.Scope = ScopeConversation
	default:
		s.Scope = ScopeBoth
	}
}

// ToggleForce toggles overwriting an uncheckpointed worktree.
func (s *UIState) ToggleForce() { s.Force = !s.Force }

// ShowResult moves to the result phase.
func (s *UIState) ShowResult(r RewindResultView) {
	s.Result = &r
	s.CanUndo = r.CanUndo
	s.Phase = PhaseResult
	if r.Success {
		s.Hint = "rewound"
	} else {
		s.Hint = r.Error
	}
}

// Back returns from confirm/result to the picker.
func (s *UIState) Back() {
	switch s.Phase {
	case PhaseResult, PhaseConfirm:
		s.Phase = PhasePicker
	}
}

// Render draws the current phase as exactly height lines of at most width
// columns.
func Render(s *UIState, width, height int, th theme.Theme) string {
	_ = th
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	var lines []string
	switch s.Phase {
	case PhaseLoading:
		lines = append(lines, "Rewind — loading checkpoints…")
	case PhasePicker:
		lines = append(lines, fmt.Sprintf("Rewind — choose a checkpoint (%d)", len(s.Points)), "")
		hintLines := 0
		if s.Hint != "" {
			hintLines = 1
		}
		avail := height - 4 - hintLines
		start, end := 0, len(s.Points)
		if len(s.Points) > avail && avail > 0 {
			start, end = rewindWindow(len(s.Points), s.Selected, avail)
		}
		showUp := avail >= 2 && start > 0 && (avail >= 3 || end == len(s.Points))
		showDown := avail >= 2 && end < len(s.Points) && (avail >= 3 || !showUp)
		if showUp {
			lines = append(lines, textutil.Truncate(fmt.Sprintf("  ↑ %d more", start), width))
		}
		for i := start; i < end; i++ {
			p := s.Points[i]
			marker := "  "
			if i == s.Selected {
				marker = "▌ "
			}
			preview := p.PromptPreview
			rest := width - textutil.Width(marker) - 28
			if rest < 8 {
				rest = 8
			}
			lines = append(lines, textutil.Truncate(fmt.Sprintf("%s#%d %s %2d files %s",
				marker, p.EntryID, p.CreatedAt, p.FileSnapshots, textutil.Truncate(preview, rest)), width))
		}
		if showDown {
			lines = append(lines, textutil.Truncate(fmt.Sprintf("  ↓ %d more", len(s.Points)-end), width))
		}
		if s.Hint != "" {
			lines = append(lines, textutil.Truncate("note: "+s.Hint, width))
		}
		lines = append(lines, "", "↑/↓ select · Enter confirm · Esc close")
	case PhaseConfirm:
		lines = append(lines, "Rewind — confirm", "")
		if p, ok := s.SelectedPoint(); ok {
			lines = append(lines, textutil.Truncate(fmt.Sprintf("target: #%d %s", p.EntryID, p.PromptPreview), width))
		}
		lines = append(lines, "scope: "+string(s.Scope))
		lines = append(lines, fmt.Sprintf("force overwrite: %v", s.Force))
		if s.Hint != "" {
			lines = append(lines, textutil.Truncate(s.Hint, width))
		}
		lines = append(lines, "", "S scope · F force · Enter run · Esc back")
	case PhaseResult:
		r := s.Result
		if r == nil {
			lines = append(lines, "Rewind — no result")
			break
		}
		if r.Success {
			lines = append(lines, "Rewind — done", "")
		} else {
			lines = append(lines, "Rewind — not applied", "")
		}
		if r.PromptText != "" {
			lines = append(lines, textutil.Truncate("prompt: "+r.PromptText, width))
		}
		for _, f := range r.Reverted {
			lines = append(lines, textutil.Truncate("reverted: "+f, width))
		}
		for _, f := range r.Conflicts {
			lines = append(lines, textutil.Truncate("conflict: "+f, width))
		}
		for _, d := range r.Disclosures {
			lines = append(lines, textutil.Truncate("side effect: "+d, width))
		}
		if r.Error != "" {
			lines = append(lines, textutil.Truncate("error: "+r.Error, width))
		}
		undo := "undo unavailable"
		if r.CanUndo {
			undo = "U undo restore"
		}
		lines = append(lines, "", undo+" · Esc back")
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Pad(textutil.Truncate(lines[i], width), width)
	}
	return strings.Join(lines, "\n")
}

// rewindWindow computes the visible slice [start, end) of n checkpoints around
// sel so that sel is always visible and the slice plus any ↑/↓ overflow rows
// fits within avail rows.
func rewindWindow(n, sel, avail int) (start, end int) {
	if n <= 0 || avail <= 0 {
		return 0, 0
	}
	if n <= avail {
		return 0, n
	}
	if sel < 0 {
		sel = 0
	}
	if sel >= n {
		sel = n - 1
	}
	if avail == 1 {
		return sel, sel + 1
	}
	if avail == 2 {
		if sel == 0 {
			return 0, 1
		}
		if sel == n-1 {
			return n - 1, n
		}
		return sel, sel + 1
	}
	midSlots := avail - 2
	start = sel - midSlots/2
	if start <= 0 {
		return 0, avail - 1
	}
	if start+(avail-1) >= n {
		return n - (avail - 1), n
	}
	return start, start + midSlots
}
