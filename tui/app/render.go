package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// View renders the connected TUI on the alternate screen.
func (m *Model) View() tea.View {
	width := clampInt(m.size.Width, minWidth, maxWidth)
	height := clampInt(m.size.Height, minHeight, maxHeight)
	v := tea.NewView(m.renderScreen(width, height))
	v.AltScreen = true
	return v
}

func (m *Model) renderScreen(width, height int) string {
	lines := splitLines(m.renderBase(width, height), height, width)
	m.overlayErrors(lines, width, height)
	m.overlayStatus(lines, width)
	m.overlayPalette(lines, width, height)
	m.overlayModal(lines, width, height)
	for i := range lines {
		lines[i] = textutil.Pad(textutil.Truncate(lines[i], width), width)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderBase(width, height int) string {
	now := m.now().UnixMilli()
	if m.state.View == reducer.ViewSession {
		sid := m.activeSessionID()
		var sm *reducer.SessionModel
		title := "wonderful / Session"
		if sid != "" {
			sm = m.state.Sessions[sid]
			if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
				title = "wonderful / " + row.Title
			} else {
				title = "wonderful / " + sid
			}
		}
		if sm != nil && (sm.IsChild || len(sm.SubagentIDs) > 0) {
			return m.renderSubagentDetail(sid, sm, width, height)
		}
		return transcript.RenderDetail(transcript.DetailModel{
			Title: title, Info: "wf.server.v1", Transcript: sm,
			Draft:      prompt.CollapseForDisplay(m.draftOf(sid)),
			Top:        m.scrollTop,
			FollowTail: m.followTail, Cache: m.cache,
		}, width, height, m.cfg.Theme)
	}
	roster := rosterSlice(m.state)
	rows := dashboard.BuildDashboardRows(roster, m.dashboardOptions(), now)
	counts := map[string]int{}
	for _, r := range roster {
		counts[r.Activity]++
	}
	model := dashboard.DashboardModel{
		Title:      "wonderful / Dashboard",
		HeaderLeft: "wonderful / Dashboard",
		Options:    m.dashboardOptions(),
		Rows:       rows, Counts: counts,
		Dispatch: prompt.CollapseForDisplay(m.draftOf(m.activeSessionID())),
	}
	if m.dashPeek {
		if sid := m.selectedDashboardSession(); sid != "" {
			model.PeekTitle = sid
			if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
				model.PeekTitle = row.Title
			}
			model.PeekLines = peekLines(m.state.Sessions[sid], width)
		}
	}
	return dashboard.RenderDashboard(model, width, height, m.cfg.Theme, now)
}

func peekLines(sm *reducer.SessionModel, width int) []string {
	if sm == nil || len(sm.Entries) == 0 {
		return nil
	}
	start := len(sm.Entries) - 3
	if start < 0 {
		start = 0
	}
	var lines []string
	for _, e := range sm.Entries[start:] {
		text := e.Text
		if text == "" {
			text = e.Title
		}
		if text != "" {
			lines = append(lines, textutil.Truncate(oneLineText(text), maxInt(width-4, 4)))
		}
	}
	return lines
}

func (m *Model) overlayErrors(lines []string, width, height int) {
	idx := height - 3
	if m.notice != "" && idx >= 1 {
		lines[idx] = textutil.Truncate("! "+m.notice, width)
		idx--
	}
	for i := len(m.errors) - 1; i >= 0 && idx >= 1; i-- {
		lines[idx] = textutil.Truncate("! error: "+oneLineText(m.errors[i]), width)
		idx--
	}
}

func (m *Model) overlayStatus(lines []string, width int) {
	line := m.renderStatusLine(width)
	mode := "[SIMPLE]"
	if m.vimMode {
		mode = "[VIM]"
	}
	tag := mode + " " + m.themeName
	if w := textutil.Width(line) + textutil.Width(tag) + 2; w <= width {
		pad := width - textutil.Width(line) - textutil.Width(tag)
		line += strings.Repeat(" ", pad) + tag
	}
	lines[len(lines)-1] = textutil.Pad(textutil.Truncate(line, width), width)
}

