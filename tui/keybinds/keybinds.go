// Package keybinds parses Grok-compatible keybindings.toml files and resolves
// key chords for wf's supported rebindable actions.
package keybinds

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/pelletier/go-toml/v2"
)

// Supported tables (subset of Grok's table names covering wf actions).
const (
	TableAlways            = "always"
	TableAgentScreen       = "agent_screen"
	TableScrollbackFocused = "scrollback_focused"
	TableDashboardFocused  = "dashboard_focused"
)

// Actions lists every rebindable action per table (all backed by real wf features).
var Actions = map[string][]string{
	TableAlways: {
		"open_dashboard",
	},
	TableAgentScreen: {
		"model_picker", "copy_last_reply", "toggle_expand_all", "expand_all_thinking",
		"open_block_viewer", "toggle_raw", "toggle_queue", "toggle_tasks", "open_rewind",
		"open_help", "open_settings",
	},
	TableScrollbackFocused: {
		"goto_top", "goto_bottom", "half_page_up", "half_page_down", "scroll_up", "scroll_down",
		"next_turn", "prev_turn", "toggle_fold", "collapse", "expand",
	},
	TableDashboardFocused: {
		"dashboard_toggle_pin", "dashboard_toggle_grouping", "dashboard_shortcuts_help",
		"dashboard_stop",
	},
}

// Bindings holds validated custom bindings. Lookup via Match or Unbound.
type Bindings struct {
	byTable  map[string]map[string]string // table -> canonical combo -> action
	unbound  map[string]map[string]bool   // table -> action -> explicitly unbound
	replaced map[string]map[string]bool   // table -> action -> present in file (replaces defaults)
}

// Load reads a keybindings.toml file. A missing file returns empty bindings.
func Load(path string) (*Bindings, error) {
	b := &Bindings{
		byTable:  map[string]map[string]string{},
		unbound:  map[string]map[string]bool{},
		replaced: map[string]map[string]bool{},
	}
	if strings.TrimSpace(path) == "" {
		return b, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return b, nil
		}
		return nil, fmt.Errorf("WF0846: read keybindings %s: %w", path, err)
	}
	var doc map[string]map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("WF0846: keybindings %s: %w", path, err)
	}
	for table, entries := range doc {
		allowed, ok := Actions[table]
		if !ok {
			return nil, fmt.Errorf("WF0846: unknown keybindings table [%s]", table)
		}
		b.byTable[table] = map[string]string{}
		b.unbound[table] = map[string]bool{}
		b.replaced[table] = map[string]bool{}
		used := map[string]string{} // combo -> action in same table
		actions := make([]string, 0, len(entries))
		for act := range entries {
			actions = append(actions, act)
		}
		slices.Sort(actions) // deterministic first-error reporting
		for _, act := range actions {
			if !slices.Contains(allowed, act) {
				return nil, fmt.Errorf("WF0846: action %s.%s cannot be rebound", table, act)
			}
			keys, err := parseKeyList(entries[act])
			if err != nil {
				return nil, fmt.Errorf("WF0846: %s.%s: %w", table, act, err)
			}
			b.replaced[table][act] = true
			if len(keys) == 0 {
				b.unbound[table][act] = true
				continue
			}
			for _, k := range keys {
				if err := checkTableKey(table, k); err != nil {
					return nil, fmt.Errorf("WF0846: %s.%s: %w", table, act, err)
				}
				if prev, dup := used[k]; dup {
					return nil, fmt.Errorf("WF0846: key %q bound to both %s.%s and %s.%s", k, table, prev, table, act)
				}
				used[k] = act
				b.byTable[table][k] = act
			}
		}
	}
	return b, nil
}

func parseKeyList(v any) ([]string, error) {
	switch val := v.(type) {
	case string:
		c, err := NormalizeCombo(val)
		if err != nil {
			return nil, err
		}
		return []string{c}, nil
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("key list entries must be strings")
			}
			c, err := NormalizeCombo(s)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, nil
	default:
		return nil, errors.New("value must be a key string or an array of key strings")
	}
}

func checkTableKey(table, combo string) error {
	if combo == "" {
		return errors.New("empty key")
	}
	if table == TableAlways || table == TableAgentScreen {
		// Never allow a bare printable character to hijack prompt typing.
		base, _ := comboBase(combo)
		if len([]rune(base)) == 1 && !strings.Contains(combo, "+") {
			return errors.New("bare character keys require Ctrl, Alt, or Super in this table")
		}
	}
	return nil
}

func comboBase(combo string) (string, bool) {
	if i := strings.LastIndexByte(combo, '+'); i >= 0 {
		return combo[i+1:], true
	}
	return combo, false
}

var keyAliases = map[string]string{
	"return": "enter", "escape": "esc", "esc": "esc", "enter": "enter",
	"space": "space", "tab": "tab", "backspace": "backspace", "delete": "delete", "del": "delete",
	"insert": "insert", "ins": "insert", "up": "up", "down": "down", "left": "left", "right": "right",
	"home": "home", "end": "end", "pageup": "pageup", "pgup": "pageup", "pagedown": "pgdown", "pgdn": "pgdown",
}

