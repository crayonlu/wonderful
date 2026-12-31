package app

import (
	"strings"
	"unicode"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/markdown"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// styledAssistant pairs the plain transcript layout of one completed assistant
// entry with its glamour-rendered lines aligned 1:1 by row.
type styledAssistant struct {
	plain  []string
	styled []string
}

// assistantMarkdownMap renders completed assistant text entries with glamour
// (0855). The trailing entry of a working session stays on the lightweight
// streaming path until the turn finishes; markdown.Render caches by
// (src, width, theme) so repeated frames do not re-parse CommonMark.
func assistantMarkdownMap(sm *reducer.SessionModel, visible []transcript.Line, width int, th theme.Theme, working bool) map[string]styledAssistant {
	if sm == nil || len(visible) == 0 {
		return nil
	}
	wanted := map[string]bool{}
	for _, l := range visible {
		if l.Kind == reducer.EntryAssistantText {
			wanted[l.EntryID] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	out := make(map[string]styledAssistant, len(wanted))
	last := len(sm.Entries) - 1
	for i := range sm.Entries {
		e := &sm.Entries[i]
		if e.Kind != reducer.EntryAssistantText || !wanted[e.ID] || (i == last && working) {
			continue
		}
		plain := plainEntryLines(e, width)
		rich := markdown.Render(e.Text, width, th)
		out[e.ID] = styledAssistant{plain: plain, styled: alignAssistant(plain, rich, width, th)}
	}
	return out
}

// styledAssistantLine resolves one visible plain line to its glamour line by
// position within the entry's plain layout.
func styledAssistantLine(l transcript.Line, assistants map[string]styledAssistant, offsets map[string]int) (string, bool) {
	a, ok := assistants[l.EntryID]
	if !ok {
		return "", false
	}
	pos := offsets[l.EntryID]
	for pos < len(a.plain) && a.plain[pos] != l.Text {
		pos++
	}
	offsets[l.EntryID] = pos + 1
	if pos >= len(a.styled) {
		return "", false
	}
	return a.styled[pos], true
}

func plainEntryLines(e *reducer.Entry, width int) []string {
	lines := transcript.LayoutTranscript(&reducer.SessionModel{Entries: []reducer.Entry{*e}}, width, nil)
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
	}
	return out
}

// alignAssistant maps glamour's output onto the plain transcript layout so
// scroll positions (which are computed from plain line counts) stay exact.
// Glamour adds blank separator lines between Markdown blocks; those are dropped
// while fence markers are hidden and fenced code keeps the "│ " gutter.
func alignAssistant(plain, rich []string, width int, th theme.Theme) []string {
	var styled []string
	for _, line := range rich {
		if strings.TrimSpace(xansi.Strip(line)) != "" {
			styled = append(styled, line)
		}
	}
	out := make([]string, len(plain))
	inCode := false
	ri := 0
	for i, p := range plain {
		trimmed := strings.TrimSpace(p)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			continue
		}
		if trimmed == "" {
			continue
		}
		if ri >= len(styled) {
			if inCode {
				out[i] = fallbackAssistantLine(th, p, true, width)
			} else {
				out[i] = fallbackAssistantLine(th, trimmed, false, width)
			}
			continue
		}
		best := ri
		bestScore := tokenOverlap(p, styled[ri])
		for j := ri + 1; j < min(ri+3, len(styled)); j++ {
			if score := tokenOverlap(p, styled[j]); score > bestScore {
				best, bestScore = j, score
			}
		}
		s := styled[best]
		ri = best + 1
		if inCode {
			s = wrapGutteredCodeLine(th, s, width)
		}
		out[i] = s
	}
	return out
}

// wrapGutteredCodeLine wraps a styled fenced-code line to width-2 display cells
// before prepending the 2-cell "│ " gutter so wide code never overflows canvas width.
func wrapGutteredCodeLine(th theme.Theme, s string, width int) string {
	if width <= 2 {
		return xansi.Truncate(s, maxInt(width, 1), "")
	}
	codeW := width - 2
	gutter := paint(th, "muted", false, "│ ")
	wrapped := xansi.Hardwrap(s, codeW, true)
	parts := strings.Split(wrapped, "\n")
	if len(parts) > 1 && xansi.Strip(parts[len(parts)-1]) == "" {
		parts = parts[:len(parts)-1]
	}
	for i, part := range parts {
		parts[i] = gutter + part
	}
	return strings.Join(parts, "\n")
}

func fallbackAssistantLine(th theme.Theme, s string, inCode bool, width int) string {
	if inCode {
		return wrapGutteredCodeLine(th, paint(th, "accent", false, s), width)
	}
	return styleMarkdownLine(th, s)
}

func tokenOverlap(a, b string) int {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(xansi.Strip(a)), isWordSeparator) {
		words[w] = true
	}
	score := 0
	for _, w := range strings.FieldsFunc(strings.ToLower(xansi.Strip(b)), isWordSeparator) {
		if words[w] {
			score++
		}
	}
	return score
}

func isWordSeparator(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
