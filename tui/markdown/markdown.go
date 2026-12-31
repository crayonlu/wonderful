// Package markdown renders assistant Markdown with charm.land/glamour/v2,
// caching rendered lines by (source, width, theme).
//
// Uses a single polarity-safe, terminal-native ANSI-16 style (no RGB hex
// colours or opaque backgrounds) so Markdown stays legible on both dark and
// light terminals, matching grok-build's terminal_default palette.
package markdown

import (
	"strings"
	"sync"

	"charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

type cacheKey struct {
	src   string
	width int
	th    theme.Theme
}

type rendererKey struct {
	mono  bool
	width int
}

type cache struct {
	mu     sync.Mutex
	lines  map[cacheKey][]string
	render map[rendererKey]*glamour.TermRenderer
	hits   int
	misses int
}

var global = &cache{
	lines:  map[cacheKey][]string{},
	render: map[rendererKey]*glamour.TermRenderer{},
}

// Render converts src into styled terminal lines at the given width using
// glamour. Repeat calls with the same (src, width, theme) hit the cache.
func Render(src string, width int, th theme.Theme) []string {
	if src == "" {
		return nil
	}
	if width < 1 {
		width = 1
	}
	key := cacheKey{src: src, width: width, th: th}
	global.mu.Lock()
	if cached, ok := global.lines[key]; ok {
		global.hits++
		global.mu.Unlock()
		return append([]string(nil), cached...)
	}
	global.misses++
	global.mu.Unlock()
	rendered := render(src, width, th)
	global.mu.Lock()
	global.lines[key] = rendered
	global.mu.Unlock()
	return append([]string(nil), rendered...)
}

// CacheStats reports the number of cached renders, cache hits and misses.
func CacheStats() (entries, hits, misses int) {
	global.mu.Lock()
	defer global.mu.Unlock()
	return len(global.lines), global.hits, global.misses
}

func rendererFor(th theme.Theme, width int) (*glamour.TermRenderer, error) {
	key := rendererKey{mono: th.IsMono(), width: width}
	global.mu.Lock()
	if r, ok := global.render[key]; ok {
		global.mu.Unlock()
		return r, nil
	}
	global.mu.Unlock()
	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(styleConfig(th)),
		glamour.WithWordWrap(width),
		glamour.WithPreservedNewLines(),
	)
	if err != nil {
		return nil, err
	}
	global.mu.Lock()
	global.render[key] = r
	global.mu.Unlock()
	return r, nil
}

func render(src string, width int, th theme.Theme) []string {
	r, err := rendererFor(th, width)
	if err != nil {
		return plainLines(src, width)
	}
	out, err := r.Render(src)
	if err != nil {
		return plainLines(src, width)
	}
	raw := strings.Split(out, "\n")
	for len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	mono := th.IsMono()
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		if mono {
			line = xansi.Strip(line)
		} else {
			visible := strings.TrimRight(xansi.Strip(line), " \t")
			if visible == "" {
				lines = append(lines, "")
				continue
			}
			line = xansi.Truncate(line, xansi.StringWidth(visible), "")
		}
		lines = append(lines, textutil.Truncate(line, width))
	}
	return lines
}

func plainLines(src string, width int) []string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		out = append(out, textutil.Truncate(line, width))
	}
	return out
}

// styleConfig builds a polarity-safe terminal-native ANSI-16 glamour style:
// Reset fg/bg for body prose, Bold/Underline headings, Cyan inline code, Blue
// underlined links, Faint secondary chrome, and named ANSI-16 syntax tokens.
func styleConfig(th theme.Theme) gansi.StyleConfig {
	cfg := gansi.StyleConfig{
		Document: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{
				BlockPrefix: "",
				BlockSuffix: "",
			},
			Margin: uintPtr(0),
		},
		Paragraph: gansi.StyleBlock{},
		BlockQuote: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{Faint: boolPtr(true)},
			Indent:         uintPtr(1),
			IndentToken:    strPtr("│ "),
		},
		Heading: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{
				BlockSuffix: "\n",
				Bold:        boolPtr(true),
			},
		},
		H1: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{
				Bold:      boolPtr(true),
				Underline: boolPtr(true),
			},
		},
		H2:            gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: boolPtr(true)}},
		H3:            gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: boolPtr(true)}},
		H4:            gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: boolPtr(true)}},
		H5:            gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: boolPtr(true)}},
		H6:            gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: boolPtr(true), Faint: boolPtr(true)}},
		Strikethrough: gansi.StylePrimitive{CrossedOut: boolPtr(true)},
		Emph:          gansi.StylePrimitive{Italic: boolPtr(true)},
		Strong:        gansi.StylePrimitive{Bold: boolPtr(true)},
		HorizontalRule: gansi.StylePrimitive{
			Format: "\n────────────────────────────────────────\n",
			Faint:  boolPtr(true),
		},
		List: gansi.StyleList{LevelIndent: 2},
		Item: gansi.StylePrimitive{BlockPrefix: "- "},
		Enumeration: gansi.StylePrimitive{
			BlockPrefix: ". ",
		},
		Task: gansi.StyleTask{
			Ticked:   "[x] ",
			Unticked: "[ ] ",
		},
		Link: gansi.StylePrimitive{
			Color:     strPtr("4"),
			Underline: boolPtr(true),
		},
		LinkText: gansi.StylePrimitive{
			Color: strPtr("4"),
			Bold:  boolPtr(true),
		},
		Image: gansi.StylePrimitive{
			Color:     strPtr("4"),
			Underline: boolPtr(true),
		},
		ImageText: gansi.StylePrimitive{
			Color:  strPtr("6"),
			Format: "[image: {{.text}}]",
		},
		Code: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{
				Color: strPtr("6"),
			},
			Margin: uintPtr(0),
		},
		CodeBlock: gansi.StyleCodeBlock{
			StyleBlock: gansi.StyleBlock{
				StylePrimitive: gansi.StylePrimitive{
					Color: strPtr("6"),
				},
				Margin: uintPtr(0),
			},
		},
		Table: gansi.StyleTable{
			CenterSeparator: strPtr("┼"),
			ColumnSeparator: strPtr("│"),
			RowSeparator:    strPtr("─"),
		},
	}
	if th.IsMono() {
		cfg.Code.Color = nil
		cfg.CodeBlock.Color = nil
		cfg.Link.Color = nil
		cfg.LinkText.Color = nil
		cfg.Image.Color = nil
		cfg.ImageText.Color = nil
	}
	return cfg
}

func uintPtr(v uint) *uint    { return &v }
func strPtr(v string) *string { return &v }
func boolPtr(v bool) *bool    { return &v }
