// Package config parses the TUI's [ui] settings (issue 0828), including the
// Grok-compatible [keys], [features], [ui.status_line] and scrolling options.
package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// DefaultStatusLine is the status bar item order when the user does not
// configure one.
var DefaultStatusLine = []string{"model", "context", "turn-timer", "cwd"}

// UI holds the merged [ui] table and related TUI appearance settings.
type UI struct {
	Theme              string   `toml:"theme"`
	ThemeExplicit      bool     `toml:"-"`
	VimMode            bool     `toml:"vim_mode"`
	StatusLine         []string `toml:"status_line"`
	StatusLineExplicit bool     `toml:"-"`

	// Vim is the effective mode: "off" | "nav" | "all". VimMode mirrors Vim != "off".
	Vim                     string `toml:"-"`
	AutoDarkTheme           string
	AutoLightTheme          string
	CompactMode             bool
	ShowThinkingBlocks      bool
	HoverPreview            bool
	ToolCallDensity         string
	PageFlipOnSend          bool
	MultilineDefault        bool
	FollowUpBehavior        string // "steer" | "queue"
	DoubleEscape            string // "none" | "rewind"
	ScrollLines             int    // 0 = unset (use per-terminal default); 1-10 explicit
	ScrollSpeed             int    // 1-100, 50 = 1.0x
	ScrollMode              string // "auto" | "wheel" | "trackpad"
	InvertScroll            bool
	ShortcutHints           string // "full" | "minimal"
	SingleCtrlCQuit         bool
	DefaultSelectedPerm     string
	TabWidth                int
	OuterHPad               int  // -1 = auto (default); 0-64 explicit outer gutter
	MaxContentWidth         int  // default 128 centered cap; 0 = full width inside gutters
	MaxContentWidthExplicit bool `toml:"-"`
	MaxThoughtsWidth        int  // 0 = uncapped; 40-500 caps thinking block width
	StatusLineType          string
	StatusLineCommand       string
	StatusLinePadding       int
	StatusLineRefreshSec    int
	StatusLineTableExplicit bool
}

// File is the whole TUI configuration file.
type File struct {
	UI          UI
	KeysVim     string
	Keybindings bool
}

// Default returns the built-in configuration.
func Default() File {
	return File{
		UI: UI{
			Theme: "terminal", VimMode: false, Vim: "off", OuterHPad: -1, MaxContentWidth: 128,
			StatusLine:          slices.Clone(DefaultStatusLine),
			ShowThinkingBlocks:  true,
			ToolCallDensity:     "compact-all-grouped",
			FollowUpBehavior:    "steer",
			DoubleEscape:        "none",
			ScrollSpeed:         50,
			ScrollMode:          "auto",
			ShortcutHints:       "full",
			DefaultSelectedPerm: "allow_once",
			TabWidth:            4,
		},
		KeysVim: "off",
	}
}

type rawUI struct {
	Theme               *string `toml:"theme"`
	VimMode             *bool   `toml:"vim_mode"`
	AutoDarkTheme       *string `toml:"auto_dark_theme"`
	AutoLightTheme      *string `toml:"auto_light_theme"`
	CompactMode         *bool   `toml:"compact_mode"`
	ShowThinkingBlocks  *bool   `toml:"show_thinking_blocks"`
	HoverPreview        *bool   `toml:"hover_preview"`
	ToolCallDensity     *string `toml:"tool_call_density"`
	PageFlipOnSend      *bool   `toml:"page_flip_on_send"`
	MultilineDefault    *bool   `toml:"multiline_default"`
	FollowUpBehavior    *string `toml:"follow_up_behavior"`
	DoubleEscape        *string `toml:"double_escape"`
	ScrollLines         *int    `toml:"scroll_lines"`
	ScrollSpeed         *int    `toml:"scroll_speed"`
	ScrollMode          *string `toml:"scroll_mode"`
	InvertScroll        *bool   `toml:"invert_scroll"`
	ShortcutHints       *string `toml:"shortcut_hints"`
	SingleCtrlCQuit     *bool   `toml:"single_ctrl_c_quit"`
	DefaultSelectedPerm *string `toml:"default_selected_permission"`
	MaxThoughtsWidth    *int    `toml:"max_thoughts_width"`
	TabWidth            *int    `toml:"tab_width"`
	OuterHPad           *int    `toml:"outer_hpad"`
	MaxContentWidth     *int    `toml:"max_content_width"`
}

