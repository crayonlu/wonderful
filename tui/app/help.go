package app

import (
	"strings"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// openHelp opens the keybindings cheat sheet without touching the active view
// or any prompt draft.
func (m *Model) openHelp() {
	m.helpOpen = true
	m.closePalette()
}

func (m *Model) closeHelp() { m.helpOpen = false }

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
		{"Ctrl+F · Ctrl+O", "find · expand/collapse all"},
		{"Ctrl+P · Ctrl+R · Ctrl+M", "commands · resume · model"},
		{"/resume · /quit", "resume · exit"},
	}},
	{"Prompt Editor", []helpRow{
		{"←/→ · Home/End", "move · start/end"},
		{"⌫ · Del · ^W/U/K", "delete · word · lines"},
		{"Alt+Enter · Enter · Ctrl+J/X", "newline · send/steer · follow-up/interrupt"},
	}},
	{"Modals", []helpRow{
		{"↑/↓ · 1-9 · Tab · Enter · Esc", "select · focus · confirm · cancel"},
	}},
	{"Simple vs Vim", []helpRow{
		{"Simple", "type to focus & insert"},
		{"Vim", "j/k scroll · i focus · h/l fold"},
	}},
}

// renderHelpBody builds the 2-column keybindings cheat sheet body.
func renderHelpBody(th theme.Theme, width, height int) []string {
	innerW := maxInt(minInt(width-8, modalWidth(width)-2), 16)
	// frameModal reserves 2 rows of vertical margin plus 2 border rows, and
	// the separator + footer add 2 rows; keep the card inside availH.
	usable := maxInt(height-7, 4)
	leftCol := clampInt(innerW*38/100, 12, 26)
	rightCol := maxInt(innerW-leftCol-2, 8)

	var body []string
	body = append(body, paint(th, "accent", true, "Keybindings"))
	for _, sec := range helpSections {
		if len(body)+2 >= usable {
			break
		}
		body = append(body, paint(th, "accent", true, sec.title))
		for _, r := range sec.rows {
			if len(body) >= usable {
				break
			}
			k := textutil.Pad(textutil.Truncate(paint(th, "muted", false, r.key), leftCol), leftCol)
			d := textutil.Truncate(paint(th, "", false, r.desc), rightCol)
			body = append(body, k+"  "+d)
		}
	}
	body = append(body, paint(th, "muted", false, strings.Repeat("─", minInt(innerW, 40))))
	return appendModalFooter(body, "Press ? or Esc to close", innerW, th)
}

func (m *Model) renderHelpOverlay(width, height int) []string {
	return frameModal(m.cfg.Theme, "help", "accent", renderHelpBody(m.cfg.Theme, width, height), width, height)
}
