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
		{"Alt+Enter · Enter · Ctrl+J/X/S", "newline · send · stash draft"},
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

// renderHelpBody builds the 2-column keybindings cheat sheet body.
func renderHelpBody(th theme.Theme, width, height int, filter string) []string {
	innerW := maxInt(minInt(width-8, modalWidth(width)-2), 16)
	// frameModal reserves 2 rows of vertical margin plus 2 border rows, and
	// the separator + footer add 2 rows; keep the card inside availH.
	usable := maxInt(height-7, 4)
	leftCol := clampInt(innerW*38/100, 12, 26)
	rightCol := maxInt(innerW-leftCol-2, 8)

	var body []string
	body = append(body, paint(th, "accent", true, "Keybindings"))
	if filter != "" {
		body = append(body, paint(th, "accent", false, "Filter: "+filter+"▏"))
	}
	matched := 0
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
		if len(body)+2 >= usable {
			break
		}
		body = append(body, paint(th, "accent", true, sec.title))
		for _, r := range rows {
			if len(body) >= usable {
				break
			}
			matched++
			k := textutil.Pad(textutil.Truncate(paint(th, "muted", false, r.key), leftCol), leftCol)
			d := textutil.Truncate(paint(th, "", false, r.desc), rightCol)
			body = append(body, k+"  "+d)
		}
	}
	if filter != "" && matched == 0 {
		body = append(body, paint(th, "muted", false, "(no matching shortcuts)"))
	}
	body = append(body, paint(th, "muted", false, strings.Repeat("─", minInt(innerW, 40))))
	return appendModalFooter(body, "type to filter · Esc close", innerW, th)
}

func (m *Model) renderHelpOverlay(width, height int) []string {
	return frameModal(m.cfg.Theme, "help", "accent", renderHelpBody(m.cfg.Theme, width, height, m.helpFilter), width, height)
}
