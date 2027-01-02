package markdown

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// RenderCodeBlock renders raw source code (without fences) into exact visual
// lines: syntax-highlighted with chroma over the theme's polarity-safe semantic
// slots, wrapped to width-2 columns behind a `│ ` gutter. SGR sequences are
// closed on every line so line indices match visual rows 1:1.
func RenderCodeBlock(src, lang string, width int, th theme.Theme) []string {
	return RenderCodeBlockTabWidth(src, lang, width, 4, th)
}

// RenderCodeBlockTabWidth is RenderCodeBlock with a configurable spaces-per-tab
// expansion (clamped to 1–16, default 4).
func RenderCodeBlockTabWidth(src, lang string, width, tabWidth int, th theme.Theme) []string {
	if tabWidth < 1 || tabWidth > 16 {
		tabWidth = 4
	}
	tabSpaces := strings.Repeat(" ", tabWidth)
	width = max(width, 1)
	codeW := max(width-2, 1)
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	src = strings.TrimSuffix(src, "\n")

	var styledLines []string
	if !th.IsMono() {
		if it, err := codeLexer(src, lang).Tokenise(nil, src); err == nil {
			styledLines = highlightTokenLinesWithTabs(it, th, tabSpaces)
		}
	}
	if styledLines == nil {
		styledLines = plainCodeLinesWithTabs(src, tabSpaces)
	}

	start, end := 0, len(styledLines)
	for start < end && strings.TrimSpace(xansi.Strip(styledLines[start])) == "" {
		start++
	}
	for end > start && strings.TrimSpace(xansi.Strip(styledLines[end-1])) == "" {
		end--
	}

	gutter := th.Style("muted").Render("│ ")
	out := make([]string, 0, end-start)
	for _, l := range styledLines[start:end] {
		if strings.TrimSpace(xansi.Strip(l)) == "" {
			out = append(out, gutter)
			continue
		}
		wrapped := xansi.Hardwrap(l, codeW, true)
		for part := range strings.SplitSeq(wrapped, "\n") {
			part = textutil.Truncate(part, codeW)
			out = append(out, textutil.Truncate(gutter+part, width))
		}
	}
	if len(out) == 0 {
		out = append(out, gutter)
	}
	return out
}

func codeLexer(src, lang string) chroma.Lexer {
	name := lang
	if fields := strings.Fields(lang); len(fields) > 0 {
		name = fields[0]
	}
	name = strings.ToLower(strings.TrimPrefix(name, "."))
	l := lexers.Get(name)
	if l == nil && name != "" {
		l = lexers.Match("file." + name)
	}
	if l == nil {
		l = lexers.Analyse(src)
	}
	if l == nil {
		l = lexers.Fallback
	}
	return chroma.Coalesce(l)
}

// highlightTokenLines converts chroma tokens into self-contained styled lines,
// resetting ANSI styles before every newline so multi-line tokens (block
// comments, raw strings) never leak SGR state across rows.
func highlightTokenLines(it chroma.Iterator, th theme.Theme) []string {
	return highlightTokenLinesWithTabs(it, th, "    ")
}

func highlightTokenLinesWithTabs(it chroma.Iterator, th theme.Theme, tabSpaces string) []string {
	var chunks [][]string
	cur := []string{}
	flush := func() {
		chunks = append(chunks, cur)
		cur = nil
	}
	for tok := it(); tok != chroma.EOF; tok = it() {
		val := strings.ReplaceAll(tok.Value, "\t", tabSpaces)
		st := codeTokenStyle(th, tok.Type)
		first := true
		for part := range strings.SplitSeq(val, "\n") {
			if !first {
				flush()
			}
			if part != "" {
				if strings.TrimSpace(part) == "" || th.IsMono() {
					cur = append(cur, part)
				} else {
					cur = append(cur, st.Render(part))
				}
			}
			first = false
		}
	}
	flush()
	out := make([]string, len(chunks))
	for i, c := range chunks {
		out[i] = strings.Join(c, "")
	}
	return out
}

func plainCodeLines(src string) []string {
	return plainCodeLinesWithTabs(src, "    ")
}

func plainCodeLinesWithTabs(src, tabSpaces string) []string {
	lines := make([]string, 0, 8)
	for l := range strings.SplitSeq(src, "\n") {
		lines = append(lines, strings.ReplaceAll(l, "\t", tabSpaces))
	}
	return lines
}

// codeTokenStyle maps chroma token classes onto the theme's semantic ANSI-16
// slots: magenta keywords, green strings, yellow numbers/booleans/types, cyan
// callables, faint comments, and default foreground for plain identifiers.
func codeTokenStyle(th theme.Theme, tt chroma.TokenType) lipgloss.Style {
	switch {
	case tt == chroma.Error:
		return th.Style("danger")
	case tt.InCategory(chroma.Comment):
		return th.Style("muted")
	case tt == chroma.KeywordConstant:
		return th.Style("needs_input")
	case tt >= chroma.Keyword && tt <= chroma.KeywordReserved:
		return th.Style("working").Bold(true)
	case tt == chroma.KeywordType, tt == chroma.NameClass:
		return th.Style("needs_input")
	case tt >= chroma.LiteralNumber && tt <= chroma.LiteralNumberOct:
		return th.Style("needs_input")
	case tt == chroma.LiteralStringBoolean, tt == chroma.NameConstant:
		return th.Style("needs_input")
	case tt >= chroma.LiteralString && tt <= chroma.LiteralStringSymbol:
		return th.Style("success")
	case tt == chroma.NameFunction, tt == chroma.NameFunctionMagic,
		tt == chroma.NameBuiltin, tt == chroma.NameBuiltinPseudo:
		return th.Style("accent")
	default:
		return th.Style("")
	}
}
