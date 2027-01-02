package shortcuts

// SessionHints returns the contextual hints for the session view. Focus and
// turn state decide which actions are surfaced; pinned hints survive compact
// truncation.
func SessionHints(promptFocused, working, child, vim bool) []Hint {
	if child {
		return []Hint{
			{Keys: "Esc", Label: "parent", Pinned: true},
			{Keys: "^X", Label: "cancel"},
		}
	}
	if promptFocused {
		if working {
			return []Hint{
				{Keys: "Enter", Label: "steer"},
				{Keys: "^J", Label: "queue"},
				{Keys: "^X", Label: "stop", Pinned: true},
			}
		}
		out := []Hint{
			{Keys: "Enter", Label: "send", Pinned: true},
			{Keys: "/", Label: "cmds"},
		}
		if vim {
			out = append(out, Hint{Keys: "Esc", Label: "normal"})
		}
		return append(out, Hint{Keys: "?", Label: "help", Pinned: true})
	}
	scrollKeys := "↑/↓"
	if vim {
		scrollKeys = "j/k"
	}
	return []Hint{
		{Keys: scrollKeys, Label: "scroll"},
		{Keys: "Tab", Label: "prompt"},
		{Keys: "Esc", Label: "home", Pinned: true},
		{Keys: "?", Label: "help"},
	}
}

// DashboardHints returns the dashboard footer hints.
func DashboardHints() []Hint {
	return []Hint{
		{Keys: "Enter", Label: "open"},
		{Keys: "Ctrl+/", Label: "search"},
		{Keys: "Ctrl+R", Label: "rename"},
		{Keys: "Ctrl+X", Label: "archive"},
		{Keys: "?", Label: "help", Pinned: true},
	}
}

// DashboardSearchHints are shown while dashboard roster search is active.
func DashboardSearchHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "move"},
		{Keys: "Enter", Label: "keep filter", Pinned: true},
		{Keys: "Esc", Label: "clear", Pinned: true},
	}
}

// ResumePickerHints mirrors Grok Build's Resume session modal footer.
func ResumePickerHints(searching, deleting bool) []Hint {
	if deleting {
		return []Hint{
			{Keys: "y", Label: "confirm delete", Pinned: true},
			{Keys: "Esc", Label: "cancel", Pinned: true},
		}
	}
	if searching {
		return []Hint{
			{Keys: "type", Label: "filter", Pinned: true},
			{Keys: "↑/↓", Label: "nav"},
			{Keys: "Enter", Label: "open", Pinned: true},
			{Keys: "Esc", Label: "clear search", Pinned: true},
		}
	}
	return []Hint{
		{Keys: "↑/↓", Label: "nav"},
		{Keys: "/", Label: "search"},
		{Keys: "d", Label: "delete"},
		{Keys: "Enter", Label: "resume", Pinned: true},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// HelpHints are shown while the keybindings cheat sheet is open.
func HelpHints() []Hint {
	return []Hint{
		{Keys: "type", Label: "filter", Pinned: true},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// PickerHints are shown while the model/effort/resume picker is open.
func PickerHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select", Pinned: true},
		{Keys: "type", Label: "filter"},
		{Keys: "Enter", Label: "apply", Pinned: true},
		{Keys: "Esc", Label: "cancel", Pinned: true},
	}
}

// PermissionHints are shown while the permission modal is open.
func PermissionHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "1-9", Label: "quick"},
		{Keys: "Enter", Label: "allow", Pinned: true},
		{Keys: "Esc", Label: "reject", Pinned: true},
	}
}

// AskHints are shown while the ask_user modal is open.
func AskHints() []Hint {
	return []Hint{
		{Keys: "1-9", Label: "select"},
		{Keys: "Enter", Label: "confirm", Pinned: true},
		{Keys: "Esc", Label: "cancel", Pinned: true},
	}
}

// PlanHints are shown while the plan review modal is open.
func PlanHints() []Hint {
	return []Hint{
		{Keys: "Tab", Label: "focus"},
		{Keys: "Enter", Label: "confirm", Pinned: true},
		{Keys: "Esc", Label: "back", Pinned: true},
	}
}

// RewindPickerHints are shown on the rewind checkpoint list.
func RewindPickerHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "Enter", Label: "confirm", Pinned: true},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// RewindConfirmHints are shown on the rewind scope/force step.
func RewindConfirmHints() []Hint {
	return []Hint{
		{Keys: "S", Label: "scope"},
		{Keys: "F", Label: "force"},
		{Keys: "Enter", Label: "run", Pinned: true},
		{Keys: "Esc", Label: "back", Pinned: true},
	}
}

// RewindResultHints are shown after a rewind attempt.
func RewindResultHints(canUndo bool) []Hint {
	out := []Hint{{Keys: "Esc", Label: "back", Pinned: true}}
	if canUndo {
		out = append([]Hint{{Keys: "U", Label: "undo"}}, out...)
	}
	return out
}

// HistoryHints are shown while the prompt history panel is open.
func HistoryHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "Enter", Label: "keep", Pinned: true},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// CloseHints are shown while a read-only pane is open.
func CloseHints() []Hint {
	return []Hint{
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// SearchHints are shown while in-session transcript search is active.
func SearchHints() []Hint {
	return []Hint{
		{Keys: "Enter", Label: "next", Pinned: true},
		{Keys: "Shift+Enter", Label: "prev"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// BlockViewerHints are shown while the fullscreen block viewer is open.
func BlockViewerHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "scroll"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// PaletteHints are shown while the / or @ completion palette is open.
func PaletteHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "Tab", Label: "complete"},
		{Keys: "Enter", Label: "run"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}
