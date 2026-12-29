package app

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/keymap"
)

// Local aliases for HEAD's keymap focus contexts.
const (
	keyCtxModal        = keymap.CtxModal
	keyCtxAutocomplete = keymap.CtxAutocomplete
	keyCtxDashboard    = keymap.CtxDashboard
	keyCtxPrompt       = keymap.CtxPrompt
	keyCtxScrollback   = keymap.CtxScrollback
)

// keyAction is the semantic action resolved for one key press by resolveKey.
type keyAction int

const (
	actNone keyAction = iota
	actMoveUp
	actMoveDown
	actPrevTurn
	actNextTurn
	actTop
	actBottom
	actFold
	actExpand
	actFocusPrompt
	actFocusScrollback
	actFocusPromptAndInsert
	actInsertRune
	actCancel
	actQuit
	actPageUp
	actPageDown
	actHalfPageUp
	actHalfPageDown
	actTab
	actRedraw
	actConfirm
	actSubmit
	actComplete
	actDashboardCancel
	actDashboardPin
	actDashboardGroup
	actDashboardNew
	actNewline
	actClearLine
	actBackspace
	actCursorLeft
	actCursorRight
	actCursorHome
	actCursorEnd
	actDeleteForward
	actDeleteWord
	actDeleteToEnd
)

