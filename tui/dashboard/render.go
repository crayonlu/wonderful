package dashboard

import (
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// DashboardModel is the pure input of RenderDashboard.
type DashboardModel struct {
	Title      string
	HeaderLeft string
	Options    DashboardViewOptions
	Rows       []Row
	// Counts holds per-activity totals for the header chips
	// ("needs_input", "working", "idle", ...).
	Counts    map[string]int
	Dispatch  string
	PeekTitle string
	PeekLines []string
}

const footerHint = "↑/↓ select · Enter open · Ctrl+T pin · / search · ? help"

func joinLeftRight(left, right string, width int) string {
	if width < 1 {
		width = 1
	}
	rw := textutil.Width(right)
	if rw >= width {
		return textutil.Truncate(right, width)
	}
	avail := width - rw - 1
	if avail < 0 {
		avail = 0
	}
	l := textutil.Truncate(left, avail)
	gap := width - textutil.Width(l) - rw
	if gap < 0 {
		gap = 0
	}
	return l + strings.Repeat(" ", gap) + right
}

// RenderDashboard renders a dashboard screen of exactly height lines, each at
// most width columns. It is a pure function of the model.
func RenderDashboard(m DashboardModel, width, height int, th theme.Theme, nowMS int64) string {
	_ = th
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	left := m.HeaderLeft
	if left == "" {
		left = m.Title
	}
	chips := fmt.Sprintf("● %d awaiting · ⋮ %d working · ○ %d idle",
		m.Counts["needs_input"], m.Counts["working"], m.Counts["idle"])

	var lines []string
	lines = append(lines, textutil.Pad(joinLeftRight(left, chips, width), width))
	lines = append(lines, textutil.Pad(textutil.Truncate("+ New Agent  Open Previous  worktree: off", width), width))

	dispatch := "> " + m.Dispatch
	if m.Options.SearchActive {
		dispatch = "Search: " + m.Options.Filter
	}
	dispatch = textutil.Truncate(dispatch, width)
	footer := textutil.Truncate(footerHint, width)

	var peek []string
	if m.PeekTitle != "" || len(m.PeekLines) > 0 {
		peek = append(peek, textutil.Truncate("── preview: "+m.PeekTitle+" ──", width))
		for _, pl := range m.PeekLines {
			peek = append(peek, textutil.Truncate("  "+pl, width))
		}
	}
	listSpace := height - len(lines) - 2 - len(peek)
	if listSpace < 0 {
		peek = nil
		listSpace = height - len(lines) - 2
	}
	if listSpace < 0 {
		listSpace = 0
	}

	for i, r := range m.Rows {
		if len(lines) >= 2+listSpace {
			break
		}
		lines = append(lines, renderRow(r, i == m.Options.SelectedIndex, width, nowMS))
	}
	for len(lines) < 2+listSpace {
		lines = append(lines, "")
	}
	for _, pl := range peek {
		if len(lines) < height-2 {
			lines = append(lines, pl)
		}
	}
	lines = append(lines, dispatch, footer)

	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Pad(lines[i], width)
	}
	return strings.Join(lines, "\n")
}

func renderRow(r Row, selected bool, width int, nowMS int64) string {
	switch r.Kind {
	case RowSectionHeader:
		return textutil.Truncate("── "+r.Label+" ("+itoa(r.Count)+")", width)
	case RowMore:
		return textutil.Truncate("  "+r.Label, width)
	default:
		prefix := "  "
		if selected {
			prefix = "▌ "
		}
		title := r.Entry.Title
		if title == "" {
			title = r.Entry.SessionID
		}
		left := prefix + title + " · " + r.Entry.Activity
		if r.Entry.LastTurnSummary != "" {
			left += " · " + oneLine(r.Entry.LastTurnSummary)
		}
		right := relTime(nowMS - r.Entry.LastChangeUnixMS)
		return joinLeftRight(left, right, width)
	}
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func relTime(deltaMS int64) string {
	if deltaMS < 0 {
		deltaMS = 0
	}
	min := deltaMS / 60000
	if min < 1 {
		return "now"
	}
	if min < 60 {
		return fmt.Sprintf("%dm", min)
	}
	h := min / 60
	if h < 24 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dd", h/24)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
