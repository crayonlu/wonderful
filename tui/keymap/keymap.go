// Package keymap resolves abstract key strokes into UI actions per context and
// editing mode (issue 0828): Simple vs Vim, modal/autocomplete/dashboard/
// prompt/scrollback.
package keymap

// KeyContext is where a key stroke is delivered.
type KeyContext int

const (
	CtxModal KeyContext = iota
	CtxAutocomplete
	CtxDashboard
	CtxPrompt
	CtxScrollback
)

// KeyAction is the resolved UI action.
type KeyAction int

const (
	ActNone KeyAction = iota
	ActMoveUp
	ActMoveDown
	ActJumpPrevTurn
	ActJumpNextTurn
	ActFold
	ActExpand
	ActTop
	ActBottom
	ActFocusPrompt
	ActFocusScrollback
	ActFocusPromptAndInsert
	ActInsertRune
	ActSubmit
	ActNewline
	ActClearLine
	ActCancel
	ActQuit
	ActRedraw
	ActTab
	ActPageUp
	ActPageDown
	ActHalfPageUp
	ActHalfPageDown
)

// KeyStroke is one abstract key press.
type KeyStroke struct {
	Key      string // "up", "down", "enter", "tab", "esc", "space", "home", "end", "pageup", "pagedown", or a single rune in Key
	Rune     rune
	ModCtrl  bool
	ModShift bool
	ModAlt   bool
}

// ResolveKey maps a stroke to an action. Global keys (Ctrl+C, Ctrl+L, Esc,
// PageUp/PageDown) work in every context; context-specific rules apply on top.
func ResolveKey(ks KeyStroke, ctx KeyContext, vimMode bool) KeyAction {
	// Global keys first.
	if ks.ModCtrl {
		switch ks.Key {
		case "c":
			return ActQuit
		case "l":
			return ActRedraw
		}
	}
	switch ks.Key {
	case "esc":
		return ActCancel
	case "pageup":
		return ActPageUp
	case "pagedown":
		return ActPageDown
	}

	switch ctx {
	case CtxModal:
		switch ks.Key {
		case "up":
			return ActMoveUp
		case "down":
			return ActMoveDown
		case "enter":
			return ActSubmit
		case "tab":
			return ActTab
		}
		if ks.Rune != 0 {
			return ActInsertRune
		}
		return ActNone
	case CtxAutocomplete:
		switch ks.Key {
		case "up":
			return ActMoveUp
		case "down":
			return ActMoveDown
		case "enter":
			return ActSubmit
		case "tab":
			return ActTab
		}
		return ActNone
	case CtxDashboard:
		switch ks.Key {
		case "up":
			return ActMoveUp
		case "down":
			return ActMoveDown
		case "enter":
			return ActSubmit
		case "tab":
			return ActTab
		}
		return ActNone
	case CtxPrompt:
		switch ks.Key {
		case "enter":
			if ks.ModShift || ks.ModAlt {
				return ActNewline
			}
			return ActSubmit
		case "up", "down":
			return ActNone
		case "tab":
			return ActFocusScrollback
		}
		if ks.ModCtrl && ks.Key == "u" {
			return ActClearLine
		}
		if ks.Rune != 0 {
			return ActInsertRune
		}
		return ActNone
	case CtxScrollback:
		if ks.ModCtrl {
			switch ks.Key {
			case "u":
				return ActHalfPageUp
			case "d":
				return ActHalfPageDown
			}
		}
		switch ks.Key {
		case "up":
			if ks.ModShift {
				return ActJumpPrevTurn
			}
			return ActMoveUp
		case "down":
			if ks.ModShift {
				return ActJumpNextTurn
			}
			return ActMoveDown
		case "home":
			return ActTop
		case "end":
			return ActBottom
		case "space":
			return ActFocusPrompt
		case "tab":
			return ActTab
		case "enter":
			return ActSubmit
		}
		if ks.Rune == 0 {
			return ActNone
		}
		if !vimMode {
			// Simple mode: any printable letter focuses the prompt and types.
			return ActFocusPromptAndInsert
		}
		switch ks.Rune {
		case 'j':
			return ActMoveDown
		case 'k':
			return ActMoveUp
		case 'h':
			return ActFold
		case 'l':
			return ActExpand
		case 'H':
			return ActJumpPrevTurn
		case 'L':
			return ActJumpNextTurn
		case 'i':
			return ActFocusPrompt
		}
		return ActFocusPromptAndInsert
	}
	return ActNone
}