func (m *Model) overlayPalette(lines []string, width, height int) {
	if m.paletteKind == paletteNone || height < 4 {
		return
	}
	var body []string
	header := "/ commands"
	if m.paletteKind == paletteAt {
		header = "@ files"
	}
	if m.paletteKind == paletteSlash {
		body = strings.Split(renderSlashPalette(m.palette, m.paletteSelected, width, m.cfg.Theme), "\n")
	} else {
		body = strings.Split(renderAtPalette(m.atCands, m.paletteSelected, width, m.cfg.Theme), "\n")
	}
	available := height - 4
	if len(body) > available {
		body = body[:available]
	}
	block := append([]string{textutil.Truncate(header, width)}, body...)
	block = append(block, textutil.Truncate("↑/↓ select · Tab complete · Enter run/apply · Esc close", width))
	start := len(lines) - 1 - len(block)
	if start < 1 {
		start = 1
	}
	for i, l := range block {
		if start+i < len(lines)-1 {
			lines[start+i] = textutil.Truncate(l, width)
		}
	}
}

func (m *Model) overlayModal(lines []string, width, height int) {
	var modal []string
	switch {
	case m.perm != nil:
		modal = splitLines(prompt.RenderPermissionModal(*m.perm, width, minInt(height-2, 14), m.cfg.Theme), 14, width)
	case m.ask != nil:
		modal = renderAskModal(*m.ask, width, minInt(height-2, 12))
	case m.plan != nil:
		modal = splitLines(planreview.RenderPlanReview(*m.plan, width, minInt(height-2, 18), m.cfg.Theme), 18, width)
	case m.rewind != nil:
		modal = splitLines(rewind.Render(m.rewind, width, minInt(height-2, 14), m.cfg.Theme), 14, width)
	default:
		return
	}
	start := len(lines) - 1 - len(modal)
	if start < 1 {
		start = 1
	}
	for i, l := range modal {
		if start+i < len(lines)-1 {
			lines[start+i] = textutil.Truncate(l, width)
		}
	}
}

func renderAskModal(m prompt.AskModalModel, width, height int) []string {
	var lines []string
	if len(m.Questions) == 0 {
		return nil
	}
	q := m.Questions[m.Page]
	head := "[ask_user]"
	if q.Header != "" {
		head += " " + q.Header
	}
	lines = append(lines, head, q.Question)
	for i, opt := range q.Options {
		mark := "  "
		if m.Checked[m.Page][i] {
			mark = "[x] "
		} else {
			mark = "[ ] "
		}
		lines = append(lines, mark+opt.Label)
	}
	if m.Note != "" {
		lines = append(lines, "note: "+m.Note)
	}
	lines = append(lines, "1-9 select · Enter confirm · Esc cancel")
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func splitLines(s string, height, width int) []string {
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Truncate(lines[i], width)
	}
	return lines
}

func oneLineText(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
}

// dashboardEntryRows returns the navigable non-subagent roster rows in the
// exact order produced by dashboard.BuildDashboardRows.
func dashboardEntryRows(st *reducer.UiState) []reducer.RosterRow {
	if st == nil {
		return nil
	}
	rows := dashboard.BuildDashboardRows(rosterSlice(st), dashboard.DashboardViewOptions{}, time.Now().UnixMilli())
	out := make([]reducer.RosterRow, 0, len(rows))
	for _, r := range rows {
		if r.Kind == dashboard.RowEntry {
			out = append(out, r.Entry)
		}
	}
	return out
}

func rosterSlice(st *reducer.UiState) []reducer.RosterRow {
	if st == nil {
		return nil
	}
	ids := make([]string, 0, len(st.Roster))
	for id := range st.Roster {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]reducer.RosterRow, 0, len(ids))
	for _, id := range ids {
		out = append(out, st.Roster[id])
	}
	return out
}

func sortedRoster(st *reducer.UiState) []reducer.RosterRow { return dashboardEntryRows(st) }
