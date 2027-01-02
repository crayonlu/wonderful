package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

const modalHelpTwoColMin = 100

// openHelp opens the keybindings cheat sheet without touching the active view
// or any prompt draft.
func (m *Model) openHelp() {
	m.helpOpen = true
	m.helpFilter = ""
	m.helpScroll = 0
	m.closePalette()
}

func (m *Model) closeHelp() {
	m.helpOpen = false
	m.helpFilter = ""
	m.helpScroll = 0
}

func (m *Model) helpRenderSize() (width, height int) {
	width = clampInt(m.size.Width, minWidth, maxWidth)
	height = clampInt(m.size.Height, minHeight, maxHeight)
	return width, height
}

func (m *Model) scrollHelp(delta int) {
	width, height := m.helpRenderSize()
	_, maxScroll, _ := layoutHelpBody(m.cfg.Theme, width, height, m.composerTop, m.helpFilter, m.helpScroll+delta)
	m.helpScroll = clampInt(m.helpScroll+delta, 0, maxScroll)
}

func (m *Model) helpPageStep() int {
	width, height := m.helpRenderSize()
	_, _, viewH := layoutHelpBody(m.cfg.Theme, width, height, m.composerTop, m.helpFilter, m.helpScroll)
	return maxInt(viewH-1, 4)
}

// handleHelpKey filters or scrolls the cheat sheet as the user interacts (issue 0866).
func (m *Model) handleHelpKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc", "enter":
		m.closeHelp()
		return nil
	case "up":
		m.scrollHelp(-1)
		return nil
	case "down":
		m.scrollHelp(1)
		return nil
	case "pgup", "ctrl+u":
		m.scrollHelp(-m.helpPageStep())
		return nil
	case "pgdown", "ctrl+d":
		m.scrollHelp(m.helpPageStep())
		return nil
	case "home":
		m.helpScroll = 0
		return nil
	case "end":
		m.scrollHelp(1000)
		return nil
	case "backspace":
		r := []rune(m.helpFilter)
		if len(r) > 0 {
			m.helpFilter = string(r[:len(r)-1])
			m.helpScroll = 0
		}
		return nil
	}
	if m.helpFilter == "" {
		switch k.String() {
		case "j":
			m.scrollHelp(1)
			return nil
		case "k":
			m.scrollHelp(-1)
			return nil
		}
		if isHelpKey(k) {
			m.closeHelp()
			return nil
		}
	}
	if text := printable(k); text != "" {
		m.helpFilter += text
		m.helpScroll = 0
	}
	return nil
}

type helpRow struct{ key, desc string }

var helpSections = []struct {
	title string
	rows  []helpRow
}{
	{"Dashboard", []helpRow{
		{"↑/↓ · Enter · n", "select · open · new"},
		{"/ · Tab · ^G · ^T", "search · peek · group · pin"},
		{"Del×2 · /delete", "delete · confirm twice"},
		{"Ctrl+P · Ctrl+R", "commands · resume"},
	}},
	{"Session & Scrollback", []helpRow{
		{"↑/↓ · PgUp/PgDn", "scroll (list focus)"},
		{"Shift+↑/↓", "prev/next user turn"},
		{"Tab · Enter", "focus · expand (list)"},
		{"Ctrl+U · Ctrl+D", "half-page scroll"},
		{"Ctrl+\\ · [ ]", "home · cycle session"},
		{"Ctrl+F · Ctrl+O", "find · expand cards"},
		{"Ctrl+P/R/M", "commands · resume · model"},
		{"/resume · /quit", "resume · exit"},
		{"Ctrl+X · Ctrl+E", "interrupt · thinking (list)"},
		{"F2 · Ctrl+,", "settings · /settings"},
	}},
	{"Prompt Editor", []helpRow{
		{"←/→ · Home/End", "move · line start/end"},
		{"Bksp · Del · ^W/U/K", "delete · word · lines"},
		{"Enter · Alt+Enter", "send · newline"},
		{"Ctrl+J · Ctrl+S", "newline/queue · stash"},
		{"Alt+V", "paste image · /attach path"},
	}},
	{"Modals", []helpRow{
		{"↑/↓ · Enter · Esc", "select · confirm · cancel"},
		{"Mouse", "click select · wheel scroll"},
	}},
	{"Simple vs Vim", []helpRow{
		{"Simple", "type to focus & insert"},
		{"Vim", "j/k · i · h/l fold · H/L turn"},
	}},
}

func helpRowMatches(r helpRow, title, filter string) bool {
	if filter == "" {
		return true
	}
	q := strings.ToLower(filter)
	return strings.Contains(strings.ToLower(r.key), q) ||
		strings.Contains(strings.ToLower(r.desc), q) ||
		strings.Contains(strings.ToLower(title), q)
}

