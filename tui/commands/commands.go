// Package commands implements the TUI slash-command palette and the @ file
// completion (issue 0829). Slash input is only ever resolved to a typed
// core.control op or a closed-set local UI action; it is never forwarded to the
// model as prompt text.
package commands

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/sahilm/fuzzy"
)

// Closed set of local UI actions.
const (
	UIKindNewSession    = "new_session"
	UIKindOpenDashboard = "open_dashboard"
	UIKindToggleVim     = "toggle_vim"
	UIKindClearView     = "clear_view"
	UIKindOpenRewind    = "open_rewind"
	UIKindOpenResume    = "open_resume"
	UIKindQuitUI        = "quit_ui"
	UIKindForkSession   = "fork_session"
	UIKindDeleteSession = "delete_session"
	UIKindToggleCompact = "toggle_compact"
	UIKindSetDensity    = "set_density"
	UIKindSetTheme      = "set_theme"
	UIKindOpenSettings  = "open_settings"
	UIKindAttachImage   = "attach_image"
)

var uiKinds = map[string]bool{
	UIKindNewSession: true, UIKindOpenDashboard: true, UIKindToggleVim: true,
	UIKindClearView: true, UIKindOpenRewind: true,
	UIKindOpenResume: true, UIKindQuitUI: true, UIKindForkSession: true,
	UIKindDeleteSession: true, UIKindToggleCompact: true,
	UIKindSetDensity: true, UIKindSetTheme: true, UIKindOpenSettings: true,
	UIKindAttachImage: true,
}

// UIKindValid reports whether kind is in the closed local-action set.
func UIKindValid(kind string) bool { return uiKinds[kind] }

// CommandAction is either an op call or a local UI action.
type CommandAction struct {
	OpID   string // non-empty: core.control op id
	UIKind string // otherwise: closed-set local UI action
	ArgKey string // JSON field receiving the command's argument text
}

// CommandSpec is one palette entry.
type CommandSpec struct {
	Name        string
	Aliases     []string
	Description string
	ArgHint     string
	Action      CommandAction
	Source      string
	Category    string
}

// Builtin returns the built-in command table. Every OpID must exist in the
// core.control catalogue (validated by TestBuiltinCommandsMapOnlyToExistingControlOps).
func Builtin() []CommandSpec {
	return []CommandSpec{
		{Name: "compact", Aliases: []string{"c"}, Description: "Compact the context now", ArgHint: "[hint]",
			Action: CommandAction{OpID: "context.compact", ArgKey: "hint"}, Source: "builtin", Category: "context"},
		{Name: "status", Aliases: []string{"st"}, Description: "Show context/token status",
			Action: CommandAction{OpID: "context.status"}, Source: "builtin", Category: "context"},
		{Name: "resume", Description: "Pick a previous session (Ctrl+R)",
			Action: CommandAction{UIKind: UIKindOpenResume}, Source: "builtin", Category: "session"},
		{Name: "quit", Aliases: []string{"exit"}, Description: "Quit the TUI",
			Action: CommandAction{UIKind: UIKindQuitUI}, Source: "builtin", Category: "session"},
		{Name: "model", Aliases: []string{"m"}, Description: "Choose the session model",
			Action: CommandAction{OpID: "model.set", ArgKey: "model"}, Source: "builtin", Category: "model"},
		{Name: "effort", Description: "Choose reasoning effort",
			Action: CommandAction{OpID: "effort.set", ArgKey: "effort"}, Source: "builtin", Category: "model"},
		{Name: "plan", Aliases: []string{"p"}, Description: "Enter plan mode", ArgHint: "<goal>",
			Action: CommandAction{OpID: "plan.enter", ArgKey: "goal"}, Source: "builtin", Category: "plan"},
		{Name: "plan-view", Description: "Show the current plan",
			Action: CommandAction{OpID: "plan.view"}, Source: "builtin", Category: "plan"},
		{Name: "usage", Aliases: []string{"u"}, Description: "Show token usage",
			Action: CommandAction{OpID: "usage.get"}, Source: "builtin", Category: "accounting"},
		{Name: "cost", Description: "Show cost accounting",
			Action: CommandAction{OpID: "cost.get"}, Source: "builtin", Category: "accounting"},
		{Name: "doctor", Aliases: []string{"doc"}, Description: "Run diagnostics",
			Action: CommandAction{OpID: "doctor.run"}, Source: "builtin", Category: "diagnostics"},
		{Name: "skills", Aliases: []string{"sk"}, Description: "List available skills",
			Action: CommandAction{OpID: "skill.list"}, Source: "builtin", Category: "extensions"},
		{Name: "mcp", Aliases: []string{"mc"}, Description: "List MCP servers/tools",
			Action: CommandAction{OpID: "mcp.list"}, Source: "builtin", Category: "extensions"},
		{Name: "hooks", Aliases: []string{"hk"}, Description: "List configured hooks",
			Action: CommandAction{OpID: "hooks.list"}, Source: "builtin", Category: "extensions"},
		{Name: "rename", Aliases: []string{"title"}, Description: "Rename the current session", ArgHint: "<title>",
			Action: CommandAction{OpID: "session.rename", ArgKey: "title"}, Source: "builtin", Category: "session"},
		{Name: "new", Aliases: []string{"n"}, Description: "Start a new session",
			Action: CommandAction{UIKind: UIKindNewSession}, Source: "builtin", Category: "session"},
		{Name: "fork", Aliases: []string{"clone"}, Description: "Fork the current session",
			Action: CommandAction{UIKind: UIKindForkSession}, Source: "builtin", Category: "session"},
		{Name: "delete", Description: "Delete the current session",
			Action: CommandAction{UIKind: UIKindDeleteSession}, Source: "builtin", Category: "session"},
		{Name: "dashboard", Aliases: []string{"dash", "sessions", "home", "welcome"}, Description: "Open the agent dashboard",
			Action: CommandAction{UIKind: UIKindOpenDashboard}, Source: "builtin", Category: "view"},
		{Name: "vim-mode", Aliases: []string{"vim"}, Description: "Set Vim keys (off, nav, all)",
			ArgHint: "[off|nav|all]", Action: CommandAction{UIKind: UIKindToggleVim}, Source: "builtin", Category: "view"},
		{Name: "compact-mode", Description: "Toggle denser transcript spacing",
			Action: CommandAction{UIKind: UIKindToggleCompact}, Source: "builtin", Category: "view"},
		{Name: "density", Description: "Set tool call density (detailed, compact-*, or cycle)",
			ArgHint: "[level]", Action: CommandAction{UIKind: UIKindSetDensity}, Source: "builtin", Category: "view"},
		{Name: "theme", Aliases: []string{"t"}, Description: "Switch theme (terminal, dark, light, mono, auto)",
			ArgHint: "[name]", Action: CommandAction{UIKind: UIKindSetTheme}, Source: "builtin", Category: "view"},
		{Name: "settings", Aliases: []string{"config", "preferences", "prefs"}, Description: "Open interactive settings",
			ArgHint: "[filter]", Action: CommandAction{UIKind: UIKindOpenSettings}, Source: "builtin", Category: "view"},
		{Name: "attach", Aliases: []string{"img"}, Description: "Attach an image file (or Alt+V paste image; Backspace removes)",
			ArgHint: "<path>", Action: CommandAction{UIKind: UIKindAttachImage}, Source: "builtin", Category: "input"},
		{Name: "rewind", Aliases: []string{"rw", "undo"}, Description: "Open rewind checkpoints",
			Action: CommandAction{UIKind: UIKindOpenRewind}, Source: "builtin", Category: "recovery"},
		{Name: "clear", Description: "Clear the current view",
			Action: CommandAction{UIKind: UIKindClearView}, Source: "builtin", Category: "view"},
	}
}

