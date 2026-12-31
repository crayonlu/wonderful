// Package theme owns all terminal colour values (issue 0805, Grok theme/mod.rs:1).
// Business view code must never hardcode ANSI colour escapes.
package theme

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// Level is the terminal colour capability level.
type Level int

const (
	Mono Level = iota
	ANSI16
	ANSI256
	TrueColor
)

// Theme is the single source of foreground/background colours for the TUI.
type Theme struct {
	Name       string
	FG         string
	Muted      string
	Accent     string
	Working    string
	NeedsInput string
	Success    string
	Danger     string
	Bg         string
	Surface    string
}

// Dark, Light and TerminalDefault mirror the Grok Dark/Light/Terminal split,
// where TerminalDefault leaves the background unset for both light and dark terms.
func Dark() Theme {
	return Theme{
		Name: "dark", FG: "#e6edf3", Muted: "#8b949e", Accent: "#58a6ff",
		Working: "#d29922", NeedsInput: "#f0883e", Success: "#3fb950", Danger: "#f85149",
		Bg: "#0d1117", Surface: "#161b22",
	}
}

func Light() Theme {
	return Theme{
		Name: "light", FG: "#1f2328", Muted: "#656d76", Accent: "#0969da",
		Working: "#9a6700", NeedsInput: "#bc4c00", Success: "#1a7f37", Danger: "#cf222e",
		Bg: "#ffffff", Surface: "#f3f4f6",
	}
}

func TerminalDefault() Theme {
	t := Dark()
	t.Name = "terminal"
	t.Bg = "" // do not emit a background colour; inherit terminal default
	t.Surface = ""
	return t
}

// TokyoNight is a third built-in dark palette.
func TokyoNight() Theme {
	return Theme{
		Name: "tokyo-night", FG: "#c0caf5", Muted: "#565f89", Accent: "#7aa2f7",
		Working: "#e0af68", NeedsInput: "#ff9e64", Success: "#9ece6a", Danger: "#f7768e",
		Bg: "#1a1b26", Surface: "#24283b",
	}
}

// ByName resolves one of the built-in themes (wonderful-night, wonderful-day,
// tokyo-night, terminal). "auto" is handled by Resolve.
func ByName(name string) (Theme, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "wonderful-night", "night", "dark":
		return Dark(), true
	case "wonderful-day", "day", "light":
		return Light(), true
	case "tokyo-night", "tokyo":
		return TokyoNight(), true
	case "terminal":
		return TerminalDefault(), true
	}
	return Theme{}, false
}

// Resolve turns a configured theme name (including "auto") into a quantized
// Theme for the given terminal capability level.
func Resolve(name string, env func(string) string, level Level) Theme {
	if strings.EqualFold(strings.TrimSpace(name), "auto") || name == "" {
		return Detect(env, level)
	}
	t, ok := ByName(name)
	if !ok {
		t = Dark()
	}
	return Quantize(t, level)
}

// Detect chooses light/dark from OSC 11 / COLORFGBG / COLORTERM / NO_COLOR,
// then quantises colours to the terminal's capability level.
func Detect(env func(string) string, colorLevel Level) Theme {
	get := os.Getenv
	if env != nil {
		get = env
	}
	if get("NO_COLOR") != "" {
		t := Dark()
		t.Name = "mono"
		return Quantize(t, Mono)
	}
	var t Theme
	switch strings.ToLower(get("WF_THEME")) {
	case "light", "day":
		t = Light()
	case "dark", "night":
		t = Dark()
	case "terminal", "auto", "":
		if backgroundIsLight(get) {
			t = Light()
		} else {
			t = Dark()
		}
	default:
		t = Dark()
	}
	return Quantize(t, colorLevel)
}

func backgroundIsLight(get func(string) string) bool {
	if v := get("COLORFGBG"); v != "" {
		parts := strings.Split(v, ";")
		if len(parts) > 1 {
			if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
				return n >= 7 && n != 8 && n != 9
			}
		}
	}
	return false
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

// Quantize reduces hex colours to 256 or 16 palette approximate levels using
// lipgloss's colour profile conversion; Mono clears all colour values.
func Quantize(t Theme, level Level) Theme {
	if level == Mono {
		t.Name = "mono"
		t.FG, t.Muted, t.Accent = "", "", ""
		t.Working, t.NeedsInput, t.Success, t.Danger, t.Bg, t.Surface = "", "", "", "", "", ""
		return t
	}
	if level == TrueColor {
		return t
	}
	profile := colorprofile.ANSI256
	if level == ANSI16 {
		profile = colorprofile.ANSI
	}
	conv := func(hex string) string {
		if hex == "" {
			return ""
		}
		c := profile.Convert(lipgloss.Color(hex))
		if c == nil {
			return ""
		}
		return fmt.Sprint(c)
	}
	t.FG = conv(t.FG)
	t.Muted = conv(t.Muted)
	t.Accent = conv(t.Accent)
	t.Working = conv(t.Working)
	t.NeedsInput = conv(t.NeedsInput)
	t.Success = conv(t.Success)
	t.Danger = conv(t.Danger)
	t.Bg = conv(t.Bg)
	t.Surface = conv(t.Surface)
	return t
}

// Style returns a lipgloss style for a named semantic colour slot.
func (t Theme) Style(slot string) lipgloss.Style {
	return t.styleWithBg(slot, t.Bg)
}

// SurfaceStyle returns a lipgloss style painted on the elevated Surface
// background (falling back to Bg when Surface is unset).
func (t Theme) SurfaceStyle(slot string) lipgloss.Style {
	bg := t.Surface
	if bg == "" {
		bg = t.Bg
	}
	return t.styleWithBg(slot, bg)
}

func (t Theme) styleWithBg(slot, bg string) lipgloss.Style {
	colour := t.FG
	switch slot {
	case "muted":
		colour = t.Muted
	case "accent":
		colour = t.Accent
	case "working":
		colour = t.Working
	case "needs_input":
		colour = t.NeedsInput
	case "success":
		colour = t.Success
	case "danger":
		colour = t.Danger
	}
	st := lipgloss.NewStyle()
	if colour != "" {
		st = st.Foreground(lipgloss.Color(colour))
	}
	if bg != "" {
		st = st.Background(lipgloss.Color(bg))
	}
	return st
}