type rawStatusLine struct {
	Type            string
	Items           []string
	Command         string
	Padding         *int
	RefreshInterval *int
	IsTable         bool
}

func parseStatusLine(v any) (*rawStatusLine, error) {
	if v == nil {
		return nil, nil
	}
	switch val := v.(type) {
	case []any:
		items := make([]string, 0, len(val))
		for _, item := range val {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("WF0828: status_line array must contain only strings")
			}
			items = append(items, s)
		}
		return &rawStatusLine{Items: items}, nil
	case map[string]any:
		s := &rawStatusLine{IsTable: true, Type: "builtin"}
		if t, ok := val["type"].(string); ok {
			s.Type = strings.ToLower(strings.TrimSpace(t))
			if s.Type == "" {
				s.Type = "builtin"
			}
		}
		if rawItems, ok := val["items"]; ok {
			arr, ok := rawItems.([]any)
			if !ok {
				return nil, errors.New("WF0828: ui.status_line.items must be a string array")
			}
			for _, item := range arr {
				str, ok := item.(string)
				if !ok {
					return nil, errors.New("WF0828: ui.status_line.items must contain only strings")
				}
				s.Items = append(s.Items, str)
			}
		}
		if cmd, ok := val["command"].(string); ok {
			s.Command = strings.TrimSpace(cmd)
		}
		if p, ok := toInt(val["padding"]); ok {
			s.Padding = &p
		}
		if r, ok := toInt(val["refresh_interval"]); ok {
			s.RefreshInterval = &r
		}
		return s, nil
	default:
		return nil, errors.New("WF0828: status_line must be a string array or [ui.status_line] table")
	}
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int64:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}

type rawFile struct {
	UI         rawUI          `toml:"ui"`
	StatusLine *rawStatusLine `toml:"-"`
	Keys       struct {
		Vim *string `toml:"vim"`
	} `toml:"keys"`
	Features struct {
		Keybindings *bool `toml:"keybindings"`
	} `toml:"features"`
	Scrollback struct {
		Display struct {
			TabWidth *int `toml:"tab_width"`
		} `toml:"display"`
	} `toml:"scrollback"`
}

func readRaw(path string) (*rawFile, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("WF0828: read tui config %s: %w", path, err)
	}
	var raw rawFile
	if err := toml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("WF0828: tui config %s: %w", path, err)
	}
	var slDoc struct {
		UI struct {
			StatusLine any `toml:"status_line"`
		} `toml:"ui"`
	}
	if err := toml.Unmarshal(b, &slDoc); err != nil {
		return nil, fmt.Errorf("WF0828: tui config %s: %w", path, err)
	}
	sl, err := parseStatusLine(slDoc.UI.StatusLine)
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", err, path)
	}
	raw.StatusLine = sl
	return &raw, nil
}

func setEnum(dst *string, raw *string, allowed ...string) {
	if raw == nil {
		return
	}
	v := strings.ToLower(strings.TrimSpace(*raw))
	if slices.Contains(allowed, v) {
		*dst = v
	}
}

func setPtr[T any](dst *T, raw *T) {
	if raw != nil {
		*dst = *raw
	}
}

