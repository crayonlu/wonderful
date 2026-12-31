// Package shortcuts builds contextual bottom-bar key hints for the TUI
// (issue 0849, Grok Build shortcuts_bar.rs:17). Hint selection is a pure
// function of view/focus/state; Bar only handles width fitting and truncation.
package shortcuts

import "github.com/crayonlu/wonderful/tui/textutil"

// Hint is one `Keys Label` pair shown in the bottom footer.
// Pinned hints survive compact-mode truncation; unpinned ones are dropped
// right to left.
type Hint struct {
	Keys   string
	Label  string
	Pinned bool
}

const separator = " · "

func renderHint(h Hint) string {
	if h.Label == "" {
		return h.Keys
	}
	if h.Label[0] == ' ' {
		return h.Keys + h.Label
	}
	return h.Keys + " " + h.Label
}

// Fit returns the hints that survive width fitting, dropping unpinned hints
// from right to left. Callers paint the returned slice themselves.
func Fit(hints []Hint, width int) []Hint {
	if width <= 0 || len(hints) == 0 {
		return nil
	}
	keep := make([]bool, len(hints))
	for i := range hints {
		keep[i] = true
	}
	visible := func() string {
		var parts []string
		for i, h := range hints {
			if keep[i] {
				parts = append(parts, renderHint(h))
			}
		}
		return joinHints(parts)
	}
	line := visible()
	for textutil.Width(line) > width {
		drop := -1
		for i := len(hints) - 1; i >= 0; i-- {
			if !hints[i].Pinned && keep[i] {
				drop = i
				break
			}
		}
		if drop < 0 {
			break
		}
		keep[drop] = false
		line = visible()
	}
	out := make([]Hint, 0, len(hints))
	for i, h := range hints {
		if keep[i] {
			out = append(out, h)
		}
	}
	return out
}

func joinHints(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += separator
		}
		out += p
	}
	return out
}

// Bar renders hints into one line of at most width visible columns. Pinned
// hints are never dropped; unpinned hints are removed from right to left until
// the result fits. When the pinned hints alone exceed width, the result is
// truncated cleanly with an ellipsis so the width invariant always holds.
func Bar(hints []Hint, width int) string {
	if width <= 0 || len(hints) == 0 {
		return ""
	}
	rendered := make([]string, len(hints))
	keep := make([]bool, len(hints))
	for i, h := range hints {
		rendered[i] = renderHint(h)
		keep[i] = true
	}
	visible := func() string {
		var parts []string
		for i, r := range rendered {
			if keep[i] {
				parts = append(parts, r)
			}
		}
		return joinHints(parts)
	}
	line := visible()
	for textutil.Width(line) > width {
		drop := -1
		for i := len(hints) - 1; i >= 0; i-- {
			if !hints[i].Pinned && keep[i] {
				drop = i
				break
			}
		}
		if drop < 0 {
			break
		}
		keep[drop] = false
		line = visible()
	}
	return textutil.Truncate(line, width)
}
