// Package textutil centralises ANSI-aware width measurement and truncation so
// no view code ever slices a string by byte length (issue 0805).
package textutil

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Width returns the visible cell width of s, ignoring ANSI escape sequences and
// accounting for East-Asian wide characters and grapheme clusters.
func Width(s string) int { return ansi.StringWidth(s) }

// Truncate limits s to at most max visible columns, appending "…" when the
// string is longer. Escape sequences are kept balanced and CJK safe.
func Truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if Width(s) <= max {
		return s
	}
	if max == 1 {
		return ansi.Truncate(s, 1, "")
	}
	return ansi.Truncate(s, max, "…")
}

// Pad truncates or right-pads s to exactly width visible columns.
func Pad(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if w := Width(s); w > width {
		return Truncate(s, width)
	} else if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// StylePad renders s through lipgloss at exactly width columns (ANSI safe).
func StylePad(s string, width int) string {
	return lipgloss.NewStyle().Width(width).MaxWidth(width).Render(Truncate(s, width))
}
