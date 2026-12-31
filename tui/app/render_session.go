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
	placeholderFocused   = "Ask wonderful…"
	placeholderUnfocused = "Type to reply…"
	composerMaxLines     = 4
)

const placeholderShellPrompt = "Run a shell command…"

// renderSessionLines renders the full themed session detail view.
func (m *Model) renderSessionLines(width, height int) []string {
	if m.blockViewerOpen {
		return m.renderBlockViewerLines(width, height)
	}
	sid := m.activeSessionID()
	var sm *reducer.SessionModel
	title := "Session"
	if sid != "" {
		sm = m.state.Sessions[sid]
		if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
			title = row.Title
		} else {
			title = sid
		}
	}
	if sm != nil && (sm.IsChild || len(sm.SubagentIDs) > 0) {
		lines := strings.Split(m.renderSubagentDetail(sid, sm, width, height), "\n")
		for len(lines) < height {
			lines = append(lines, "")
		}
		return finalizeScreen(lines, width, height)
	}

	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := contentWidth(width)
	lines := m.sessionHeaderLines(title, width)
	if height >= 14 {
		lines = append(lines, "") // breathing row below header rule
	}
	var search []string
	if m.searchActive {
		search = []string{insetLine(m.renderSearchBar(inner), pad, width)}
	}
	var live []string
	if row, ok := m.state.Roster[sid]; ok && row.Activity == "working" {
		label := spinnerFrame(m.spinnerFrame) + " Working… " +
			strconv.FormatInt(m.turnSeconds(sid), 10) + "s · Ctrl+X interrupt"
		live = append(live, insetLine(paint(th, "working", true, textutil.Truncate(label, inner)), pad, width))
	}
	if m.isWorking(sid) {
		if badge := m.followUpBadge(sid); badge != "" {
			live = append(live, insetLine(paint(th, "working", false, textutil.Truncate(badge, inner)), pad, width))
		}
		for _, line := range followUpQueueLines(m.followUps[sid], inner) {
			live = append(live, insetLine(paint(th, "working", false, line), pad, width))
		}
	}
	composer := m.renderSessionComposer(sid, width, height, len(lines)+len(live)+len(search))
	reserved := 1 // single bottom footer row
	preComposerGap := 0
	if height >= 12 {
		preComposerGap = 1
	}
	body := height - len(lines) - len(live) - len(search) - len(composer) - reserved - preComposerGap
	if body < 0 {
		preComposerGap = 0
		body = height - len(lines) - len(live) - len(search) - len(composer) - reserved
	}
	if body < 0 {
		body = 0
	}
	viewStart := len(lines)
	lines = append(lines, m.styledViewport(sm, width, body, m.scrollTop, viewStart)...)
	if preComposerGap > 0 {
		lines = append(lines, "")
	}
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
	label := "wonderful"
	if strings.TrimSpace(title) != "" {
		label = "wonderful · " + title
	}
	return headerLines(m.cfg.Theme, label, rosterCounts(m.state), width, pill)
}

// styledViewport renders only the visible transcript window, preserving each
// line's semantic Kind, adding comfortable horizontal margins and 1-row
// breathing space between distinct entries (user turns, thinking, tools, prose).
func (m *Model) styledViewport(sm *reducer.SessionModel, width, body, top, screenY int) []string {
	if body <= 0 {
		return nil
	}
	if sm == nil || len(sm.Entries) == 0 {
		return m.sessionEmptyState(body, width)
	}
	pad := layoutPad(width)
	wrapW := transcriptWrapWidth(width)

	reqTop := top
	if m.followTail {
		reqTop = -1
	}
	res := transcript.RenderViewportLines(sm, wrapW, body, reqTop, m.cache)
	visible := res.Lines
	if len(visible) > body {
		visible = visible[:body]
	}
	var assistants map[string]styledAssistant
	if !m.rawMarkdown {
		assistants = assistantMarkdownMap(sm, visible, wrapW, m.cfg.Theme, m.isWorking(sm.SessionID))
	}
	styled := styleTranscriptLines(m.cfg.Theme, visible, spinnerFrame(m.spinnerFrame), assistants)
	if m.rawMarkdown {
		for i, l := range visible {
			if l.Kind == reducer.EntryAssistantText {
				styled[i] = l.Text
			}
		}
	}
	if m.searchActive && m.searchQuery != "" {
		matches := m.searchMatchSet()
		for i, l := range visible {
			if matches[res.Top+i] {
				styled[i] = paint(m.cfg.Theme, "needs_input", true, textutil.Truncate(l.Text, wrapW))
			}
		}
	}

	// Insert a subtle 1-row vertical gap between distinct entries so turns,
	// thinking lines, tool cards and assistant replies breathe cleanly.
	spaced := make([]string, 0, len(styled)+8)
	rowIDs := make([]string, 0, len(styled)+8)
	prevID := ""
	prevBlank := true
	for i, l := range visible {
		if prevID != "" && l.EntryID != prevID && !prevBlank {
			spaced = append(spaced, "")
			rowIDs = append(rowIDs, "")
			prevBlank = true
		}
		line := ""
		if i < len(styled) {
			line = styled[i]
		} else {
			line = paint(m.cfg.Theme, "", false, l.Text)
		}
		if l.Kind == reducer.EntryUser {
			line = paintUserBand(m.cfg.Theme, insetLine(line, pad, width), width)
		} else {
			line = insetLine(line, pad, width)
		}
		hiddenFence := l.Kind == reducer.EntryAssistantText && strings.HasPrefix(strings.TrimSpace(l.Text), "```")
		if hiddenFence {
			if prevBlank {
				prevID = l.EntryID
				continue
			}
			line = ""
		}
		if strings.TrimSpace(line) == "" && prevBlank {
			prevID = l.EntryID
			continue
		}
		spaced = append(spaced, line)
		rowIDs = append(rowIDs, l.EntryID)
		prevID = l.EntryID
		prevBlank = strings.TrimSpace(line) == ""
	}

	if len(spaced) > body {
		if m.followTail {
			spaced = spaced[len(spaced)-body:]
			rowIDs = rowIDs[len(rowIDs)-body:]
		} else {
			spaced = spaced[:body]
			rowIDs = rowIDs[:body]
		}
	}
	for len(spaced) < body {
		spaced = append(spaced, "")
		rowIDs = append(rowIDs, "")
	}
	if m.transcriptRowEntry == nil {
		m.transcriptRowEntry = map[int]string{}
	}
	for i := range spaced {
		spaced[i] = fitStyledLine(spaced[i], width)
		if i < len(rowIDs) && rowIDs[i] != "" {
			m.transcriptRowEntry[screenY+i] = rowIDs[i]
		}
	}
	return spaced
}

