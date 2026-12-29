// Package markdown renders assistant Markdown with charm.land/glamour/v2,
// caching rendered lines by (source, width, theme) (issue 0855).
package markdown

import (
	"strings"
	"sync"

	"charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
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
	style string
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
	style := styleFor(th)
	key := rendererKey{style: style, width: width}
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
	mono := th.FG == "" && th.Accent == ""
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		if mono {
			line = xansi.Strip(line)
		} else {
			// Glamour pads every line to WordWrap with styled spaces; cut that
			// trailing padding back while keeping ANSI sequences balanced.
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

// styleFor selects the built-in dark or light glamour style from the theme.
func styleFor(th theme.Theme) string {
	name := strings.ToLower(th.Name)
	if strings.Contains(name, "light") || strings.Contains(name, "day") {
		return styles.LightStyle
	}
	if strings.EqualFold(th.Bg, "#ffffff") || strings.EqualFold(th.Bg, "white") {
		return styles.LightStyle
	}
	return styles.DarkStyle
}

// styleConfig adapts a built-in glamour style to the TUI theme: literal #
// heading prefixes and code padding are removed so no Markdown markers leak,
// while headings, emphasis, links and fenced code retain rich terminal styles.
func styleConfig(th theme.Theme) gansi.StyleConfig {
	cfg := styles.DarkStyleConfig
	if styleFor(th) == styles.LightStyle {
		cfg = styles.LightStyleConfig
	}
	cfg.Document.Margin = uintPtr(0)
	cfg.Document.BlockPrefix = ""
	cfg.Document.BlockSuffix = ""
	if th.FG != "" {
		cfg.Document.Color = strPtr(th.FG)
	}
	cfg.CodeBlock.Margin = uintPtr(0)
	cfg.Code.Margin = uintPtr(0)
	cfg.Code.Prefix = ""
	cfg.Code.Suffix = ""
	cfg.Code.BackgroundColor = nil
	cfg.H1.Prefix, cfg.H1.Suffix = "", ""
	cfg.H2.Prefix, cfg.H3.Prefix = "", ""
	cfg.H4.Prefix, cfg.H5.Prefix = "", ""
	cfg.H6.Prefix = ""
	cfg.Item.BlockPrefix = "- "
	cfg.Strong.Bold = boolPtr(true)
	cfg.Emph.Italic = boolPtr(true)
	if th.Accent != "" {
		cfg.Heading.Color = strPtr(th.Accent)
		cfg.H1.Color = strPtr(th.Accent)
		cfg.Code.Color = strPtr(th.Accent)
		cfg.Link.Color = strPtr(th.Accent)
		cfg.LinkText.Color = strPtr(th.Accent)
	}
	return cfg
}

func uintPtr(v uint) *uint    { return &v }
func strPtr(v string) *string { return &v }
func boolPtr(v bool) *bool    { return &v }
