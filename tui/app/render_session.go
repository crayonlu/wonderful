package app

import (
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

const (
	placeholderFocused   = "Ask wonderful… (/ commands · @ files · Alt+Enter newline · ? help)"
	placeholderUnfocused = "Scrollback · Space/i to type · ↑/↓ scroll · Tab expand · Esc dashboard"
	composerMaxLines     = 4
)

// renderSessionLines renders the full themed session detail view.
func (m *Model) renderSessionLines(width, height int) []string {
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
		return strings.Split(m.renderSubagentDetail(sid, sm, width, height), "\n")
	}

	th := m.cfg.Theme
	lines := m.sessionHeaderLines(title, width)
	composer := m.renderComposerLines(sid, width)
	var search []string
	if m.searchActive {
		search = []string{m.renderSearchBar(width)}
	}
	var live []string
	if row, ok := m.state.Roster[sid]; ok && row.Activity == "working" {
		label := spinnerFrame(m.spinnerFrame) + " Working… " +
			strconv.FormatInt(m.turnSeconds(sid), 10) + "s · Ctrl+X interrupt"
		live = append(live, paint(th, "working", true, textutil.Truncate(label, width)))
	}
	if badge := m.followUpBadge(sid); badge != "" && m.isWorking(sid) {
		live = append(live, paint(th, "working", false, textutil.Truncate(badge, width)))
	}
	body := height - len(lines) - len(live) - len(search) - len(composer) - 1
	if body < 0 {
		body = 0
	}
	lines = append(lines, m.styledViewport(sm, width, body, m.scrollTop)...)
	lines = append(lines, live...)
	lines = append(lines, search...)
	m.composerTop = len(lines)
	lines = append(lines, composer...)
	lines = append(lines, "")
	return finalizeScreen(lines, width, height)
}

func (m *Model) sessionHeaderLines(title string, width int) []string {
	pill := ""
	if !m.followTail {
		pill = "↑ Scrolled · End to follow"
	}
	return headerLines(m.cfg.Theme, title, rosterCounts(m.state), width, pill)
}

// styledViewport renders only the visible transcript window, preserving each
// line's semantic Kind so the app can apply theme-aware styling.
func (m *Model) styledViewport(sm *reducer.SessionModel, width, body, top int) []string {
	if body <= 0 || sm == nil {
		return nil
	}
	reqTop := top
	if m.followTail {
		reqTop = -1
	}
	res := transcript.RenderViewportLines(sm, width, body, reqTop, m.cache)
	visible := res.Lines
	if len(visible) > body {
		visible = visible[:body]
	}
	out := styleTranscriptLines(m.cfg.Theme, visible, spinnerFrame(m.spinnerFrame))
	if m.searchActive && m.searchQuery != "" {
		matches := m.searchMatchSet()
		for i, l := range visible {
			if matches[res.Top+i] {
				out[i] = paint(m.cfg.Theme, "needs_input", true, textutil.Truncate(l.Text, width))
			}
		}
	}
	for len(out) < body && len(out) < len(res.Lines) {
		out = append(out, paint(m.cfg.Theme, "", false, res.Lines[len(out)].Text))
	}
	for len(out) < body {
		out = append(out, "")
	}
	for i := range out {
		out[i] = fitStyledLine(out[i], width)
	}
	return out
}

// renderComposerLines renders the composer divider and 1..4 draft lines.
func (m *Model) renderComposerLines(sid string, width int) []string {
	th := m.cfg.Theme
	focused := m.promptFocused
	slot := "muted"
	if focused {
		slot = "accent"
	}
	out := []string{paint(th, slot, false, strings.Repeat("─", width))}
	prefix := paint(th, slot, true, "› ")
	if width < 3 {
		return append(out, fitStyledLine(prefix, width))
	}
	avail := width - 2
	draft := m.draftOf(sid)
	if draft == "" {
		placeholder := placeholderUnfocused
		if focused {
			placeholder = placeholderFocused
			if m.isWorking(sid) {
				placeholder = placeholderWorking
			}
			out = append(out, prefix+paint(th, "accent", true, "▏")+
				paint(th, "muted", false, textutil.Truncate(placeholder, avail-1)))
			return out
		}
		out = append(out, prefix+paint(th, "muted", false, textutil.Truncate(placeholder, avail)))
		return out
	}
	cursor := m.cursorOf(sid)
	// 0838: collapse long pastes for display only; the stored draft stays intact.
	if strings.Count(draft, "\n") > prompt.PasteLineThreshold {
		draft = prompt.CollapseForDisplay(draft)
		cursor = len([]rune(draft))
	}
	display := composerDisplayLines(th, draft, cursor, avail, focused)
	out = append(out, prefix+display[0])
	for _, l := range display[1:] {
		out = append(out, paint(th, slot, false, "  ")+l)
	}
	return out
}

// composerDisplayLines lays out draft lines (up to composerMaxLines) with a
// visible rune cursor ▏ and safe horizontal/vertical scrolling.
func composerDisplayLines(th theme.Theme, draft string, cursor, avail int, focused bool) []string {
	if avail < 1 {
		avail = 1
	}
	rawLines := strings.Split(draft, "\n")
	cursorLine, cursorCol := 0, 0
	remaining := cursor
	for i, line := range rawLines {
		n := len([]rune(line))
		if remaining <= n {
			cursorLine, cursorCol = i, remaining
			break
		}
		remaining -= n + 1
		if i == len(rawLines)-1 {
			cursorLine, cursorCol = i, n
		}
	}
	start := 0
	if len(rawLines) > composerMaxLines {
		start = clampInt(cursorLine-composerMaxLines+1, 0, len(rawLines)-composerMaxLines)
	}
	visible := rawLines[start:minInt(start+composerMaxLines, len(rawLines))]
	cursorLine -= start
	out := make([]string, 0, len(visible))
	for i, line := range visible {
		out = append(out, composerLineDisplay(th, line, avail, focused && i == cursorLine,
			cursorCol, i == 0 && start == 0))
	}
	return out
}

func composerLineDisplay(th theme.Theme, line string, avail int, showCursor bool, cursorCol int, isFirst bool) string {
	runes := []rune(line)
	if cursorCol < 0 {
		cursorCol = 0
	}
	if cursorCol > len(runes) {
		cursorCol = len(runes)
	}
	budget := avail
	if showCursor {
		budget--
		if budget < 0 {
			budget = 0
		}
	}
	start := 0
	if showCursor {
		w := 0
		for i := cursorCol - 1; i >= 0; i-- {
			cw := textutil.Width(string(runes[i]))
			if w+cw > budget {
				break
			}
			w += cw
			start = i
		}
	}
	var before, after string
	w := 0
	for i := start; i < len(runes); i++ {
		cw := textutil.Width(string(runes[i]))
		if w+cw > budget {
			break
		}
		w += cw
		if showCursor && i == cursorCol {
			after = string(runes[i:])
			break
		}
		before += string(runes[i])
	}
	if showCursor && cursorCol < start {
		before = ""
	}
	_ = isFirst
	var b strings.Builder
	b.WriteString(paint(th, "", false, before))
	if showCursor {
		b.WriteString(paint(th, "accent", true, "▏"))
		b.WriteString(paint(th, "", false, after))
	}
	return fitStyledLine(b.String(), avail)
}
