// Package settings defines the pure state and schema for the interactive
// /settings modal, modeled on Grok Build's settings modal.
package settings

import (
	"strconv"
	"strings"
)

// Tabs mirror Grok Build's settings tabs that correspond to wf settings.
var Categories = []string{"Appearance", "Mouse", "Editor & Input"}

const (
	TabAppearance = 0
	TabMouse      = 1
	TabEditor     = 2
)

// Kind describes how a setting row is edited.
type Kind int

const (
	KindBool Kind = iota
	KindEnum
	KindInt
)

// Option is one selectable choice for an Enum row.
type Option struct {
	Value string
	Label string
}

// Row describes one configurable setting and its effective current value.
type Row struct {
	Key         string // dotted TOML path: "ui.theme" or "keys.vim"
	Label       string
	Tab         int
	Kind        Kind
	Options     []Option
	Value       string
	Default     string
	Min, Max    int
	Step        int
	Description string
	Keywords    string
}

// Action is a value change or reset produced by the modal, ready to persist.
type Action struct {
	Key   string
	Value any // string, bool, or int64 for TOML writes
	Reset bool
}

// State is the pure interaction state of an open /settings modal.
type State struct {
	Rows        []Row
	Tab         int
	Selected    int // index into Visible()
	Filter      string
	Filtering   bool // true while typing into the filter field
	Choosing    bool // Enum chooser open below selected row
	ChoiceIndex int
	EditInt     bool // numeric text edit mode on selected Int row
	EditBuf     string
}

// NewState builds the settings schema with current effective values from
// config (values map uses dotted keys like "ui.theme" and "keys.vim").
func NewState(values map[string]string) *State {
	s := &State{Tab: TabAppearance}
	s.Rows = schemaRows(values)
	return s
}