// printable returns the printable text of one key press, including UTF-8/CJK
// runes and multi-rune paste events. Control and named keys return "".
func printable(k tea.KeyPressMsg) string {
	if k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModHyper) != 0 {
		return ""
	}
	s := k.String()
	for _, prefix := range []string{"ctrl+", "alt+", "meta+", "super+", "hyper+"} {
		if strings.HasPrefix(s, prefix) {
			return ""
		}
	}
	if k.Text != "" {
		if k.Text == " " {
			return " "
		}
		var b strings.Builder
		for _, r := range k.Text {
			if r == '\r' || r == '\n' || r == '\t' {
				continue
			}
			if unicode.IsPrint(r) {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	if s == "space" {
		return " "
	}
	if r, size := utf8.DecodeRuneInString(s); size > 0 && size == len(s) && unicode.IsPrint(r) {
		return s
	}
	return ""
}

func keyStroke(k tea.KeyPressMsg) keymap.KeyStroke {
	s := k.String()
	if k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModShift) != 0 {
		s = k.Keystroke()
	}
	ks := keymap.KeyStroke{Key: strings.ToLower(s)}
	if strings.HasPrefix(ks.Key, "ctrl+") {
		ks.ModCtrl = true
		ks.Key = strings.TrimPrefix(ks.Key, "ctrl+")
	}
	if strings.HasPrefix(ks.Key, "shift+") {
		ks.ModShift = true
		ks.Key = strings.TrimPrefix(ks.Key, "shift+")
	}
	if strings.HasPrefix(ks.Key, "alt+") {
		ks.ModAlt = true
		ks.Key = strings.TrimPrefix(ks.Key, "alt+")
	}
	switch ks.Key {
	case "escape":
		ks.Key = "esc"
	case "return":
		ks.Key = "enter"
	case "pgup", "prior":
		ks.Key = "pageup"
	case "pgdown", "next":
		ks.Key = "pagedown"
	case "bs":
		ks.Key = "backspace"
	}
	if text := printable(k); text != "" {
		r, _ := utf8.DecodeRuneInString(text)
		ks.Rune = r
		if ks.Key == "" || ks.Key == text {
			ks.Key = text
		}
	}
	return ks
}

// resolveKey layers the SOTA app's dashboard/autocomplete/modal bindings on top
// of HEAD's pure keymap.ResolveKey so the shared keymap semantics stay intact.
func resolveKey(ks keymap.KeyStroke, ctx keymap.KeyContext, vimMode bool) keyAction {
	base := keymap.ResolveKey(ks, ctx, vimMode)
	act := translateHeadAction(base, ctx)
	if act != actNone {
		return act
	}
	switch ctx {
	case keymap.CtxModal:
		if vimMode && ks.Rune != 0 && !ks.ModCtrl && !ks.ModAlt {
			switch ks.Rune {
			case 'j':
				return actMoveDown
			case 'k':
				return actMoveUp
			case 'y':
				return actConfirm
			case 'n':
				return actCancel
			}
		}
	case keymap.CtxAutocomplete:
		if ks.ModCtrl {
			switch ks.Key {
			case "a":
				return actCursorHome
			case "e":
				return actCursorEnd
			case "w":
				return actDeleteWord
			case "u":
				return actClearLine
			case "k":
				return actDeleteToEnd
			}
		}
		switch ks.Key {
		case "left":
			return actCursorLeft
		case "right":
			return actCursorRight
		case "home":
			return actCursorHome
		case "end":
			return actCursorEnd
		case "delete":
			return actDeleteForward
		}
		if ks.Rune != 0 && !ks.ModCtrl && !ks.ModAlt {
			return actInsertRune
		}
		if ks.Key == "backspace" {
			return actBackspace
		}
	case keymap.CtxDashboard:
		if ks.ModCtrl {
			switch ks.Key {
			case "x":
				return actDashboardCancel
			case "t":
				return actDashboardPin
			case "g":
				return actDashboardGroup
			case "r":
				return actDashboardNew
			case "\\":
				return actQuit
			}
			return actNone
		}
		switch ks.Key {
		case "home":
			return actTop
		case "end":
			return actBottom
		case "[", "left":
			return actPrevTurn
		case "]", "right":
			return actNextTurn
		}
		if ks.Rune != 0 && !ks.ModAlt {
			if vimMode {
				switch ks.Rune {
				case 'H':
					return actPrevTurn
				case 'L':
					return actNextTurn
				case 'j':
					return actMoveDown
				case 'k':
					return actMoveUp
				case 'h':
					return actFold
				case 'l':
					return actExpand
				case 'i':
					return actFocusPrompt
				}
				return actNone
			}
			return actInsertRune
		}
	case keymap.CtxPrompt:
		if ks.ModCtrl {
			switch ks.Key {
			case "a":
				return actCursorHome
			case "e":
				return actCursorEnd
			case "w":
				return actDeleteWord
			case "u":
				return actClearLine
			case "k":
				return actDeleteToEnd
			}
		}
		switch ks.Key {
		case "up":
			return actMoveUp
		case "down":
			return actMoveDown
		case "left":
			return actCursorLeft
		case "right":
			return actCursorRight
		case "home":
			return actCursorHome
		case "end":
			return actCursorEnd
		case "backspace":
			return actBackspace
		case "delete":
			return actDeleteForward
		}
	case keymap.CtxScrollback:
		if ks.Key == "backspace" {
			return actBackspace
		}
	}
	return actNone
}

func translateHeadAction(a keymap.KeyAction, ctx keymap.KeyContext) keyAction {
	switch a {
	case keymap.ActMoveUp:
		return actMoveUp
	case keymap.ActMoveDown:
		return actMoveDown
	case keymap.ActJumpPrevTurn:
		return actPrevTurn
	case keymap.ActJumpNextTurn:
		return actNextTurn
	case keymap.ActTop:
		return actTop
	case keymap.ActBottom:
		return actBottom
	case keymap.ActFold:
		return actFold
	case keymap.ActExpand:
		return actExpand
	case keymap.ActFocusPrompt:
		return actFocusPrompt
	case keymap.ActFocusScrollback:
		return actFocusScrollback
	case keymap.ActFocusPromptAndInsert:
		return actFocusPromptAndInsert
	case keymap.ActInsertRune:
		return actInsertRune
	case keymap.ActCancel:
		return actCancel
	case keymap.ActQuit:
		return actQuit
	case keymap.ActRedraw:
		return actRedraw
	case keymap.ActPageUp:
		return actPageUp
	case keymap.ActPageDown:
		return actPageDown
	case keymap.ActHalfPageUp:
		return actHalfPageUp
	case keymap.ActHalfPageDown:
		return actHalfPageDown
	case keymap.ActNewline:
		return actNewline
	case keymap.ActClearLine:
		return actClearLine
	case keymap.ActTab:
		if ctx == keymap.CtxScrollback {
			return actFocusPrompt
		}
		return actTab
	case keymap.ActSubmit:
		switch ctx {
		case keymap.CtxPrompt:
			return actSubmit
		case keymap.CtxAutocomplete:
			return actComplete
		default:
			return actConfirm
		}
	}
	return actNone
}

// isSubmitKey reports whether k is an Enter-style submit across PTY encodings
// (CR/"enter", "return", legacy CR mapped to "ctrl+m", or a bare LF byte which
// ultraviolet decodes as "ctrl+j" with empty Text). An explicit Ctrl+J chord
// (Text "j") stays the 0836 follow-up action and is not a submit.
func isSubmitKey(k tea.KeyPressMsg) bool {
	if k.Mod&(tea.ModAlt|tea.ModShift|tea.ModSuper|tea.ModHyper) != 0 {
		return false
	}
	switch k.Keystroke() {
	case "enter", "return", "ctrl+m":
		return true
	case "ctrl+j":
		return k.Text == ""
	}
	return false
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
