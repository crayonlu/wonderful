package app

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

var (
	reHeading  = regexp.MustCompile(`^(#{1,6}[ \t]+.*)$`)
	reListItem = regexp.MustCompile(`^(\s*(?:[-*+]|\d+[.)])\s+)(.*)$`)
	reDiffLine = regexp.MustCompile(`^([ 0-9]*[0-9][ 0-9]*)([+-])( .*)$`)
)

// styleInline applies lightweight pure-Markdown inline styling: `code` in
// accent and **bold** in bold, with the marker characters removed so the
// rendered text shows the style itself.
func styleInline(th theme.Theme, s string) string {
	if s == "" {
		return ""
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '`' {
			if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
				out.WriteString(paint(th, "accent", false, s[i+1:i+1+j]))
				i = i + 2 + j
				continue
			}
		}
		if strings.HasPrefix(s[i:], "**") {
			if j := strings.Index(s[i+2:], "**"); j >= 0 {
				out.WriteString(paint(th, "", true, s[i+2:i+2+j]))
				i = i + 4 + j
				continue
			}
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

// styleTranscriptLines styles a visible window of transcript lines while
// carrying fenced-code state across consecutive assistant lines.
func styleTranscriptLines(th theme.Theme, lines []transcript.Line, frame string, assistants map[string]styledAssistant) []string {
	out := make([]string, 0, len(lines))
	inCode := false
	offsets := map[string]int{}
	for _, l := range lines {
		if l.Kind == reducer.EntryAssistantText {
			if s, ok := styledAssistantLine(l, assistants, offsets); ok {
				out = append(out, s)
				continue
			}
		}
		switch l.Kind {
		case reducer.EntryAssistantText:
			trimmed := strings.TrimSpace(l.Text)
			if strings.HasPrefix(trimmed, "```") {
				inCode = !inCode
				out = append(out, paint(th, "muted", false, l.Text))
				continue
			}
			if inCode {
				out = append(out, paint(th, "muted", false, "│ ")+paint(th, "accent", false, l.Text))
				continue
			}
			out = append(out, styleMarkdownLine(th, l.Text))
		case reducer.EntryUser:
			out = append(out, paintSurface(th, "accent", true, "▎ ")+styleUserTextOnSurface(th, stripHarnessUserText(l.Text)))
		case reducer.EntryThinking:
			out = append(out, paint(th, "muted", false, l.Text))
		case reducer.EntryToolCall:
			out = append(out, styleToolLine(th, l.Text, frame))
		case reducer.EntryPlan:
			out = append(out, stylePlanLine(th, l.Text))
		case reducer.EntryError:
			out = append(out, styleErrorLine(th, l.Text))
		case reducer.EntryNotice, reducer.EntryCompaction, reducer.EntrySubagentRef:
			prefix, rest := splitTranscriptPrefix(l.Text)
			if prefix == "" {
				prefix = "· "
				rest = l.Text
			}
			out = append(out, paint(th, "muted", false, prefix)+styleInline(th, rest))
		default:
			out = append(out, styleInline(th, l.Text))
		}
	}
	return out
}

func styleMarkdownLine(th theme.Theme, s string) string {
	if s == "" {
		return ""
	}
	if reHeading.MatchString(s) {
		return paint(th, "accent", true, plainMarkdown(s))
	}
	if m := reListItem.FindStringSubmatch(s); m != nil {
		return paint(th, "muted", false, m[1]) + styleInline(th, m[2])
	}
	return styleInline(th, s)
}

// styleImageBadges renders [image: ...] placeholders as accented badge text.
func styleImageBadges(th theme.Theme, s string) string {
	if isMono(th) || !strings.Contains(s, "[image:") {
		return styleInline(th, s)
	}
	var out strings.Builder
	for {
		start := strings.Index(s, "[image:")
		if start < 0 {
			out.WriteString(styleInline(th, s))
			break
		}
		end := strings.IndexByte(s[start:], ']')
		if end < 0 {
			out.WriteString(styleInline(th, s))
			break
		}
		end += start
		out.WriteString(styleInline(th, s[:start]))
		out.WriteString(paint(th, "accent", true, s[start:end+1]))
		s = s[end+1:]
	}
	return out.String()
}

func styleToolLine(th theme.Theme, s, frame string) string {
	if isMono(th) || s == "" {
		return s
	}
	glyph, rest := splitFirstRune(s)
	switch glyph {
	case "✓":
		return paint(th, "success", true, glyph) + styleToolTitle(th, rest)
	case "✗":
		return paint(th, "danger", true, glyph) + styleToolTitle(th, rest)
	case "◌", "⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏":
		_ = frame
		return paint(th, "working", true, glyph) + styleToolTitle(th, rest)
	}
	if strings.HasPrefix(s, "  ± ") || strings.HasPrefix(s, "  …") {
		return paint(th, "muted", false, s)
	}
	if strings.HasPrefix(s, "+++") || strings.HasPrefix(s, "---") {
		return paint(th, "muted", false, s)
	}
	if m := reDiffLine.FindStringSubmatch(s); m != nil {
		slot := "success"
		if m[2] == "-" {
			slot = "danger"
		}
		return paint(th, "muted", false, m[1]) + paint(th, slot, false, m[2]+m[3])
	}
	if strings.Contains(s, "  +") && strings.Contains(s, " -") {
		return paint(th, "accent", false, s)
	}
	return paint(th, "muted", false, "│ ") + paint(th, "", false, s)
}

func splitTranscriptPrefix(s string) (string, string) {
	for _, prefix := range []string{"· ", "⟳ ", "⎇ "} {
		if strings.HasPrefix(s, prefix) {
			return prefix, strings.TrimPrefix(s, prefix)
		}
	}
	return "", s
}

func styleToolTitle(th theme.Theme, s string) string {
	lead := ""
	rest := s
	for strings.HasPrefix(rest, " ") {
		lead += " "
		rest = rest[1:]
	}
	if strings.HasPrefix(rest, "[") {
		if end := strings.IndexByte(rest, ']'); end > 0 {
			return paint(th, "", false, lead) + paint(th, "muted", false, rest[:end+1]) +
				paint(th, "", true, rest[end+1:])
		}
	}
	return paint(th, "", true, s)
}

func stylePlanLine(th theme.Theme, s string) string {
	if isMono(th) || s == "" {
		return s
	}
	if s == "◆ plan" || strings.HasPrefix(s, "◆ plan ") {
		return paint(th, "accent", true, "◆ plan") + styleInline(th, strings.TrimPrefix(s, "◆ plan"))
	}
	for _, mark := range []struct{ text, slot string }{
		{"[x]", "success"}, {"[~]", "working"}, {"[ ]", "muted"},
	} {
		if strings.Contains(s, mark.text) {
			parts := strings.SplitN(s, mark.text, 2)
			return styleInline(th, parts[0]) + paint(th, mark.slot, true, mark.text) +
				styleInline(th, parts[1])
		}
	}
	return styleInline(th, s)
}

func styleErrorLine(th theme.Theme, s string) string {
	if isMono(th) || s == "" {
		return s
	}
	if strings.HasPrefix(s, "! ") {
		return paint(th, "danger", true, "▎ ! ") + paint(th, "danger", false, s[2:])
	}
	return paint(th, "danger", true, "▎ "+s)
}

func splitFirstRune(s string) (string, string) {
	_, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return "", ""
	}
	return s[:size], s[size:]
}

// fitStyledLine truncates a styled line to width visible columns.
func fitStyledLine(s string, width int) string {
	return textutil.Truncate(s, width)
}

// styleUserTextOnSurface renders user prompt text on the elevated Surface
// background while preserving [image: ...] accent badges and inline styling.
func styleUserTextOnSurface(th theme.Theme, s string) string {
	if s == "" || isMono(th) {
		return s
	}
	if !strings.Contains(s, "[image:") {
		return paintSurface(th, "", false, s)
	}
	var out strings.Builder
	for {
		start := strings.Index(s, "[image:")
		if start < 0 {
			out.WriteString(paintSurface(th, "", false, s))
			break
		}
		end := strings.IndexByte(s[start:], ']')
		if end < 0 {
			out.WriteString(paintSurface(th, "", false, s))
			break
		}
		end += start
		out.WriteString(paintSurface(th, "", false, s[:start]))
		out.WriteString(paintSurface(th, "accent", true, s[start:end+1]))
		s = s[end+1:]
	}
	return out.String()
}

// paintUserBand pads a user transcript row to the full terminal width with the
// elevated Surface background so each user prompt stands out as a scannable
// card strip across wide viewports.
func paintUserBand(th theme.Theme, line string, width int) string {
	line = textutil.Truncate(line, width)
	if isMono(th) || (th.Surface == "" && th.Bg == "") {
		return textutil.Pad(line, width)
	}
	line = trimTrailingUnstyledSpaces(line)
	return line + surfaceSpaces(th, width-textutil.Width(line))
}