func (r *rawFile) apply(cfg *File) {
	u := &cfg.UI
	if r.UI.Theme != nil {
		u.Theme = strings.ToLower(strings.TrimSpace(*r.UI.Theme))
		u.ThemeExplicit = true
	}
	// Precedence within a layer: keys.vim beats legacy ui.vim_mode.
	if r.Keys.Vim != nil {
		v := strings.ToLower(strings.TrimSpace(*r.Keys.Vim))
		if v == "off" || v == "nav" || v == "all" {
			u.Vim = v
			cfg.KeysVim = v
			u.VimMode = v != "off"
		}
	} else if r.UI.VimMode != nil {
		u.VimMode = *r.UI.VimMode
		u.Vim = "off"
		if *r.UI.VimMode {
			u.Vim = "nav"
		}
		cfg.KeysVim = u.Vim
	}
	if r.StatusLine != nil {
		s := r.StatusLine
		if !s.IsTable {
			u.StatusLine = slices.Clone(s.Items)
			u.StatusLineExplicit = true
			u.StatusLineType = ""
			u.StatusLineTableExplicit = false
		} else {
			u.StatusLineTableExplicit = true
			u.StatusLineExplicit = true
			switch s.Type {
			case "builtin":
				u.StatusLineType = "builtin"
				if s.Items != nil {
					u.StatusLine = slices.Clone(s.Items)
				}
			case "command":
				u.StatusLineType = "command"
				u.StatusLineCommand = s.Command
			case "disabled", "off", "none", "hidden":
				u.StatusLineType = "disabled"
			}
			if s.Padding != nil {
				u.StatusLinePadding = min(max(*s.Padding, 0), 16)
			}
			if s.RefreshInterval != nil && *s.RefreshInterval >= 1 {
				u.StatusLineRefreshSec = min(*s.RefreshInterval, 86400)
			}
		}
	}
	setPtr(&u.AutoDarkTheme, r.UI.AutoDarkTheme)
	setPtr(&u.AutoLightTheme, r.UI.AutoLightTheme)
	setPtr(&u.CompactMode, r.UI.CompactMode)
	setPtr(&u.ShowThinkingBlocks, r.UI.ShowThinkingBlocks)
	setPtr(&u.HoverPreview, r.UI.HoverPreview)
	setEnum(&u.ToolCallDensity, r.UI.ToolCallDensity,
		"detailed", "compact-shells", "compact-ungrouped", "compact-grouped", "compact-all-grouped")
	setPtr(&u.PageFlipOnSend, r.UI.PageFlipOnSend)
	setPtr(&u.MultilineDefault, r.UI.MultilineDefault)
	setEnum(&u.FollowUpBehavior, r.UI.FollowUpBehavior, "steer", "queue")
	setEnum(&u.DoubleEscape, r.UI.DoubleEscape, "none", "rewind")
	if r.UI.ScrollLines != nil {
		u.ScrollLines = min(max(*r.UI.ScrollLines, 1), 10)
	}
	if r.UI.ScrollSpeed != nil {
		u.ScrollSpeed = min(max(*r.UI.ScrollSpeed, 1), 100)
	}
	setEnum(&u.ScrollMode, r.UI.ScrollMode, "auto", "wheel", "trackpad")
	setPtr(&u.InvertScroll, r.UI.InvertScroll)
	setEnum(&u.ShortcutHints, r.UI.ShortcutHints, "full", "minimal")
	setPtr(&u.SingleCtrlCQuit, r.UI.SingleCtrlCQuit)
	if r.UI.DefaultSelectedPerm != nil {
		switch strings.ToLower(strings.TrimSpace(*r.UI.DefaultSelectedPerm)) {
		case "allow_once":
			u.DefaultSelectedPerm = "allow_once"
		case "reject", "reject_once", "reject_always":
			u.DefaultSelectedPerm = "reject"
		case "allow_command_always":
			u.DefaultSelectedPerm = "allow_command_always"
		case "always_allow_all_sessions":
			u.DefaultSelectedPerm = "always_allow_all_sessions"
		}
	}
	if r.UI.MaxThoughtsWidth != nil {
		u.MaxThoughtsWidth = min(max(*r.UI.MaxThoughtsWidth, 40), 500)
	}
	if r.UI.TabWidth != nil {
		u.TabWidth = min(max(*r.UI.TabWidth, 1), 16)
	}
	if r.UI.OuterHPad != nil {
		u.OuterHPad = min(max(*r.UI.OuterHPad, -1), 64)
	}
	if r.UI.MaxContentWidth != nil {
		u.MaxContentWidth = min(max(*r.UI.MaxContentWidth, 0), 1000)
		if u.MaxContentWidth > 0 && u.MaxContentWidth < 40 {
			u.MaxContentWidth = 40
		}
		u.MaxContentWidthExplicit = true
	}
	if r.Scrollback.Display.TabWidth != nil {
		u.TabWidth = min(max(*r.Scrollback.Display.TabWidth, 1), 16)
	}
	if r.Features.Keybindings != nil {
		cfg.Keybindings = *r.Features.Keybindings
	}
}

// Load parses path over defaults. A missing file yields defaults; malformed TOML
// is an error (never silently ignored).
func Load(path string) (File, error) {
	cfg := Default()
	raw, err := readRaw(path)
	if err != nil {
		return cfg, err
	}
	if raw != nil {
		raw.apply(&cfg)
	}
	return cfg, nil
}

