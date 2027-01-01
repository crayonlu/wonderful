package prompt

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// PermissionOption is one option offered by a session/request_permission
// prompt.
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // allow_once | allow_always | reject_once | reject_always
}

// PermissionModalModel is the pure model of the permission modal.
type PermissionModalModel struct {
	InteractionID string
	SessionID     string
	ToolCallID    string
	Title         string // agent-authored text, shown quoted as "agent says"
	Kind          string // execute | edit | ...
	CommandText   string // full command/path, never pre-truncated
	Locations     []string
	Options       []PermissionOption
	Selected      int
	ScrollOffset  int
	Note          string // e.g. "Handled by another client"
	Closed        bool
	ClosedAnswer  *PermissionAnswer
}

// PermissionAnswer is the protocol response to send for an interaction.
type PermissionAnswer struct {
	Outcome  string // selected | cancelled
	OptionID string
}

// CloseByRemote dismisses the modal when another client resolved it first.
func (m *PermissionModalModel) CloseByRemote() {
	if m.Closed {
		return
	}
	m.Closed = true
	m.Note = "Handled by another client"
}

// HandlePermissionKey applies one key press. A closed modal ignores keys and
// never produces a second answer.
func HandlePermissionKey(m PermissionModalModel, key Key) (PermissionModalModel, *PermissionAnswer) {
	if m.Closed {
		return m, nil
	}
	switch key.Kind {
	case KeyUp:
		if m.Selected > 0 {
			m.Selected--
		}
		return m, nil
	case KeyDown:
		if m.Selected < len(m.Options)-1 {
			m.Selected++
		}
		return m, nil
	case KeyChar:
		switch {
		case key.Char >= '1' && key.Char <= '9':
			idx := int(key.Char - '1')
			if idx < len(m.Options) {
				m.Closed = true
				ans := &PermissionAnswer{Outcome: "selected", OptionID: m.Options[idx].OptionID}
				m.ClosedAnswer = ans
				return m, ans
			}
			return m, nil
		case key.Char == 'n' || key.Char == 'N':
			return rejectPermission(m)
		case key.Char == 'y' || key.Char == 'Y':
			// y always means allow once, never an unrelated highlighted row.
			for _, o := range m.Options {
				if o.Kind == "allow_once" {
					m.Closed = true
					ans := &PermissionAnswer{Outcome: "selected", OptionID: o.OptionID}
					m.ClosedAnswer = ans
					return m, ans
				}
			}
			return m, nil
		}
		return m, nil
	case KeyEsc:
		return rejectPermission(m)
	case KeyEnter:
		if m.Selected >= 0 && m.Selected < len(m.Options) {
			m.Closed = true
			ans := &PermissionAnswer{Outcome: "selected", OptionID: m.Options[m.Selected].OptionID}
			m.ClosedAnswer = ans
			return m, ans
		}
		return rejectPermission(m)
	}
	return m, nil
}

// rejectPermission picks the first reject_* option, or cancels when none exist.
func rejectPermission(m PermissionModalModel) (PermissionModalModel, *PermissionAnswer) {
	m.Closed = true
	for _, o := range m.Options {
		if strings.HasPrefix(o.Kind, "reject") {
			ans := &PermissionAnswer{Outcome: "selected", OptionID: o.OptionID}
			m.ClosedAnswer = ans
			return m, ans
		}
	}
	ans := &PermissionAnswer{Outcome: "cancelled"}
	m.ClosedAnswer = ans
	return m, ans
}

// wrapLossless wraps text at width columns without ever dropping or
// substituting characters (no ellipsis). Removing the inserted newlines yields
// the original text.
func wrapLossless(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		if raw == "" {
			out = append(out, "")
			continue
		}
		for _, l := range strings.Split(ansi.Hardwrap(raw, width, true), "\n") {
			out = append(out, l)
		}
	}
	return out
}

// PermissionSections keeps scrollable details separate from actionable rows.
// Command text is not a source of controls, even if it looks like an option.
func PermissionSections(m PermissionModalModel, width int) (details, options []string) {
	var lines []string
	add := func(s string) { lines = append(lines, s) }

	add(fmt.Sprintf("Permission required · %s", nonEmpty(m.Kind, "other")))
	if m.Title != "" {
		add("")
		add("agent says: " + strconv.Quote(m.Title))
	}
	if m.CommandText != "" {
		add("")
		add("command:")
		lines = append(lines, wrapLossless(m.CommandText, width)...)
	}
	for _, loc := range m.Locations {
		add("")
		add("path:")
		lines = append(lines, wrapLossless(loc, width)...)
	}
	if m.Note != "" {
		add("")
		add("note: " + m.Note)
	}
	for i, o := range m.Options {
		marker := "  "
		if i == m.Selected {
			marker = "▌ "
		}
		label := o.Name
		if label == "" {
			label = readablePermissionKind(o.Kind)
		}
		options = append(options, fmt.Sprintf("%s%d) %s", marker, i+1, strings.Join(strings.Fields(label), " ")))
	}
	return lines, options
}

// RenderPermissionModal renders the permission modal as height lines of at
// most width columns. Command text and paths are wrapped losslessly: every
// character is visible (use ScrollOffset to page through overflow).
func RenderPermissionModal(m PermissionModalModel, width, height int, th theme.Theme) string {
	_ = th
	width, height = max(width, 1), max(height, 1)
	lines, options := PermissionSections(m, width)
	lines = append(lines, "", "Options")
	lines = append(lines, options...)
	start := m.ScrollOffset
	if start < 0 {
		start = 0
	}
	if start > len(lines) {
		start = len(lines)
	}
	lines = lines[start:]
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		if textutil.Width(lines[i]) > width {
			lines[i] = textutil.Truncate(lines[i], width)
		}
	}
	return strings.Join(lines, "\n")
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func readablePermissionKind(kind string) string {
	switch kind {
	case "allow_once":
		return "Allow once"
	case "allow_always":
		return "Allow always"
	case "reject_once":
		return "Reject once"
	case "reject_always":
		return "Reject always"
	default:
		if kind == "" {
			return "Option"
		}
		return strings.ReplaceAll(kind, "_", " ")
	}
}