func (m *Model) sessionEmptyState(body, width int) []string {
	th := m.cfg.Theme
	out := make([]string, body)
	if body >= 6 && width >= 30 {
		mid := body / 2
		out[mid-2] = centerLine(th, "accent", true, "◆ Session ready", width)
		out[mid-1] = ""
		out[mid] = centerLine(th, "muted", false, "Type a message below", width)
	} else if body >= 4 && width >= 30 {
		mid := body / 2
		out[mid-1] = centerLine(th, "accent", true, "◆ Session ready", width)
		out[mid] = centerLine(th, "muted", false, "Type a message below", width)
	}
	return out
}

// renderSessionComposer draws the boxed composer in the session view, falling
// back to the plain single-line divider when the screen is too narrow or short.
func (m *Model) renderSessionComposer(sid string, width, height, chromeRows int) []string {
	if !boxedComposerFits(width, height, chromeRows) {
		return m.renderComposerLines(sid, width)
	}
	body := m.composerContentLines(sid, composerContentWidth(width))
	top := ""
	switch {
	case m.searchActive:
		top = "Search"
	case m.shellMode:
		top = "Shell"
	case m.planMode:
		top = "Plan"
	case m.drafts != nil && m.drafts.HasStash(sid):
		top = "Stashed"
	}
	return renderBoxedComposer(m.cfg.Theme, width, m.promptFocused, body, top)
}

// renderComposerLines renders the plain divider and 1..4 draft lines (fallback
// and subagent detail composer).
func (m *Model) renderComposerLines(sid string, width int) []string {
	th := m.cfg.Theme
	slot := m.composerSlot()
	out := []string{paint(th, slot, false, strings.Repeat("─", maxInt(width, 0)))}
	return append(out, m.composerContentLines(sid, width)...)
}

func (m *Model) composerSlot() string {
	if m.promptFocused {
		return "accent"
	}
	return "muted"
}

// composerContentLines lays out the 1..4 draft lines within width columns,
// using the › prefix and visible cursor ▏.
func (m *Model) composerContentLines(sid string, width int) []string {
	th := m.cfg.Theme
	slot := m.composerSlot()
	prefix := paint(th, slot, true, "› ")
	if width < 3 {
		return []string{fitStyledLine(prefix, width)}
	}
	avail := width - 2
	draft := m.draftOf(sid)
	if draft == "" {
		placeholder := placeholderUnfocused
		if m.promptFocused {
			placeholder = placeholderFocused
			if m.shellMode {
				placeholder = placeholderShellPrompt
			} else if m.isWorking(sid) {
				placeholder = placeholderWorking
			}
			return []string{prefix + paint(th, "accent", true, "▏") +
				paint(th, "muted", false, textutil.Truncate(placeholder, avail-1))}
		}
		return []string{prefix + paint(th, "muted", false, textutil.Truncate(placeholder, avail))}
	}
	cursor := m.cursorOf(sid)
	// 0838: collapse long pastes for display only; the stored draft stays intact.
	if strings.Count(draft, "\n") > prompt.PasteLineThreshold {
		draft = prompt.CollapseForDisplay(draft)
		cursor = len([]rune(draft))
	}
	display := composerDisplayLines(th, draft, cursor, avail, m.promptFocused)
	out := []string{fitStyledLine(prefix+display[0], width)}
	for _, l := range display[1:] {
		out = append(out, fitStyledLine(paint(th, slot, false, "  ")+l, width))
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
