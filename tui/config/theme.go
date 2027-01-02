package config

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/theme"
)

// ResolveTheme resolves ui.Theme (including "auto"/"system" and the configured
// dark/light mappings) to a concrete, color-level-quantized theme.
func ResolveTheme(ui UI, get func(string) string) theme.Theme {
	if get == nil {
		get = os.Getenv
	}
	level := theme.DetectLevel(get)
	if get("NO_COLOR") != "" {
		return theme.Quantize(theme.Terminal(), theme.Mono)
	}
	name := strings.ToLower(strings.TrimSpace(ui.Theme))
	if name == "auto" || name == "system" {
		mode := DetectAppearance(get)
		sub := strings.TrimSpace(ui.AutoDarkTheme)
		if mode == "light" {
			sub = strings.TrimSpace(ui.AutoLightTheme)
		}
		if sub == "" || strings.EqualFold(sub, "auto") || strings.EqualFold(sub, "system") {
			sub = mode
		}
		name = strings.ToLower(sub)
	}
	if th, ok := theme.ForName(name, level); ok {
		return th
	}
	return theme.Detect(get, level)
}

// DetectAppearance returns "dark" or "light" from explicit env hints, terminal
// background hints, or (on macOS desktops) the system appearance preference.
func DetectAppearance(get func(string) string) string {
	if get == nil {
		get = os.Getenv
	}
	for _, key := range []string{"WF_APPEARANCE", "GROK_APPEARANCE", "LC_GROK_APPEARANCE"} {
		switch strings.ToLower(strings.TrimSpace(get(key))) {
		case "dark":
			return "dark"
		case "light":
			return "light"
		}
	}
	for _, key := range []string{"TERM_THEME", "VSCODE_THEME"} {
		v := strings.ToLower(get(key))
		if strings.Contains(v, "light") {
			return "light"
		}
		if strings.Contains(v, "dark") {
			return "dark"
		}
	}
	if cbg := get("COLORFGBG"); cbg != "" {
		parts := strings.Split(cbg, ";")
		last := strings.TrimSpace(parts[len(parts)-1])
		if n, err := strconv.Atoi(last); err == nil {
			if n == 7 || n >= 15 {
				return "light"
			}
			if n >= 0 {
				return "dark"
			}
		}
	}
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		defer cancel()
		out, err := exec.CommandContext(ctx, "defaults", "read", "-g", "AppleInterfaceStyle").Output()
		if err == nil {
			if strings.Contains(strings.ToLower(string(out)), "dark") {
				return "dark"
			}
			return "light"
		}
		// `defaults` exits 1 with "does not exist" when the Mac is in Light mode.
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
			return "light"
		}
	}
	return "dark"
}
