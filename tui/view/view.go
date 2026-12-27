// Package view is a pure state -> string projection (issue 0805). It never
// reads global state, environment variables or the network.
package view

import (
	"strings"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// Size is the available terminal cell area.
type Size struct {
	Width  int
	Height int
}

// ViewState is the minimal 0805 state; later issues extend it with dashboard
// rows, transcript blocks and modal overlays without changing Render's purity.
type ViewState struct {
	Title      string
	Lines      []string
	StatusLine string
	Mode       string
}

// Render projects state into a screen string whose every line fits size.Width.
func Render(state ViewState, size Size, th theme.Theme) string {
	if size.Width < 1 {
		size.Width = 1
	}
	if size.Height < 1 {
		size.Height = 1
	}
	header := th.Style("accent").Render(textutil.Truncate(state.Title, size.Width))
	status := th.Style("muted").Render(textutil.Truncate(state.StatusLine, size.Width))
	var b strings.Builder
	b.WriteString(textutil.Pad(headerAndStatus(header, state.Mode, size.Width, th), size.Width))
	b.WriteByte('\n')
	bodyHeight := size.Height - 2
	if bodyHeight < 0 {
		bodyHeight = 0
	}
	for i := 0; i < bodyHeight; i++ {
		line := ""
		if i < len(state.Lines) {
			line = state.Lines[i]
		}
		b.WriteString(th.Style("").Render(textutil.Truncate(line, size.Width)))
		b.WriteByte('\n')
	}
	b.WriteString(textutil.Pad(status, size.Width))
	return strings.TrimRight(b.String(), "\n")
}

func headerAndStatus(header, mode string, width int, th theme.Theme) string {
	if mode == "" {
		return header
	}
	badge := th.Style("muted").Render("[" + mode + "] ")
	left := textutil.Width(header)
	right := textutil.Width(badge)
	if left+right > width {
		return textutil.Truncate(header, width)
	}
	return header + strings.Repeat(" ", width-left-right) + badge
}
