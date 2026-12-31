// Package config parses the TUI's [ui] settings (issue 0828).
package config

import (
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"
)

// DefaultStatusLine is the status bar item order when the user does not
// configure one.
var DefaultStatusLine = []string{"model", "context", "turn-timer", "cwd"}

// UI holds the [ui] table.
type UI struct {
	Theme              string   `toml:"theme"`
	VimMode            bool     `toml:"vim_mode"`
	StatusLine         []string `toml:"status_line"`
	StatusLineExplicit bool     `toml:"-"`
}

// File is the whole TUI configuration file.
type File struct {
	UI UI `toml:"ui"`
}

// Default returns the built-in configuration.
func Default() File {
	return File{UI: UI{Theme: "terminal", VimMode: false, StatusLine: append([]string(nil), DefaultStatusLine...)}}
}

// Load parses path. A missing file yields the defaults; a malformed file is an
// error (never silently ignored).
func Load(path string) (File, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	var raw struct {
		UI struct {
			Theme      *string   `toml:"theme"`
			VimMode    *bool     `toml:"vim_mode"`
			StatusLine *[]string `toml:"status_line"`
		} `toml:"ui"`
	}
	if err := toml.Unmarshal(b, &raw); err != nil {
		return cfg, fmt.Errorf("tui config %s: %w", path, err)
	}
	if raw.UI.Theme != nil {
		cfg.UI.Theme = *raw.UI.Theme
	}
	if raw.UI.VimMode != nil {
		cfg.UI.VimMode = *raw.UI.VimMode
	}
	if raw.UI.StatusLine != nil {
		cfg.UI.StatusLine = append([]string(nil), (*raw.UI.StatusLine)...)
		cfg.UI.StatusLineExplicit = true
	}
	return cfg, nil
}
