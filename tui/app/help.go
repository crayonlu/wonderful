package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// openHelp opens the keybindings cheat sheet without touching the active view
// or any prompt draft.
func (m *Model) openHelp() {
	m.helpOpen = true
	m.helpFilter = ""
	m.closePalette()
}

func (m *Model) closeHelp() {
	m.helpOpen = false
	m.helpFilter = ""
}

// handleHelpKey filters the cheat sheet as the user types (issue 0866).
func (m *Model) handleHelpKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc", "enter":
		m.closeHelp()
		return nil
	case "backspace":
		r := []rune(m.helpFilter)
		if len(r) > 0 {
			m.helpFilter = string(r[:len(r)-1])
		}
		return nil
	}
	if isHelpKey(k) && m.helpFilter == "" {
		m.closeHelp()
		return nil
	}
	if text := printable(k); text != "" {
		m.helpFilter += text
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
		{"/ · Tab · ^G/T/X", "search · peek · pin · cancel"},
		{"Ctrl+P · Ctrl+R", "commands · resume"},
	}},
	{"Session & Scrollback", []helpRow{
		{"↑/↓ · PgUp/PgDn", "scroll transcript"},
		{"Shift+↑/↓ · H/L", "prev/next user turn"},
		{"Tab · Enter", "focus · expand card"},
		{"Ctrl+U · Ctrl+D", "half-page scroll"},
		{"[ / ] · Esc", "cycle · dashboard"},
		{"Ctrl+F/O/E", "find · expand · thinking"},
		{"Ctrl+P/R/M", "commands · resume · model"},
		{"/resume · /quit", "resume · exit"},
	}},
	{"Prompt Editor", []helpRow{
		{"←/→ · Home/End", "move · start/end"},
		{"Bksp · Del · ^W/U/K", "delete · word · lines"},
		{"Enter · Shift/Alt+Enter", "send · newline"},
		{"Ctrl+J · Ctrl+S", "follow-up · stash"},
	}},
	{"Modals", []helpRow{
		{"↑/↓ · 1-9 · Enter", "select · confirm · Esc cancel"},
	}},
	{"Simple vs Vim", []helpRow{
		{"Simple", "type to focus & insert"},
		{"Vim", "j/k · i · h/l fold"},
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

// helpBodyBudget is the maximum cheat-sheet body height that still fits inside
// the modal card after borders, optional vertical padding and the footer row.
func helpBodyBudget(height int) int {
	// Card starts at row 2, keeps its bottom border, and leaves the footer row.
	return maxInt(height-5, 4)
}

type helpSection struct {
	title string
	rows  []helpRow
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

func helpColumnTitles(side string) map[string]bool {
	if side == "left" {
		return map[string]bool{"Dashboard": true, "Prompt Editor": true, "Modals": true}
	}
	return map[string]bool{"Session & Scrollback": true, "Simple vs Vim": true}
}

func splitHelpColumns(sections []helpSection) (left, right []helpSection) {
	leftWant := helpColumnTitles("left")
	rightWant := helpColumnTitles("right")
	for _, sec := range sections {
		switch {
		case leftWant[sec.title]:
			left = append(left, sec)
		case rightWant[sec.title]:
			right = append(right, sec)
		}
	}
	return left, right
}

func renderHelpSectionLines(th theme.Theme, sections []helpSection, colW int, gaps bool) []string {
	if colW < 8 {
		colW = 8
	}
	keyW := 0
	for _, sec := range sections {
		for _, r := range sec.rows {
			if w := textutil.Width(r.key); w > keyW {
				keyW = w
			}
		}
	}
	if keyW < 8 {
		keyW = 8
	}
	var lines []string
	for i, sec := range sections {
		if gaps && i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, paint(th, "accent", true, textutil.Truncate(sec.title, colW)))
		for _, r := range sec.rows {
			k := paint(th, "", true, r.key)
			d := paint(th, "muted", false, r.desc)
			gap := 2
			if textutil.Width(r.key)+gap+textutil.Width(r.desc) > colW {
				gap = 1
			}
			pad := keyW - textutil.Width(r.key)
			if pad < 0 {
				pad = 0
			}
			if textutil.Width(r.key)+pad+gap+textutil.Width(r.desc) > colW {
				pad = 0
			}
			line := k + strings.Repeat(" ", pad+gap) + d
			lines = append(lines, textutil.Truncate(line, colW))
		}
	}
	return lines
}

func joinHelpColumns(th theme.Theme, left, right []string, innerW int) []string {
	gutter := "    "
	colW := maxInt((innerW-textutil.Width(gutter))/2, 8)
	n := maxInt(len(left), len(right))
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		l = textutil.Pad(textutil.Truncate(l, colW), colW)
		r = textutil.Truncate(r, colW)
		out = append(out, l+gutter+r)
	}
	_ = th
	return out
}

// renderHelpBody builds the keybindings cheat sheet. Desktop widths use a
// balanced two-column layout; narrower screens stay single-column.
func renderHelpBody(th theme.Theme, width, height int, filter string) []string {
	innerW := helpContentWidth(width)
	usable := helpBodyBudget(height)
	sections, matched := helpMatchedSections(filter)
	leftSecs, rightSecs := splitHelpColumns(sections)
	twoCol := width >= modalHelpDesktopMin && (filter == "" || (len(leftSecs) > 0 && len(rightSecs) > 0))

	var body []string
	body = append(body, paint(th, "accent", true, "Keybindings"))
	if filter != "" {
		body = append(body, paint(th, "accent", false, "Filter: "+filter+"▏"))
	}
	if twoCol {
		body = append(body, "")
	}

	shown := 0
	if twoCol {
		gaps := height >= 32
		left := renderHelpSectionLines(th, leftSecs, maxInt((innerW-4)/2, 8), gaps)
		right := renderHelpSectionLines(th, rightSecs, maxInt((innerW-4)/2, 8), gaps)
		joined := joinHelpColumns(th, left, right, innerW)
		for _, line := range joined {
			if len(body) >= usable-2 {
				break
			}
			body = append(body, line)
		}
		shown = matched
	} else {
		leftCol := clampInt(innerW*38/100, 14, 30)
		rightCol := maxInt(innerW-leftCol-3, 8)
		sectionGaps := 0
		if height >= 36 {
			sectionGaps = 1
		}
		for _, sec := range sections {
			if len(body)+2 >= usable {
				break
			}
			if sectionGaps > 0 {
				body = append(body, "")
			}
			body = append(body, paint(th, "accent", true, sec.title))
			for _, r := range sec.rows {
				if len(body) >= usable-2 {
					break
				}
				shown++
				k := textutil.Pad(textutil.Truncate(paint(th, "", true, r.key), leftCol), leftCol)
				d := textutil.Truncate(paint(th, "muted", false, r.desc), rightCol)
				body = append(body, k+"   "+d)
			}
		}
	}
	if filter != "" && shown == 0 {
		body = append(body, "", paint(th, "muted", false, "(no matching shortcuts)"))
	}
	if height >= 32 {
		body = append(body, "")
	}
	body = append(body, paint(th, "border", false, strings.Repeat("─", innerW)))
	return appendModalFooter(body, "type to filter · Esc close", innerW, th)
}

func (m *Model) renderHelpOverlay(width, height int) []string {
	return frameModalWithMax(m.cfg.Theme, "help", "accent",
		renderHelpBody(m.cfg.Theme, width, height, m.helpFilter),
		width, height, helpModalMaxWidth(width), m.composerTop)
}