// NormalizeCombo converts e.g. "Ctrl+Shift+R" or "PageUp" to canonical form.
func NormalizeCombo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty key string")
	}
	parts := strings.Split(s, "+")
	ctrl, alt, shift, super := false, false, false, false
	for _, mod := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(mod)) {
		case "ctrl", "control":
			ctrl = true
		case "alt", "option", "opt":
			alt = true
		case "shift":
			shift = true
		case "super", "cmd", "command", "meta":
			super = true
		default:
			return "", fmt.Errorf("unknown modifier %q in %q", mod, raw)
		}
	}
	last := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
	if last == " " {
		last = "space"
	}
	key := last
	if alias, ok := keyAliases[last]; ok {
		key = alias
	} else if strings.HasPrefix(last, "f") {
		if n, err := strconv.Atoi(last[1:]); err == nil && n >= 1 && n <= 35 {
			key = fmt.Sprintf("f%d", n)
		} else if len([]rune(last)) != 1 {
			return "", fmt.Errorf("unsupported key %q in %q", last, raw)
		}
	} else if len([]rune(last)) != 1 {
		return "", fmt.Errorf("unsupported key %q in %q", last, raw)
	}
	var sb strings.Builder
	if ctrl {
		sb.WriteString("ctrl+")
	}
	if alt {
		sb.WriteString("alt+")
	}
	if shift {
		sb.WriteString("shift+")
	}
	if super {
		sb.WriteString("super+")
	}
	sb.WriteString(key)
	return sb.String(), nil
}

// ComboFromKey converts a Bubble Tea key press into canonical combo form.
func ComboFromKey(k tea.KeyPressMsg) string {
	ctrl := k.Mod&tea.ModCtrl != 0
	alt := k.Mod&tea.ModAlt != 0
	shift := k.Mod&tea.ModShift != 0
	super := k.Mod&tea.ModSuper != 0 || k.Mod&tea.ModMeta != 0
	var key string
	switch k.Code {
	case tea.KeyEnter:
		key = "enter"
	case tea.KeyEscape:
		key = "esc"
	case tea.KeyTab:
		key = "tab"
	case tea.KeyBackspace:
		key = "backspace"
	case tea.KeySpace:
		key = "space"
	case tea.KeyDelete:
		key = "delete"
	case tea.KeyInsert:
		key = "insert"
	case tea.KeyUp:
		key = "up"
	case tea.KeyDown:
		key = "down"
	case tea.KeyLeft:
		key = "left"
	case tea.KeyRight:
		key = "right"
	case tea.KeyHome:
		key = "home"
	case tea.KeyEnd:
		key = "end"
	case tea.KeyPgUp:
		key = "pageup"
	case tea.KeyPgDown:
		key = "pagedown"
	default:
		if k.Code >= tea.KeyF1 && k.Code <= tea.KeyF35 {
			key = fmt.Sprintf("f%d", int(k.Code-tea.KeyF1)+1)
		} else if k.Text != "" {
			r := []rune(strings.ToLower(k.Text))[0]
			key = string(r)
		} else if k.Code != 0 {
			key = strings.ToLower(string(k.Code))
		}
	}
	if key == "" {
		return strings.ToLower(k.String())
	}
	var sb strings.Builder
	if ctrl {
		sb.WriteString("ctrl+")
	}
	if alt {
		sb.WriteString("alt+")
	}
	if shift {
		sb.WriteString("shift+")
	}
	if super {
		sb.WriteString("super+")
	}
	sb.WriteString(key)
	return sb.String()
}

// Match returns the custom action bound to k in table, respecting the rule that
// plain letter bindings in scrollback/dashboard require vim navigation mode.
func (b *Bindings) Match(table string, k tea.KeyPressMsg, vimMode bool) (string, bool) {
	if b == nil {
		return "", false
	}
	combo := ComboFromKey(k)
	if (table == TableScrollbackFocused || table == TableDashboardFocused) && !vimMode {
		base, _ := comboBase(combo)
		if !strings.Contains(combo, "+") && len([]rune(base)) == 1 {
			return "", false
		}
	}
	act, ok := b.byTable[table][combo]
	return act, ok
}

// ReplacesDefault reports whether action appears in the file; per Grok's rules
// an entry replaces all of that action's default keys (including `= []`).
func (b *Bindings) ReplacesDefault(table, action string) bool {
	if b == nil || b.replaced[table] == nil {
		return false
	}
	return b.replaced[table][action]
}

// Unbound reports whether action was explicitly disabled with `= []`.
func (b *Bindings) Unbound(table, action string) bool {
	if b == nil || b.unbound[table] == nil {
		return false
	}
	return b.unbound[table][action]
}

// CloneTables returns a deep copy of all bindings (for tests/diagnostics).
func (b *Bindings) CloneTables() map[string]map[string]string {
	out := make(map[string]map[string]string, len(b.byTable))
	for t, m := range b.byTable {
		out[t] = maps.Clone(m)
	}
	return out
}
