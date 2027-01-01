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

type sessionLayout struct {
	headerRows     int
	live           []string
	search         []string
	composer       []string
	bannerSlots    int
	preComposerGap int
	body           int
}

func (m *Model) sessionLiveLines(sid string, width, height int) []string {
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := contentWidth(width)
	var live []string
	if row, ok := m.state.Roster[sid]; ok && row.Activity == "working" {
		label := spinnerFrame(m.spinnerFrame) + " Working · " +
			strconv.FormatInt(m.turnSeconds(sid), 10) + "s"
		live = append(live, insetLine(paint(th, "working", true, textutil.Truncate(label, inner)), pad, width))
	}
	if m.isWorking(sid) && len(m.followUps[sid]) > 0 {
		if height < 14 {
			if badge := m.followUpBadge(sid); badge != "" {
				live = append(live, insetLine(paint(th, "working", false, textutil.Truncate(badge, inner)), pad, width))
			}
		} else {
			for _, line := range followUpQueueLines(m.followUps[sid], inner) {
				live = append(live, insetLine(paint(th, "working", false, line), pad, width))
			}
		}
	}
	return live
}

func (m *Model) computeSessionLayout(sid string, width, height int) sessionLayout {
	pad := layoutPad(width)
	inner := contentWidth(width)
	headerRows := 2
	if height >= 14 {
		headerRows = 3 // 2 header lines + breathing row below header rule
	}
	var search []string
	if m.searchActive {
		search = []string{insetLine(m.renderSearchBar(inner), pad, width)}
	}
	live := m.sessionLiveLines(sid, width, height)
	composer := m.renderSessionComposer(sid, width, height, headerRows+len(live)+len(search))
	reserved := 1 // single bottom footer row
	avail := maxInt(height-headerRows-len(live)-len(search)-len(composer)-reserved, 0)
	bannerSlots := minInt(m.errorBannerRows(), avail)
	preComposerGap := 0
	if bannerSlots == 0 && height >= 12 && avail >= 1 {
		preComposerGap = 1
	}
	body := maxInt(avail-bannerSlots-preComposerGap, 0)
	return sessionLayout{
		headerRows:     headerRows,
		live:           live,
		search:         search,
		composer:       composer,
		bannerSlots:    bannerSlots,
		preComposerGap: preComposerGap,
		body:           body,
	}
}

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

	layout := m.computeSessionLayout(sid, width, height)
	lines := m.sessionHeaderLines(title, width)
	if height >= 14 {
		lines = append(lines, "") // breathing row below header rule
	}
	viewStart := len(lines)
	lines = append(lines, m.styledViewport(sm, width, layout.body, m.scrollTop, viewStart)...)
	if layout.preComposerGap > 0 {
		lines = append(lines, "")
	}
	for range layout.bannerSlots {
		lines = append(lines, "")
	}
	lines = append(lines, layout.live...)
	lines = append(lines, layout.search...)
	m.composerTop = len(lines)
	lines = append(lines, layout.composer...)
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
	return headerLines(m.cfg.Theme, label, quietSessionHeaderCounts(rosterCounts(m.state)), width, pill)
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
	styled := styleTranscriptLines(m.cfg.Theme, visible, spinnerFrame(m.spinnerFrame))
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
		hiddenFence := l.Kind == reducer.EntryAssistantText && !l.Markdown && strings.HasPrefix(strings.TrimSpace(l.Text), "```")
		if hiddenFence {
			if prevBlank {
				prevID = l.EntryID
				continue
			}
			line = ""
		}
		for _, part := range strings.Split(line, "\n") {
			if l.Kind == reducer.EntryUser {
				part = paintUserBand(m.cfg.Theme, insetLine(part, pad, width), width)
			} else {
				part = insetLine(part, pad, width)
			}
			if strings.TrimSpace(part) == "" && prevBlank {
				continue
			}
			spaced = append(spaced, part)
			rowIDs = append(rowIDs, l.EntryID)
			prevBlank = strings.TrimSpace(part) == ""
		}
		prevID = l.EntryID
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
	if body >= 1 && width >= 8 {
		out[body/2] = centerLine(th, "muted", false, "Ready", width)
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
	case m.shellMode:
		top = "Shell"
	case m.planMode:
		top = "Plan"
	case m.drafts != nil && m.drafts.HasStash(sid):
		top = "Stashed"
	}
	return renderBoxedComposer(m.cfg.Theme, width, m.composerHasFocus(), body, top)
}

// renderComposerLines renders the plain divider and 1..4 draft lines (fallback
// and subagent detail composer).
func (m *Model) renderComposerLines(sid string, width int) []string {
	th := m.cfg.Theme
	slot := m.composerSlot()
	inner := contentWidth(width)
	out := []string{paint(th, slot, false, strings.Repeat("─", inner))}
	out = append(out, m.composerContentLines(sid, inner)...)
	for i := range out {
		out[i] = insetLine(out[i], layoutPad(width), width)
	}
	return out
}

// modalOverlayCapturingKeys reports whether a modal/list overlay owns key input
// ahead of the composer (mirrors handleKey's early overlay guards).
func (m *Model) modalOverlayCapturingKeys() bool {
	return m.helpOpen || m.perm != nil || m.ask != nil || m.plan != nil ||
		m.rewind != nil || m.picker != nil || m.historyOpen || m.sessionPaneOpen()
}

// composerHasFocus reports whether the session composer visually owns input.
// When a modal or search bar captures keys, the composer must not draw an active
// accent border and text caret.
func (m *Model) composerHasFocus() bool {
	return m.promptFocused && !m.modalOverlayCapturingKeys() && !m.searchActive
}

func (m *Model) composerSlot() string {
	if m.composerHasFocus() {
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
	focused := m.composerHasFocus()
	draft := m.draftOf(sid)
	if draft == "" {
		placeholder := placeholderUnfocused
		if focused {
			placeholder = placeholderFocused
			if m.shellMode {
				placeholder = placeholderShellPrompt
			} else if m.isWorking(sid) {
				placeholder = placeholderWorking
			}
			return []string{prefix + paint(th, "accent", true, "▏") +
				paint(th, "muted", false, textutil.Truncate(placeholder, avail-1))}
		}
		// Reserve the caret cell as a blank space when unfocused so the
		// placeholder starts at the exact same column in both focus states.
		return []string{prefix + " " + paint(th, "muted", false, textutil.Truncate(placeholder, max(avail-1, 0)))}
	}
	cursor := m.cursorOf(sid)
	// 0838: collapse long pastes for display only; the stored draft stays intact.
	if strings.Count(draft, "\n") > prompt.PasteLineThreshold {
		draft = prompt.CollapseForDisplay(draft)
		cursor = len([]rune(draft))
	}
	display := composerDisplayLines(th, draft, cursor, avail, focused)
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
	visible, cursorLine, cursorCol, _ := composerWindow(draft, cursor)
	out := make([]string, 0, len(visible))
	for i, line := range visible {
		out = append(out, composerLineDisplay(th, line, avail, focused && i == cursorLine, cursorCol))
	}
	return out
}

func composerLineDisplay(th theme.Theme, line string, avail int, showCursor bool, cursorCol int) string {
	if !showCursor {
		return fitStyledLine(paint(th, "", false, line), avail)
	}
	runes := []rune(line)
	cursorCol = clampInt(cursorCol, 0, len(runes))
	start := composerLineScrollStart(runes, avail, cursorCol)
	before := paint(th, "", false, string(runes[start:cursorCol]))
	after := paint(th, "", false, string(runes[cursorCol:]))
	return fitStyledLine(before+paint(th, "accent", true, "▏")+after, avail)
}