func valOr(values map[string]string, key, def string) string {
	if v, ok := values[key]; ok && strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

func schemaRows(v map[string]string) []Row {
	statusType := valOr(v, "ui.status_line.type", "builtin")
	statusOpts := []Option{
		{"builtin", "Builtin (model · cwd · context)"},
		{"disabled", "Hidden"},
	}
	if statusType == "command" || v["ui.status_line.has_command"] == "true" {
		statusOpts = append(statusOpts, Option{"command", "External command script"})
	}

	rows := []Row{
		{Key: "ui.theme", Label: "Theme", Tab: TabAppearance, Kind: KindEnum, Default: "terminal",
			Options:     []Option{{"terminal", "Terminal native"}, {"dark", "Dark ANSI accents"}, {"light", "Light high contrast"}, {"mono", "Monochrome (no color)"}, {"auto", "Auto (follow system)"}},
			Description: "Color palette for the UI. Auto uses auto_dark_theme / auto_light_theme.", Keywords: "color colour palette appearance theme"},
		{Key: "ui.auto_dark_theme", Label: "Auto dark theme", Tab: TabAppearance, Kind: KindEnum, Default: "dark",
			Options:     []Option{{"dark", "Dark ANSI accents"}, {"terminal", "Terminal native"}, {"mono", "Monochrome (no color)"}},
			Description: "Theme used when Theme = auto and the system is in dark mode.", Keywords: "dark system night theme"},
		{Key: "ui.auto_light_theme", Label: "Auto light theme", Tab: TabAppearance, Kind: KindEnum, Default: "light",
			Options:     []Option{{"light", "Light high contrast"}, {"terminal", "Terminal native"}, {"dark", "Dark ANSI accents"}, {"mono", "Monochrome (no color)"}},
			Description: "Theme used when Theme = auto and the system is in light mode.", Keywords: "light day system theme"},
		{Key: "ui.compact_mode", Label: "Compact mode", Tab: TabAppearance, Kind: KindBool, Default: "false",
			Description: "Remove blank spacing lines between transcript entries. Also /compact-mode.", Keywords: "density spacing padding"},
		{Key: "ui.show_thinking_blocks", Label: "Show thinking blocks", Tab: TabAppearance, Kind: KindBool, Default: "true",
			Description: "Show thinking/reasoning blocks in the transcript. Off collapses them to a single label.", Keywords: "reasoning thoughts thinking"},
		{Key: "ui.tool_call_density", Label: "Tool call density", Tab: TabAppearance, Kind: KindEnum, Default: "compact-all-grouped",
			Options: []Option{
				{"compact-all-grouped", "Compact grouped (default)"},
				{"compact-shells", "Shell output expanded"},
				{"compact-ungrouped", "Compact ungrouped"},
				{"compact-grouped", "Compact grouped"},
				{"detailed", "Detailed (diffs + full output)"},
			},
			Description: "How much of each tool call shows by default. Also /density.", Keywords: "tool density collapse expand diff"},
		{Key: "ui.page_flip_on_send", Label: "Snap prompt to top on send", Tab: TabAppearance, Kind: KindBool, Default: "false",
			Description: "On send, pin the new prompt at the top of the viewport instead of following the tail.", Keywords: "scroll send page flip top"},
		{Key: "ui.shortcut_hints", Label: "Shortcut hints", Tab: TabAppearance, Kind: KindEnum, Default: "full",
			Options:     []Option{{"full", "Full"}, {"minimal", "Minimal"}},
			Description: "Minimal shows only ? help while the prompt is empty and idle.", Keywords: "footer hints shortcuts bar"},
		{Key: "ui.status_line.type", Label: "Status line", Tab: TabAppearance, Kind: KindEnum, Default: "builtin",
			Options:     statusOpts,
			Description: "Footer status segments. External command rows come from [ui.status_line] command.", Keywords: "status line command footer model cwd"},
		{Key: "ui.max_thoughts_width", Label: "Max thoughts width", Tab: TabAppearance, Kind: KindInt, Default: "0",
			Min: 0, Max: 500, Step: 20, Description: "Maximum column width for thinking blocks (0 = full width, 40–500).", Keywords: "thinking width columns"},
		{Key: "ui.tab_width", Label: "Code tab width", Tab: TabAppearance, Kind: KindInt, Default: "4",
			Min: 1, Max: 16, Step: 1, Description: "Spaces per tab character inside code blocks.", Keywords: "tab spaces code indent"},

		{Key: "ui.scroll_speed", Label: "Scroll speed", Tab: TabMouse, Kind: KindInt, Default: "50",
			Min: 1, Max: 100, Step: 5, Description: "Mouse-wheel scroll speed multiplier (50 = 1.0x, range 1–100).", Keywords: "speed mouse wheel scroll"},
		{Key: "ui.scroll_mode", Label: "Scroll input", Tab: TabMouse, Kind: KindEnum, Default: "auto",
			Options:     []Option{{"auto", "Auto-detect"}, {"wheel", "Mouse wheel (fixed lines)"}, {"trackpad", "Trackpad (smooth 1-line steps)"}},
			Description: "Scroll input classification. Trackpad uses smooth single-line steps unless Scroll lines is set.", Keywords: "wheel trackpad scroll input"},
		{Key: "ui.scroll_lines", Label: "Scroll lines", Tab: TabMouse, Kind: KindInt, Default: "0",
			Min: 0, Max: 10, Step: 1, Description: "Explicit lines per scroll tick (1–10). 0 keeps the speed multiplier.", Keywords: "lines notch wheel scroll"},
		{Key: "ui.invert_scroll", Label: "Invert scroll", Tab: TabMouse, Kind: KindBool, Default: "false",
			Description: "Reverse vertical scroll direction (natural scrolling).", Keywords: "invert natural direction reverse mouse"},

		{Key: "keys.vim", Label: "Vim keys", Tab: TabEditor, Kind: KindEnum, Default: "off",
			Options: []Option{
				{"off", "Off"},
				{"nav", "Navigation (j/k in scrollback & dashboard)"},
				{"all", "All (plus prompt Normal/Insert editing)"},
			},
			Description: "Where vim keys apply. All also lets Esc enter prompt Normal mode. Saved under [keys] vim.", Keywords: "vim keys mode normal insert nav"},
		{Key: "ui.multiline_default", Label: "Start in multiline", Tab: TabEditor, Kind: KindBool, Default: "false",
			Description: "Enter inserts a newline; Shift+Enter or Alt+Enter sends. Also applies to Dashboard composer.", Keywords: "multiline newline input enter editor"},
		{Key: "ui.follow_up_behavior", Label: "Follow-up behavior", Tab: TabEditor, Kind: KindEnum, Default: "steer",
			Options:     []Option{{"steer", "Steer (inject mid-turn)"}, {"queue", "Queue (wait for turn end)"}},
			Description: "What plain Enter does with a message sent while a turn is running.", Keywords: "follow up queue steer behavior"},
		{Key: "ui.double_escape", Label: "Double Esc", Tab: TabEditor, Kind: KindEnum, Default: "none",
			Options:     []Option{{"none", "Do nothing (keep current Esc ladder)"}, {"rewind", "Open rewind list (as /rewind)"}},
			Description: "What pressing Esc twice on an idle empty prompt opens.", Keywords: "escape double rewind"},
		{Key: "ui.single_ctrl_c_quit", Label: "Single Ctrl+C quit", Tab: TabEditor, Kind: KindBool, Default: "false",
			Description: "One Ctrl+C quits when there is no draft, modal, or running turn to drop.", Keywords: "ctrl+c quit exit single"},
		{Key: "ui.default_selected_permission", Label: "Default selected permission", Tab: TabEditor, Kind: KindEnum, Default: "allow_once",
			Options:     []Option{{"allow_once", "Allow once"}, {"reject", "Reject"}, {"allow_command_always", "Always allow this command"}},
			Description: "Which option is preselected when a permission prompt opens.", Keywords: "permission approval default preselect"},
	}
	for i := range rows {
		r := &rows[i]
		cur := valOr(v, r.Key, r.Default)
		r.Value = cur
		if r.Kind == KindEnum && optionIndex(r.Options, cur) < 0 {
			r.Options = append([]Option{{cur, cur}}, r.Options...)
		}
	}
	return rows
}

func optionIndex(opts []Option, val string) int {
	for i, o := range opts {
		if o.Value == val {
			return i
		}
	}
	return -1
}

// Visible returns row indices visible under the active tab and filter.
// When a filter is non-empty it searches across all tabs (like Grok).
func (s *State) Visible() []int {
	var out []int
	q := strings.ToLower(strings.TrimSpace(s.Filter))
	for i := range s.Rows {
		r := &s.Rows[i]
		if q == "" && r.Tab != s.Tab {
			continue
		}
		if q != "" && !rowMatches(r, q) {
			continue
		}
		out = append(out, i)
	}
	return out
}

func rowMatches(r *Row, q string) bool {
	for _, field := range []string{r.Label, r.Key, r.Keywords, r.Description} {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

// SelectedRow returns the currently highlighted visible row, or nil.
func (s *State) SelectedRow() *Row {
	vis := s.Visible()
	if len(vis) == 0 {
		return nil
	}
	s.Selected = min(max(s.Selected, 0), len(vis)-1)
	return &s.Rows[vis[s.Selected]]
}

func (s *State) clampSelection() {
	n := len(s.Visible())
	if n == 0 {
		s.Selected = 0
		return
	}
	s.Selected = min(max(s.Selected, 0), n-1)
}

// Move moves highlight (or chooser highlight when Choosing) by delta.
func (s *State) Move(delta int) {
	if s.Choosing {
		r := s.SelectedRow()
		if r != nil {
			s.ChoiceIndex = min(max(s.ChoiceIndex+delta, 0), len(r.Options)-1)
		}
		return
	}
	if s.EditInt {
		return
	}
	n := len(s.Visible())
	if n == 0 {
		s.Selected = 0
		return
	}
	s.Selected = min(max(s.Selected+delta, 0), n-1)
}

// SwitchTab switches category tabs and resets selection/filter.
func (s *State) SwitchTab(delta int) {
	s.Tab = (s.Tab + delta + len(Categories)) % len(Categories)
	s.Filter = ""
	s.Filtering = false
	s.Selected = 0
	s.Choosing = false
	s.EditInt = false
}

// ResetTransient closes inline chooser/editor without applying.
func (s *State) ResetTransient() {
	s.Choosing = false
	s.EditInt = false
	s.EditBuf = ""
}

// RefreshValues updates row values from config without disturbing cursor.
func (s *State) RefreshValues(values map[string]string) {
	for i := range s.Rows {
		r := &s.Rows[i]
		if v, ok := values[r.Key]; ok && strings.TrimSpace(v) != "" {
			r.Value = v
		}
	}
	s.clampSelection()
}

// TypeFilter appends printable filter text and exits chooser/edit mode.
func (s *State) TypeFilter(text string) {
	s.Choosing = false
	s.EditInt = false
	s.Filtering = true
	s.Filter += text
	s.Selected = 0
}

// Backspace handles Backspace in filter or integer edit mode.
func (s *State) Backspace() {
	if s.EditInt {
		if len(s.EditBuf) > 0 {
			s.EditBuf = s.EditBuf[:len(s.EditBuf)-1]
		}
		return
	}
	if s.Filter != "" {
		r := []rune(s.Filter)
		s.Filter = string(r[:len(r)-1])
		s.Filtering = true
		s.Selected = 0
	}
}

// CycleStep returns the new value when Left/Right or +/- is pressed on a row.
func (s *State) CycleStep(r *Row, dir int) (string, bool) {
	if r == nil || dir == 0 {
		return "", false
	}
	switch r.Kind {
	case KindBool:
		return strconv.FormatBool(dir > 0), true
	case KindEnum:
		idx := optionIndex(r.Options, r.Value)
		if idx < 0 {
			idx = 0
		}
		n := len(r.Options)
		idx = (idx + (dir % n) + n) % n
		return r.Options[idx].Value, true
	case KindInt:
		cur, _ := strconv.Atoi(r.Value)
		step := max(r.Step, 1)
		next := cur + dir*step
		if r.Key == "ui.max_thoughts_width" {
			// 0 = uncapped; non-zero values clamp into [40, 500].
			if dir < 0 && next < 40 {
				next = 0
			} else if dir > 0 && cur == 0 {
				next = 40
			} else if next > 0 {
				next = min(max(next, 40), r.Max)
			}
		} else {
			next = min(max(next, r.Min), r.Max)
		}
		if next == cur {
			return "", false
		}
		return strconv.Itoa(next), true
	}
	return "", false
}

// Activate handles Space/Enter on a selected row in normal (non-filtering) mode:
// Bool toggles immediately, Enum opens the inline chooser, Int opens text edit.
func (s *State) Activate() *Action {
	if s.Choosing || s.EditInt {
		return nil
	}
	r := s.SelectedRow()
	if r == nil {
		return nil
	}
	switch r.Kind {
	case KindBool:
		next := "true"
		if r.Value == "true" {
			next = "false"
		}
		r.Value = next
		return &Action{Key: r.Key, Value: next == "true"}
	case KindEnum:
		s.Choosing = true
		s.ChoiceIndex = max(optionIndex(r.Options, r.Value), 0)
	case KindInt:
		s.EditInt = true
		s.EditBuf = r.Value
	}
	return nil
}

// CommitChoice applies the highlighted chooser option (Enum mode).
func (s *State) CommitChoice() *Action {
	if !s.Choosing {
		return nil
	}
	r := s.SelectedRow()
	s.Choosing = false
	if r == nil || s.ChoiceIndex < 0 || s.ChoiceIndex >= len(r.Options) {
		return nil
	}
	val := r.Options[s.ChoiceIndex].Value
	r.Value = val
	return &Action{Key: r.Key, Value: val}
}

// CommitIntEdit parses and applies the typed integer value.
func (s *State) CommitIntEdit() *Action {
	r := s.SelectedRow()
	s.EditInt = false
	if r == nil {
		return nil
	}
	n, err := strconv.Atoi(s.EditBuf)
	if err != nil {
		return nil
	}
	snap := s.CycleStepIntClamped(r, n)
	r.Value = strconv.Itoa(snap)
	return &Action{Key: r.Key, Value: int64(snap)}
}

func (s *State) CycleStepIntClamped(r *Row, n int) int {
	n = min(max(n, r.Min), r.Max)
	if r.Key == "ui.max_thoughts_width" && n > 0 && n < 40 {
		n = 40
	}
	return n
}
