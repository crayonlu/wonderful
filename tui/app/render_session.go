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
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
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
	if m.statusLineType == "command" && len(m.statusLineLines) > 0 && !m.isChildSession(sid) {
		rows := minInt(len(m.statusLineLines), 5)
		if height < 20 && rows > 1 {
			rows = 1
		}
		for _, l := range m.statusLineLines[:rows] {
			live = append(live, insetLine(fitStyledLine(l, inner), pad, width))
		}
	}
	m.liveChipSpans = nil
	if len(m.attachmentsFor(sid)) > 0 && !m.isChildSession(sid) {
		chipLine := m.renderAttachmentChips(sid, inner, pad, width, len(live))
		if chipLine != "" {
			live = append(live, chipLine)
		}
	}
	return live
}

func (m *Model) computeSessionLayout(sid string, width, height int) sessionLayout {
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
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
	m.liveScreenStartY = len(lines)
	m.chipSpans = append([]attachmentChipSpan(nil), m.liveChipSpans...)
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
	return m.headerLines(m.cfg.Theme, label, quietSessionHeaderCounts(rosterCounts(m.state)), width, pill)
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
	pad := m.layoutPad(width)
	wrapW := m.transcriptWrapWidth(width)

	reqTop := top
	if m.followTail {
		reqTop = -1
	}
	var res transcript.ViewportLinesResult
	if m.pinnedSendTop && !m.followTail {
		res = transcript.RenderPinnedViewportLines(sm, wrapW, body, m.scrollTop, m.cache)
	} else {
		res = transcript.RenderViewportLines(sm, wrapW, body, reqTop, m.cache)
	}
	visible := res.Lines
	if len(visible) > body {
		visible = visible[:body]
	}
	styled := styleTranscriptLines(m.cfg.Theme, visible, spinnerFrame(m.spinnerFrame))
	var matches map[int]bool
	activeSearchRow := -1
	if m.searchActive && m.searchQuery != "" {
		matches = m.searchMatchSet()
		if m.searchIndex >= 0 && m.searchIndex < len(m.searchMatches) {
			activeSearchRow = m.searchMatches[m.searchIndex]
		}
	}
	// Block heights already include the 1-row inter-entry gap (BlockGap), so
	// visible rows from RenderViewportLines map 1:1 onto screen rows. Never
	// insert or drop rows here after viewport windowing.
	lines := make([]string, body)
	for i := 0; i < body; i++ {
		if i >= len(visible) {
			lines[i] = fitStyledLine("", width)
			continue
		}
		l := visible[i]
		line := l.Text
		if m.rawMarkdown {
			line = l.Text
		} else if i < len(styled) {
			line = styled[i]
		}
		if matches != nil && !l.Gap && matches[res.Top+i] {
			line = highlightSearchLine(line, l.Text, m.searchQuery, res.Top+i == activeSearchRow)
		}
		if l.Kind == reducer.EntryUser && !m.rawMarkdown {
			line = paintUserBand(m.cfg.Theme, insetLine(line, pad, width), width)
		} else {
			line = insetLine(line, pad, width)
		}
		lines[i] = fitStyledLine(line, width)
		if m.transcriptRowEntry != nil && !l.Gap && l.EntryID != "" {
			m.transcriptRowEntry[screenY+i] = l.EntryID
		}
	}
	return lines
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
	// Short screens with an open modal collapse the composer to one compact
	// prompt line so the modal has room for its command/question context.
	if height < 16 && (m.modalOverlayCapturingKeys() || m.helpOpen) {
		line := m.composerContentLines(sid, m.contentWidth(width))[0]
		return []string{insetLine(line, m.layoutPad(width), width)}
	}
	if !boxedComposerFits(width, height, chromeRows) {
		return m.renderComposerLines(sid, width)
	}
	body := m.composerContentLines(sid, m.composerContentWidth(width))
	top := ""
	switch {
	case m.shellMode:
		top = "Shell"
	case m.planMode:
		top = "Plan"
	case m.drafts != nil && m.drafts.HasStash(sid):
		top = "Stashed"
	}
	return m.renderBoxedComposer(m.cfg.Theme, width, m.composerHasFocus(), body, top)
}

// renderComposerLines renders the plain divider and 1..4 draft lines (fallback
// and subagent detail composer).
func (m *Model) renderComposerLines(sid string, width int) []string {
	th := m.cfg.Theme
	slot := m.composerSlot()
	inner := m.contentWidth(width)
	out := []string{paint(th, slot, false, strings.Repeat("─", inner))}
	out = append(out, m.composerContentLines(sid, inner)...)
	for i := range out {
		out[i] = insetLine(out[i], m.layoutPad(width), width)
	}
	return out
}

// modalOverlayCapturingKeys reports whether a modal/list overlay owns key input
// ahead of the composer (mirrors handleKey's early overlay guards).
func (m *Model) modalOverlayCapturingKeys() bool {
	return m.helpOpen || m.settings != nil || m.imgViewer != nil || m.perm != nil || m.ask != nil || m.plan != nil ||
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