// helpBodyBudget is the exact cheat-sheet body height that fits inside
// frameModalWithMax without silent bottom clipping.
func helpBodyBudget(width, height, composerTop int) int {
	availH := modalAvailHeight(height, composerTop)
	limit := maxInt(availH-2, 1)
	_, vPad := modalPadding(width, height)
	if vPad > 0 && limit >= 2*vPad+4 {
		limit -= 2 * vPad
	}
	return maxInt(limit, 1)
}

type helpSection struct {
	title string
	rows  []helpRow
}

type helpLine struct {
	text      string
	isHeading bool
	isBlank   bool
}

func helpMatchedSections(filter string) (sections []helpSection, matched int) {
	for _, sec := range helpSections {
		var rows []helpRow
		for _, r := range sec.rows {
			if helpRowMatches(r, sec.title, filter) {
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 {
			continue
		}
		sections = append(sections, helpSection{title: sec.title, rows: rows})
		matched += len(rows)
	}
	return sections, matched
}

func splitHelpColumns(sections []helpSection) (left, right []helpSection) {
	for _, sec := range sections {
		switch sec.title {
		case "Dashboard", "Prompt Editor", "Modals":
			left = append(left, sec)
		case "Session & Scrollback", "Simple vs Vim":
			right = append(right, sec)
		}
	}
	return left, right
}

func helpColumnMetrics(sections []helpSection) (maxKeyW, maxDescW, naturalW int) {
	for _, sec := range sections {
		if w := textutil.Width(sec.title); w > naturalW {
			naturalW = w
		}
		for _, r := range sec.rows {
			if w := textutil.Width(r.key); w > maxKeyW {
				maxKeyW = w
			}
			if w := textutil.Width(r.desc); w > maxDescW {
				maxDescW = w
			}
		}
	}
	return maxKeyW, maxDescW, maxInt(maxInt(maxKeyW+2+maxDescW, naturalW), 8)
}

func splitHelpColumnWidths(leftSecs, rightSecs []helpSection, innerW int) (leftW, rightW, gutterW int) {
	_, _, needL := helpColumnMetrics(leftSecs)
	_, _, needR := helpColumnMetrics(rightSecs)
	gutterW = clampInt(innerW-needL-needR, 2, 4)
	avail := maxInt(innerW-gutterW, 16)
	if needL+needR <= avail {
		leftW = needL + (avail-needL-needR)/2
		return leftW, avail - leftW, gutterW
	}
	// Tight two-column width: allocate proportionally to natural needs.
	leftW = clampInt(avail*needL/maxInt(needL+needR, 1), 8, avail-8)
	return leftW, maxInt(avail-leftW, 8), gutterW
}

func renderHelpSectionLines(th theme.Theme, sections []helpSection, colW int, gaps bool) []helpLine {
	if colW < 8 {
		colW = 8
	}
	maxKeyW, maxDescW, _ := helpColumnMetrics(sections)
	gap := 2
	keyW := maxInt(maxKeyW, 8)
	// Keep one consistent key column width across all rows in this column.
	if keyW+gap+maxDescW > colW {
		if shrunk := colW - gap - maxDescW; shrunk >= 8 {
			keyW = shrunk
		} else {
			keyW = clampInt(colW*42/100, 8, maxKeyW)
		}
	}
	var lines []helpLine
	for i, sec := range sections {
		if gaps && i > 0 {
			lines = append(lines, helpLine{isBlank: true})
		}
		lines = append(lines, helpLine{
			text:      paint(th, "accent", true, textutil.Truncate(sec.title, colW)),
			isHeading: true,
		})
		for _, r := range sec.rows {
			kw := textutil.Width(r.key)
			dw := textutil.Width(r.desc)
			rowGap := gap
			if kw+rowGap+dw > colW {
				rowGap = 1
			}
			pad := maxInt(keyW-kw, 0)
			if kw+pad+rowGap+dw > colW {
				pad = maxInt(colW-kw-rowGap-dw, 0)
			}
			k := paint(th, "", true, r.key)
			d := paint(th, "muted", false, r.desc)
			line := k + strings.Repeat(" ", pad+rowGap) + d
			lines = append(lines, helpLine{text: textutil.Truncate(line, colW)})
		}
	}
	return lines
}

func joinHelpColumns(left, right []helpLine, leftW, rightW, gutterW int) []helpLine {
	gutter := strings.Repeat(" ", maxInt(gutterW, 1))
	n := maxInt(len(left), len(right))
	out := make([]helpLine, 0, n)
	for i := 0; i < n; i++ {
		var l, r helpLine
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		lt := textutil.Pad(textutil.Truncate(l.text, leftW), leftW)
		rt := textutil.Truncate(r.text, rightW)
		out = append(out, helpLine{
			text:      lt + gutter + rt,
			isHeading: l.isHeading || r.isHeading,
			isBlank:   (l.text == "" || l.isBlank) && (r.text == "" || r.isBlank),
		})
	}
	return out
}

func helpUseTwoColumns(width int, leftSecs, rightSecs []helpSection, filter string) bool {
	return width >= modalHelpTwoColMin && (filter == "" || (len(leftSecs) > 0 && len(rightSecs) > 0))
}

func helpOverlayMaxWidth(width int, twoCol bool) int {
	if twoCol {
		return modalHelpMaxWidth
	}
	return helpModalMaxWidth(width)
}

func helpScrollHint(above, below int) string {
	switch {
	case above == 0 && below > 0:
		return fmt.Sprintf("↓ %d more · ↑/↓ scroll", below)
	case above > 0 && below > 0:
		return fmt.Sprintf("↑ %d · ↓ %d more · ↑/↓ scroll", above, below)
	case above > 0:
		return fmt.Sprintf("↑ %d above · ↑/↓ scroll", above)
	default:
		return "↑/↓ scroll"
	}
}

// layoutHelpBody builds the keybindings cheat sheet along with its scroll
// bounds. Desktop widths use a balanced two-column layout; narrower screens use
// a scrollable single-column layout that never strands an orphan section heading.
func layoutHelpBody(th theme.Theme, width, height, composerTop int, filter string, scroll int) (body []string, maxScroll, viewH int) {
	sections, matched := helpMatchedSections(filter)
	leftSecs, rightSecs := splitHelpColumns(sections)
	twoCol := helpUseTwoColumns(width, leftSecs, rightSecs, filter)
	innerW := modalContentWidthCapped(width, helpOverlayMaxWidth(width, twoCol))
	usable := helpBodyBudget(width, height, composerTop)

	body = append(body, paint(th, "accent", true, "Keybindings"))
	if filter != "" {
		body = append(body, paint(th, "accent", false, "Filter: "+filter+"▏"))
	}
	if usable >= 6 {
		body = append(body, "")
	}

	if filter != "" && matched == 0 {
		body = append(body, paint(th, "muted", false, "(no matching shortcuts)"))
		return body, 0, 1
	}

	var content []helpLine
	if twoCol {
		gaps := height >= 32
		leftW, rightW, gutterW := splitHelpColumnWidths(leftSecs, rightSecs, innerW)
		left := renderHelpSectionLines(th, leftSecs, leftW, gaps)
		right := renderHelpSectionLines(th, rightSecs, rightW, gaps)
		content = joinHelpColumns(left, right, leftW, rightW, gutterW)
	} else {
		gaps := height >= 36
		content = renderHelpSectionLines(th, sections, innerW, gaps)
	}

	contentRoom := maxInt(usable-len(body), 1)
	if len(content) <= contentRoom {
		for _, line := range content {
			body = append(body, line.text)
		}
		return body, 0, contentRoom
	}

	viewH = maxInt(contentRoom-1, 1)
	maxScroll = maxInt(len(content)-viewH, 0)
	scroll = clampInt(scroll, 0, maxScroll)
	end := minInt(scroll+viewH, len(content))
	start := clampInt(scroll, 0, end)
	for end > start+1 && (content[end-1].isHeading || content[end-1].isBlank) {
		end--
	}
	if viewH <= 3 {
		for start < end && (content[start].isHeading || content[start].isBlank) {
			start++
		}
	}
	if start >= end {
		start = clampInt(scroll, 0, maxInt(len(content)-1, 0))
		end = minInt(start+maxInt(viewH, 1), len(content))
	}
	for _, line := range content[start:end] {
		body = append(body, line.text)
	}
	hint := helpScrollHint(start, len(content)-end)
	body = append(body, paint(th, "muted", false, textutil.Truncate(hint, innerW)))
	return body, maxScroll, viewH
}

func (m *Model) renderHelpOverlay(width, height int) []string {
	sections, _ := helpMatchedSections(m.helpFilter)
	leftSecs, rightSecs := splitHelpColumns(sections)
	twoCol := helpUseTwoColumns(width, leftSecs, rightSecs, m.helpFilter)
	body, maxScroll, _ := layoutHelpBody(m.cfg.Theme, width, height, m.composerTop, m.helpFilter, m.helpScroll)
	if m.helpScroll > maxScroll {
		m.helpScroll = maxScroll
	}
	return frameModalWithMax(m.cfg.Theme, "help", "accent",
		body, width, height, helpOverlayMaxWidth(width, twoCol), m.composerTop)
}
