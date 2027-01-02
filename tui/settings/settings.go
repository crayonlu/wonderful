// Package settings defines the pure state and schema for the interactive
// /settings modal, modeled on Grok Build's settings modal.
package settings

import (
	"strconv"
	"strings"
)

// Categories are the section names rendered inline in the single settings list.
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
	Desc  string
}

// Row describes one configurable setting and its effective current value.
type Row struct {
	Key         string // dotted TOML path: "ui.theme" or "keys.vim"
	Label       string
	Tab         int // section index into Categories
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
	Tab         int // active section (tracked from selection)
	Selected    int // index into Visible()
	Filter      string
	Filtering   bool // true while search input is active (entered via /)
	Choosing    bool // true when chooser detail view is open for selected row
	ChoiceIndex int  // cursor option index in the detail chooser
	EditInt     bool // numeric text edit mode on selected Int row
	EditBuf     string
}

// NewState builds the settings schema with current effective values from
// config (values map uses dotted keys like "ui.theme" and "keys.vim").
func NewState(values map[string]string) *State {
	return &State{Tab: TabAppearance, Rows: schemaRows(values)}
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
		{"builtin", "Builtin", "Model, context, and working directory in the footer."},
		{"disabled", "Hidden", "Hide built-in status segments from the footer."},
	}
	if statusType == "command" || v["ui.status_line.has_command"] == "true" {
		statusOpts = append(statusOpts, Option{"command", "Command", "Render output from [ui.status_line] command script."})
	}

	rows := []Row{
		{Key: "ui.theme", Label: "Theme", Tab: TabAppearance, Kind: KindEnum, Default: "terminal",
			Options: []Option{
				{"terminal", "Terminal", "Use your terminal's own colors and ANSI palette."},
				{"dark", "Dark", "ANSI accent palette tuned for dark backgrounds."},
				{"light", "Light", "Blue-accented high-contrast palette for light backgrounds."},
				{"mono", "Monochrome", "No color at all; rely on text and markers."},
				{"auto", "Auto", "Follow system dark/light appearance using the mappings below."},
			},
			Description: "Color palette for the UI. Also /theme and [ui] theme.", Keywords: "color colour palette appearance theme"},
		{Key: "ui.auto_dark_theme", Label: "Auto dark theme", Tab: TabAppearance, Kind: KindEnum, Default: "dark",
			Options: []Option{
				{"dark", "Dark", "Dark ANSI accent palette."},
				{"terminal", "Terminal", "Terminal-native palette."},
				{"mono", "Monochrome", "No color."},
			},
			Description: "Theme to use when Theme = Auto and the system is in dark mode.", Keywords: "dark system night theme"},
		{Key: "ui.auto_light_theme", Label: "Auto light theme", Tab: TabAppearance, Kind: KindEnum, Default: "light",
			Options: []Option{
				{"light", "Light", "Light high-contrast palette."},
				{"terminal", "Terminal", "Terminal-native palette."},
				{"dark", "Dark", "Dark ANSI accent palette."},
				{"mono", "Monochrome", "No color."},
			},
			Description: "Theme to use when Theme = Auto and the system is in light mode.", Keywords: "light day system theme"},
		{Key: "ui.compact_mode", Label: "Compact mode", Tab: TabAppearance, Kind: KindBool, Default: "false",
			Description: "Remove blank spacing lines between transcript entries. Also /compact-mode.", Keywords: "density spacing padding"},
		{Key: "ui.show_thinking_blocks", Label: "Show thinking blocks", Tab: TabAppearance, Kind: KindBool, Default: "true",
			Description: "Show thinking/reasoning previews while streaming. Off collapses them to a single label.", Keywords: "reasoning thoughts thinking"},
		{Key: "ui.tool_call_density", Label: "Tool call density", Tab: TabAppearance, Kind: KindEnum, Default: "compact-all-grouped",
			Options: []Option{
				{"compact-all-grouped", "Compact", "Compact grouped tool calls (wf default)."},
				{"compact-shells", "Shells", "Show shell output expanded; other tools compact."},
				{"compact-ungrouped", "Ungrouped", "Compact edit and shell cards without grouping."},
				{"compact-grouped", "Grouped", "Grouped compact edit and shell cards."},
				{"detailed", "Detailed", "Show edit diffs and full shell output by default."},
			},
			Description: "How much of each tool call shows by default. Also /density.", Keywords: "tool density collapse expand diff"},
		{Key: "ui.page_flip_on_send", Label: "Snap prompt to top on send", Tab: TabAppearance, Kind: KindBool, Default: "false",
			Description: "When on, sending a prompt pins it at the top of the viewport instead of following the tail.", Keywords: "scroll send page flip top"},
		{Key: "ui.shortcut_hints", Label: "Shortcut hints", Tab: TabAppearance, Kind: KindEnum, Default: "full",
			Options: []Option{
				{"full", "Full", "Show every key hint the footer has room for."},
				{"minimal", "Minimal", "Show only ? help until you type or a turn runs."},
			},
			Description: "Which key hints the bottom bar shows while the prompt is idle and empty.", Keywords: "footer hints shortcuts bar"},
		{Key: "ui.status_line.type", Label: "Status line", Tab: TabAppearance, Kind: KindEnum, Default: "builtin",
			Options:     statusOpts,
			Description: "Built-in status segments shown at the bottom of the session view.", Keywords: "status line command footer model cwd"},
		{Key: "ui.max_thoughts_width", Label: "Max thoughts width", Tab: TabAppearance, Kind: KindInt, Default: "0",
			Min: 0, Max: 500, Step: 20, Description: "Maximum column width for thinking blocks. 0 uses the full width; otherwise 40–500.", Keywords: "thinking width columns"},
		{Key: "ui.tab_width", Label: "Code tab width", Tab: TabAppearance, Kind: KindInt, Default: "4",
			Min: 1, Max: 16, Step: 1, Description: "Spaces per tab character inside syntax-highlighted code blocks.", Keywords: "tab spaces code indent"},
		{Key: "ui.outer_hpad", Label: "Page outer padding", Tab: TabAppearance, Kind: KindInt, Default: "-1",
			Min: -1, Max: 24, Step: 1, Description: "Left/right page gutter cells. Auto keeps the centered canvas; explicit values use that gutter.", Keywords: "padding margin outer gutter hpad page"},
		{Key: "ui.max_content_width", Label: "Max content width", Tab: TabAppearance, Kind: KindInt, Default: "128",
			Min: 0, Max: 1000, Step: 8, Description: "Maximum centered content width (default 128). 0 = full width inside outer padding.", Keywords: "width canvas max content centered"},
		{Key: "ui.hover_preview", Label: "Media hover preview", Tab: TabAppearance, Kind: KindBool, Default: "false",
			Description: "Preview images when hovering [image:] badges, markdown images, or attachment chips. Enables mouse all-motion tracking.", Keywords: "hover media image picture preview mouse"},

		{Key: "ui.scroll_speed", Label: "Scroll speed", Tab: TabMouse, Kind: KindInt, Default: "50",
			Min: 1, Max: 100, Step: 5, Description: "Mouse-wheel and trackpad scroll speed multiplier (1–100, 50 = 1.0x).", Keywords: "speed mouse wheel scroll"},
		{Key: "ui.scroll_mode", Label: "Scroll input", Tab: TabMouse, Kind: KindEnum, Default: "auto",
			Options: []Option{
				{"auto", "Auto", "Use default wheel notches with the speed multiplier."},
				{"wheel", "Wheel", "Fixed lines per mouse wheel tick."},
				{"trackpad", "Trackpad", "Smooth single-line steps (unless Scroll lines is set)."},
			},
			Description: "Force wheel or trackpad scroll behavior when auto behaves unexpectedly.", Keywords: "wheel trackpad scroll input"},
		{Key: "ui.scroll_lines", Label: "Scroll lines", Tab: TabMouse, Kind: KindInt, Default: "0",
			Min: 0, Max: 10, Step: 1, Description: "Explicit lines per scroll tick (1–10). 0 lets the speed multiplier decide.", Keywords: "lines notch wheel scroll"},
		{Key: "ui.invert_scroll", Label: "Invert scroll", Tab: TabMouse, Kind: KindBool, Default: "false",
			Description: "Reverse vertical scroll direction (natural scrolling).", Keywords: "invert natural direction reverse mouse"},

		{Key: "keys.vim", Label: "Vim keys", Tab: TabEditor, Kind: KindEnum, Default: "off",
			Options: []Option{
				{"off", "Off", "Arrow keys navigate; typing letters focuses the prompt."},
				{"nav", "Navigation", "Vim keys like j/k and h/l in scrollback, dashboard, and pickers."},
				{"all", "All", "Navigation plus prompt editing: Esc for Normal mode, i to type."},
			},
			Description: "Where vim-style keys apply. Saved under [keys] vim.", Keywords: "vim keys mode normal insert nav"},
		{Key: "ui.multiline_default", Label: "Start in multiline", Tab: TabEditor, Kind: KindBool, Default: "false",
			Description: "Sessions start in multiline: Enter inserts a newline and Shift+Enter or Alt+Enter sends.", Keywords: "multiline newline input enter editor"},
		{Key: "ui.follow_up_behavior", Label: "Follow-up behavior", Tab: TabEditor, Kind: KindEnum, Default: "steer",
			Options: []Option{
				{"steer", "Steer", "Inject follow-ups mid-turn at the next safe step."},
				{"queue", "Queue", "Hold follow-ups until the current turn finishes."},
			},
			Description: "What plain Enter does with messages you send while a turn is running.", Keywords: "follow up queue steer behavior"},
		{Key: "ui.double_escape", Label: "Double Esc", Tab: TabEditor, Kind: KindEnum, Default: "none",
			Options: []Option{
				{"none", "None", "Keep the standard Esc unfocus/navigation ladder."},
				{"rewind", "Rewind", "Open the rewind list, as /rewind does."},
			},
			Description: "What pressing Esc twice on an idle, empty prompt opens.", Keywords: "escape double rewind"},
		{Key: "ui.single_ctrl_c_quit", Label: "Single Ctrl+C quit", Tab: TabEditor, Kind: KindBool, Default: "false",
			Description: "One Ctrl+C quits when there is no draft, modal, or running turn to drop. Default asks twice.", Keywords: "ctrl+c quit exit single"},
		{Key: "ui.default_selected_permission", Label: "Default selected permission", Tab: TabEditor, Kind: KindEnum, Default: "allow_once",
			Options: []Option{
				{"allow_once", "Allow once", "Preselect Allow once on permission prompts."},
				{"reject", "Reject", "Preselect Reject so Enter never approves by accident."},
				{"allow_command_always", "Always allow", "Preselect Allow always for this command."},
			},
			Description: "Which row is preselected when a permission prompt opens.", Keywords: "permission approval default preselect"},
	}
	for i := range rows {
		r := &rows[i]
		cur := valOr(v, r.Key, r.Default)
		r.Value = cur
		if r.Kind == KindEnum && optionIndex(r.Options, cur) < 0 {
			r.Options = append([]Option{{cur, cur, ""}}, r.Options...)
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

// OptionLabel returns the short display label for the current value of r.
func (r *Row) OptionLabel() string {
	for _, o := range r.Options {
		if o.Value == r.Value {
			return o.Label
		}
	}
	return r.Value
}

// Visible returns row indices visible under the filter, in schema order across
// sections so sections render inline in one continuous list.
func (s *State) Visible() []int {
	var out []int
	q := strings.ToLower(strings.TrimSpace(s.Filter))
	for i := range s.Rows {
		if q != "" && !rowMatches(&s.Rows[i], q) {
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
		if r != nil && len(r.Options) > 0 {
			n := len(r.Options)
			s.ChoiceIndex = (s.ChoiceIndex + delta + n) % n
		}
		return
	}
	if s.EditInt {
		return
	}
	vis := s.Visible()
	n := len(vis)
	if n == 0 {
		s.Selected = 0
		return
	}
	s.Selected = min(max(s.Selected+delta, 0), n-1)
	s.Tab = s.Rows[vis[s.Selected]].Tab
}

// JumpEdge moves selection to first (top=true) or last (top=false) visible row.
func (s *State) JumpEdge(top bool) {
	vis := s.Visible()
	if len(vis) == 0 {
		s.Selected = 0
		return
	}
	if top {
		s.Selected = 0
	} else {
		s.Selected = len(vis) - 1
	}
	s.Tab = s.Rows[vis[s.Selected]].Tab
}

// SwitchTab (Tab key) jumps selection to the first setting of the next section
// in the continuous list and clears any active search filter.
func (s *State) SwitchTab(delta int) {
	s.Choosing = false
	s.EditInt = false
	curSection := s.Tab
	if r := s.SelectedRow(); r != nil && strings.TrimSpace(s.Filter) == "" {
		curSection = r.Tab
	}
	nextSection := (curSection + delta + len(Categories)) % len(Categories)
	s.Tab = nextSection
	s.Filtering = false
	s.Filter = ""
	vis := s.Visible()
	for i, idx := range vis {
		if s.Rows[idx].Tab == nextSection {
			s.Selected = i
			return
		}
	}
	s.Selected = 0
}

// ResetTransient closes chooser/editor without applying changes.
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

// TypeFilter appends printable filter text while search input is active.
func (s *State) TypeFilter(text string) {
	s.Choosing = false
	s.EditInt = false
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
		s.Selected = 0
	}
}

// CycleStep returns the new value when Left/Right or Space steps a row.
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
		if r.Key == "ui.max_content_width" {
			if dir < 0 && next < 40 {
				next = 0
			} else if dir > 0 && cur == 0 {
				next = 128
			} else if next > 0 {
				next = min(max(next, 40), r.Max)
			}
		} else if r.Key == "ui.max_thoughts_width" {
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

// Activate handles Space on a row: Bool toggles immediately; Enum and Int cycle
// one step forward so Space acts like Grok's "Space toggle" shortcut.
func (s *State) Activate() *Action {
	if s.Choosing || s.EditInt {
		return nil
	}
	r := s.SelectedRow()
	if r == nil {
		return nil
	}
	if r.Kind == KindBool {
		next := "true"
		if r.Value == "true" {
			next = "false"
		}
		r.Value = next
		return &Action{Key: r.Key, Value: next == "true"}
	}
	next, ok := s.CycleStep(r, 1)
	if !ok {
		return nil
	}
	return actionFromString(r, next)
}

// Edit handles Enter or → on a row: Enum opens the chooser detail view, Int opens
// numeric edit, Bool toggles.
func (s *State) Edit() *Action {
	if s.Choosing || s.EditInt {
		return nil
	}
	r := s.SelectedRow()
	if r == nil {
		return nil
	}
	switch r.Kind {
	case KindBool:
		return s.Activate()
	case KindEnum:
		s.Choosing = true
		s.ChoiceIndex = max(optionIndex(r.Options, r.Value), 0)
	case KindInt:
		s.EditInt = true
		s.EditBuf = r.Value
	}
	return nil
}

func actionFromString(r *Row, next string) *Action {
	switch r.Kind {
	case KindBool:
		return &Action{Key: r.Key, Value: next == "true"}
	case KindInt:
		n, err := strconv.Atoi(next)
		if err != nil {
			return nil
		}
		return &Action{Key: r.Key, Value: int64(n)}
	default:
		return &Action{Key: r.Key, Value: next}
	}
}

// CommitChoice applies the highlighted chooser option (Enum detail view).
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
