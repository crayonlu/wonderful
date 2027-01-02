package theme

import "strings"

// Dark returns the ANSI-16 accent palette tuned for dark terminal backgrounds.
func Dark() Theme {
	t := Terminal()
	t.Name = "dark"
	return t
}

// Light returns high-contrast ANSI accents for light terminal backgrounds:
// blue replaces cyan as the primary accent so focus and links stay legible on
// bright canvases.
func Light() Theme {
	t := Terminal()
	t.Name = "light"
	t.Accent = "4"
	return t
}

// ForName resolves a concrete theme name ("terminal", "dark", "light", "mono")
// quantized to level. The second return value is false for unknown names.
func ForName(name string, level Level) (Theme, bool) {
	if level == Mono {
		return Quantize(Terminal(), Mono), true
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "terminal", "terminal-default", "transparent", "native":
		return Quantize(Terminal(), level), true
	case "dark", "dark-default":
		return Quantize(Dark(), level), true
	case "light", "day":
		return Quantize(Light(), level), true
	case "mono", "no-color", "nocolor", "none":
		return Quantize(Terminal(), Mono), true
	default:
		return Theme{}, false
	}
}
