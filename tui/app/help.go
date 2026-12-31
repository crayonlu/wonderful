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
		{"/ · Tab · Ctrl+G/T/X", "search · peek · group · pin · cancel"},
		{"Ctrl+P · Ctrl+R", "commands · resume"},
	}},
	{"Session & Scrollback", []helpRow{
		{"↑/↓ · PgUp/PgDn", "scroll transcript"},
		{"Shift+↑/↓ · H/L", "jump prev/next user turn"},
		{"Tab · Enter", "toggle focus · expand card"},
		{"Ctrl+U · Ctrl+D", "half-page scroll"},
		{"[ / ] · Esc", "cycle · dashboard"},
		{"Ctrl+F · Ctrl+O · Ctrl+E", "find · expand all · thinking"},
		{"Ctrl+P · Ctrl+R · Ctrl+M", "commands · resume · model"},
		{"/resume · /quit", "resume · exit"},
	}},
	{"Prompt Editor", []helpRow{
		{"←/→ · Home/End", "move · start/end"},
		{"⌫ · Del · ^W/U/K", "delete · word · lines"},
		{"Enter · Alt+Enter · ^J/^S", "send · newline · follow-up · stash"},
	}},
	{"Modals", []helpRow{
		{"↑/↓ · 1-9 · Tab · Enter · Esc", "select · focus · confirm · cancel"},
	}},
	{"Simple vs Vim", []helpRow{
		{"Simple", "type to focus & insert"},
		{"Vim", "j/k scroll · i focus · h/l fold"},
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

// renderHelpBody builds the 2-column keybindings cheat sheet body with
// breathing space between sections and above the footer when the terminal
// is tall enough to show every section.
func renderHelpBody(th theme.Theme, width, height int, filter string) []string {
	innerW := modalContentWidth(width)
	usable := helpBodyBudget(height)
	leftCol := clampInt(innerW*38/100, 14, 30)
	rightCol := maxInt(innerW-leftCol-3, 8)

	type section struct {
		title string
		rows  []helpRow
	}
	var sections []section
	matched := 0
	compactNeed := 1 // title
	if filter != "" {
		compactNeed++
	}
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
		sections = append(sections, section{title: sec.title, rows: rows})
		compactNeed += 1 + len(rows)
		matched += len(rows)
	}
	if filter != "" && matched == 0 {
		compactNeed += 2
	}
	compactNeed += 2 // rule + footer
	sectionGaps := 0
	if height >= 36 && compactNeed+len(sections)+1 <= usable {
		sectionGaps = 1
	}
	footerGap := 0
	if height >= 32 && compactNeed+len(sections)*sectionGaps+1 <= usable {
		footerGap = 1
	}

	var body []string
	body = append(body, paint(th, "accent", true, "Keybindings"))
	if filter != "" {
		body = append(body, paint(th, "accent", false, "Filter: "+filter+"▏"))
	}
	shown := 0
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
	if filter != "" && shown == 0 {
		body = append(body, "", paint(th, "muted", false, "(no matching shortcuts)"))
	}
	if footerGap > 0 {
		body = append(body, "")
	}
	body = append(body, paint(th, "border", false, strings.Repeat("─", minInt(innerW, 48))))
	return appendModalFooter(body, "type to filter · Esc close", innerW, th)
}

func (m *Model) renderHelpOverlay(width, height int) []string {
	return frameModal(m.cfg.Theme, "help", "accent", renderHelpBody(m.cfg.Theme, width, height, m.helpFilter), width, height)
}