// LoadMerged layers config.toml's [ui]/[keys]/[features] first, then tui.toml,
// then WF_* environment overrides. Later layers only override keys they set.
func LoadMerged(tuiPath, mainConfigPath string, get func(string) string) (File, error) {
	cfg := Default()
	if get == nil {
		get = os.Getenv
	}
	for _, path := range []string{mainConfigPath, tuiPath} {
		if strings.TrimSpace(path) == "" {
			continue
		}
		raw, err := readRaw(path)
		if err != nil {
			return cfg, err
		}
		if raw != nil {
			raw.apply(&cfg)
		}
	}
	cfg.applyEnv(get)
	return cfg, nil
}

func (c *File) applyEnv(get func(string) string) {
	// Apply string enums through their validators so env values behave like TOML.
	raw := &rawFile{}
	raw.UI.Theme = envStr(get, "WF_THEME")
	raw.UI.AutoDarkTheme = envStr(get, "WF_AUTO_DARK_THEME")
	raw.UI.AutoLightTheme = envStr(get, "WF_AUTO_LIGHT_THEME")
	raw.UI.FollowUpBehavior = envStr(get, "WF_FOLLOW_UP_BEHAVIOR")
	raw.UI.DoubleEscape = envStr(get, "WF_DOUBLE_ESCAPE")
	raw.UI.ToolCallDensity = envStr(get, "WF_TOOL_CALL_DENSITY")
	raw.UI.ShortcutHints = envStr(get, "WF_SHORTCUT_HINTS")
	raw.UI.DefaultSelectedPerm = envStr(get, "WF_DEFAULT_SELECTED_PERMISSION")
	if v := envStr(get, "WF_KEYS_VIM"); v != nil {
		raw.Keys.Vim = v
	} else if v := envBool(get, "WF_VIM_MODE"); v != nil {
		raw.UI.VimMode = v
	}
	raw.UI.CompactMode = envBool(get, "WF_COMPACT_MODE")
	raw.UI.ShowThinkingBlocks = envBool(get, "WF_SHOW_THINKING_BLOCKS")
	raw.UI.HoverPreview = envBool(get, "WF_HOVER_PREVIEW")
	raw.UI.PageFlipOnSend = envBool(get, "WF_PAGE_FLIP_ON_SEND")
	raw.UI.MultilineDefault = envBool(get, "WF_MULTILINE_DEFAULT")
	raw.UI.InvertScroll = envBool(get, "WF_INVERT_SCROLL")
	raw.UI.SingleCtrlCQuit = envBool(get, "WF_SINGLE_CTRL_C_QUIT")
	raw.UI.ScrollLines = envInt(get, "WF_SCROLL_LINES")
	raw.UI.ScrollSpeed = envInt(get, "WF_SCROLL_SPEED")
	raw.UI.MaxThoughtsWidth = envInt(get, "WF_MAX_THOUGHTS_WIDTH")
	raw.UI.TabWidth = envInt(get, "WF_TAB_WIDTH")
	raw.UI.OuterHPad = envInt(get, "WF_OUTER_HPAD")
	raw.UI.MaxContentWidth = envInt(get, "WF_MAX_CONTENT_WIDTH")
	raw.UI.ScrollMode = envStr(get, "WF_SCROLL_MODE")
	raw.Features.Keybindings = envBool(get, "WF_KEYBINDINGS")
	if s := strings.TrimSpace(get("WF_STATUS_LINE_TYPE")); s != "" {
		raw.StatusLine = &rawStatusLine{
			IsTable: true, Type: strings.ToLower(s),
			Items: c.UI.StatusLine, Command: firstNonEmpty(get("WF_STATUS_LINE_COMMAND"), c.UI.StatusLineCommand),
		}
	}
	raw.apply(c)
}

func envStr(get func(string) string, key string) *string {
	v := strings.TrimSpace(get(key))
	if v == "" {
		return nil
	}
	return &v
}

func envBool(get func(string) string, key string) *bool {
	v := strings.TrimSpace(get(key))
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		b := true
		return &b
	case "0", "false", "no", "off":
		b := false
		return &b
	}
	return nil
}

func envInt(get func(string) string, key string) *int {
	v := strings.TrimSpace(get(key))
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return nil
	}
	return &n
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