// SlashResolution is the outcome of parsing one input line.
type SlashResolution struct {
	Handled     bool
	Command     string
	OpID        string
	OpArgs      json.RawMessage
	UIAction    string
	Unavailable bool // op exists in the table but the server did not declare it
}

// lookup finds a command by exact name or alias.
func lookup(name string, cmds []CommandSpec) (CommandSpec, bool) {
	for _, c := range cmds {
		if strings.EqualFold(c.Name, name) {
			return c, true
		}
		for _, a := range c.Aliases {
			if strings.EqualFold(a, name) {
				return c, true
			}
		}
	}
	return CommandSpec{}, false
}

// ResolveSlashInput maps a raw input line to an op call or a UI action.
// availableOps may be nil (no gating); when non-nil, an op missing from the
// server catalogue is reported as Unavailable instead of being sent.
func ResolveSlashInput(raw string, cmds []CommandSpec, availableOps map[string]bool) SlashResolution {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "/") || s == "/" {
		return SlashResolution{}
	}
	rest := s[1:]
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return SlashResolution{}
	}
	name := fields[0]
	if strings.Contains(name, "/") {
		return SlashResolution{} // looks like a path (/usr/local/bin)
	}
	argText := strings.TrimSpace(strings.TrimPrefix(rest, name))
	spec, ok := lookup(name, cmds)
	if !ok {
		return SlashResolution{}
	}
	res := SlashResolution{Handled: true, Command: spec.Name}
	if spec.Action.OpID != "" {
		res.OpID = spec.Action.OpID
		if availableOps != nil && !availableOps[spec.Action.OpID] {
			res.Unavailable = true
			return res
		}
		args := map[string]string{}
		if spec.Action.ArgKey != "" && argText != "" {
			args[spec.Action.ArgKey] = argText
		}
		b, _ := json.Marshal(args)
		res.OpArgs = b
		return res
	}
	res.UIAction = spec.Action.UIKind
	return res
}

// UnknownSlash reports whether raw is a slash command token that is neither a
// known command nor a filesystem path (0876). Paths such as /usr/bin/env stay
// unhandled so they can still be sent as prompt text.
func UnknownSlash(raw string, cmds []CommandSpec) bool {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "/") || s == "/" {
		return false
	}
	fields := strings.Fields(s[1:])
	if len(fields) == 0 || strings.Contains(fields[0], "/") {
		return false
	}
	return !ResolveSlashInput(raw, cmds, nil).Handled
}

// VisibleCommands ranks commands for a fuzzy query. An empty query returns the
// table in order (bounded by limit when positive).
func VisibleCommands(query string, cmds []CommandSpec, limit int) []CommandSpec {
	q := strings.TrimSpace(query)
	if q == "" {
		out := append([]CommandSpec(nil), cmds...)
		if limit > 0 && len(out) > limit {
			out = out[:limit]
		}
		return out
	}
	type scored struct {
		spec  CommandSpec
		score int
	}
	var out []scored
	for _, c := range cmds {
		best := -1
		cands := append([]string{c.Name}, c.Aliases...)
		for _, cand := range cands {
			if m := fuzzy.Find(q, []string{cand}); len(m) > 0 && m[0].Score > best {
				best = m[0].Score
			}
		}
		if best >= 0 {
			out = append(out, scored{spec: c, score: best})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].spec.Name < out[j].spec.Name
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	res := make([]CommandSpec, len(out))
	for i := range out {
		res[i] = out[i].spec
	}
	return res
}
