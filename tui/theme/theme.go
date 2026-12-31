// Package theme provides the single terminal-native palette for wonderful TUI,
// following grok-build's Theme::terminal() design:
//   - Zero opaque background cells (Bg is always unset / Reset) so the
//     terminal's own canvas shows through on both dark and light profiles.
//   - Primary body text uses Reset (the terminal's default foreground).
//   - Readable secondary/muted text uses Reset + SGR Faint/DIM (never bright
//     black), so de-emphasis scales with the host terminal's foreground.
//   - Decorative chrome (borders, rules, gutters) uses ANSI bright black (8).
//   - Semantic accents use sparse named ANSI-16 colours (1–6) that survive
//     every colour depth without RGB polarity detection.
package theme

import (
	"os"
	"strings"

	"charm.land/lipgloss/v2"
)

// Level is the terminal colour capability level.
type Level int

const (
	Mono Level = iota
	ANSI16
	ANSI256
	TrueColor
)

// Theme holds the semantic ANSI-16 colour slots for the TUI.
// Empty strings mean Reset (inherit the terminal's default fg/bg).
type Theme struct {
	Name       string
	FG         string // "" = terminal default fg
	Muted      string // "" = terminal default fg + SGR Faint/DIM
	Border     string // "8" = ANSI bright black (decorative chrome only)
	Accent     string // "6" = ANSI cyan
	Working    string // "5" = ANSI magenta
	NeedsInput string // "3" = ANSI yellow
	Success    string // "2" = ANSI green
	Danger     string // "1" = ANSI red
	Bg         string // "" = terminal default bg (transparent canvas)
}

// Terminal returns the single terminal-native, polarity-safe palette.
func Terminal() Theme {
	return Theme{
		Name:       "terminal",
		FG:         "",
		Muted:      "",
		Border:     "8",
		Accent:     "6",
		Working:    "5",
		NeedsInput: "3",
		Success:    "2",
		Danger:     "1",
		Bg:         "",
	}
}

// IsMono reports whether all colour/SGR output is disabled (NO_COLOR / dumb).
func (t Theme) IsMono() bool {
	return t.Name == "mono" ||
		(t.FG == "" && t.Muted == "" && t.Border == "" &&
			t.Accent == "" && t.Working == "" && t.NeedsInput == "" &&
			t.Success == "" && t.Danger == "" && t.Bg == "")
}

// Detect returns the terminal-native theme quantized to colorLevel (or Mono
// when NO_COLOR is set).
func Detect(env func(string) string, colorLevel Level) Theme {
	get := os.Getenv
	if env != nil {
		get = env
	}
	if get("NO_COLOR") != "" {
		return Quantize(Terminal(), Mono)
	}
	return Quantize(Terminal(), colorLevel)
}

// DetectLevel reads the terminal colour capability from the environment.
func DetectLevel(get func(string) string) Level {
	if get("NO_COLOR") != "" {
		return Mono
	}
	switch strings.ToLower(get("COLORTERM")) {
	case "truecolor", "24bit":
		return TrueColor
	}
	if get("TERM") != "" && strings.Contains(get("TERM"), "256color") {
		return ANSI256
	}
	if get("TERM") == "" || get("TERM") == "dumb" {
		return Mono
	}
	return ANSI16
}

// Quantize strips all colour slots under Mono and preserves the named ANSI-16
// slots unchanged at ANSI16, ANSI256 and TrueColor.
func Quantize(t Theme, level Level) Theme {
	if level == Mono {
		return Theme{Name: "mono"}
	}
	return t
}

// Style returns a lipgloss style for a named semantic slot.
// Backgrounds are never painted so the terminal canvas always shows through.
func (t Theme) Style(slot string) lipgloss.Style {
	if t.IsMono() {
		return lipgloss.NewStyle()
	}
	switch slot {
	case "muted":
		if t.Muted != "" {
			return lipgloss.NewStyle().Foreground(lipgloss.Color(t.Muted))
		}
		return lipgloss.NewStyle().Faint(true)
	case "border":
		if t.Border != "" {
			return lipgloss.NewStyle().Foreground(lipgloss.Color(t.Border))
		}
		return lipgloss.NewStyle().Faint(true)
	case "accent":
		return fgStyle(t.Accent)
	case "working":
		return fgStyle(t.Working)
	case "needs_input":
		return fgStyle(t.NeedsInput)
	case "success":
		return fgStyle(t.Success)
	case "danger":
		return fgStyle(t.Danger)
	default:
		return fgStyle(t.FG)
	}
}

// SelectionStyle returns a polarity-safe reverse-video highlight style
// (zero opaque background colour, matching grok-build's selection_overlay).
func (t Theme) SelectionStyle(slot string) lipgloss.Style {
	if t.IsMono() {
		return lipgloss.NewStyle()
	}
	return t.Style(slot).Reverse(true)
}

func fgStyle(colour string) lipgloss.Style {
	st := lipgloss.NewStyle()
	if colour != "" {
		st = st.Foreground(lipgloss.Color(colour))
	}
	return st
}
