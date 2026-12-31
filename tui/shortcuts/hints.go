package shortcuts

// SessionHints returns the contextual hints for the session view. The hints
// follow the Grok Build shortcuts bar contract: focus and turn state decide
// which actions are surfaced, and pinned hints survive compact truncation.
func SessionHints(promptFocused, working, child, vim bool) []Hint {
	if child {
		return []Hint{
			{Keys: "Esc", Label: "parent", Pinned: true},
			{Keys: "Ctrl+X", Label: "cancel"},
		}
	}
	if promptFocused {
		if working {
			return []Hint{
				{Keys: "Enter", Label: "steer"},
				{Keys: "Ctrl+J", Label: "follow-up"},
				{Keys: "Ctrl+X", Label: "interrupt", Pinned: true},
				{Keys: "Tab", Label: "scrollback"},
			}
		}
		out := []Hint{
			{Keys: "Enter", Label: "send", Pinned: true},
			{Keys: "Alt+Enter", Label: "newline"},
		}
		if vim {
			out = append(out, Hint{Keys: "Esc", Label: "normal"})
		}
		return append(out,
			Hint{Keys: "Tab", Label: "scrollback"},
			Hint{Keys: "/", Label: "commands"},
			Hint{Keys: "?", Label: "help", Pinned: true},
		)
	}
	scrollKeys := "↑/↓"
	if vim {
		scrollKeys = "j/k"
	}
	return []Hint{
		{Keys: scrollKeys, Label: "scroll"},
		{Keys: "Shift+↑/↓", Label: "turn"},
		{Keys: "Space", Label: "type"},
		{Keys: "Tab", Label: "prompt"}, // 0850: Tab toggles focus; Enter expands tool cards.
		{Keys: "Esc", Label: "dashboard", Pinned: true},
		{Keys: "?", Label: "help"},
	}
}

// DashboardHints returns the dashboard footer hints, preserving the existing
// `↑/↓ select · Enter open · n new · / search · Tab peek · ? help` wording.
func DashboardHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: " select", Pinned: true},
		{Keys: "Enter", Label: " open"},
		{Keys: "n", Label: " new"},
		{Keys: "/", Label: " search"},
		{Keys: "Tab", Label: " peek"},
		{Keys: "?", Label: " help", Pinned: true},
	}
}

// HelpHints are shown while the keybindings cheat sheet is open.
func HelpHints() []Hint {
	return []Hint{
		{Keys: "type", Label: "filter", Pinned: true},
		{Keys: "Esc", Label: "close", Pinned: true},
		{Keys: "?", Label: "close"},
	}
}

// PickerHints are shown while a picker or confirmation modal is open.
func PickerHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "Enter", Label: "apply"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// PaletteHints are shown while the / or @ completion palette is open.
func PaletteHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "Tab", Label: "complete"},
		{Keys: "Enter", Label: "run/apply"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}
