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
		{Keys: "n", Label: "new"},
		{Keys: "/", Label: "search"},
		{Keys: "Tab", Label: "peek"},
		{Keys: "?", Label: "help", Pinned: true},
	}
}

// DashboardSearchHints are shown while dashboard roster search is active.
func DashboardSearchHints() []Hint {
	return []Hint{
		{Keys: "Enter", Label: "open", Pinned: true},
		{Keys: "Esc", Label: "clear", Pinned: true},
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

// PermissionHints are shown while the permission modal is open.
func PermissionHints() []Hint {
	return []Hint{
		{Keys: "↑/↓", Label: "select"},
		{Keys: "Enter", Label: "allow", Pinned: true},
		{Keys: "Esc", Label: "reject", Pinned: true},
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
