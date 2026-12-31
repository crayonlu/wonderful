package markdown_test

import (
	"regexp"
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/markdown"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

var italicSGR = regexp.MustCompile(`\x1b\[[0-9;]*3[0-9;]*mitalic`)

func TestMarkdownGlamourHidesMarkersAndRendersItalic(t *testing.T) {
	src := "A **bold** word, an *italic* word, and `inline code`.\n\n" +
		"```go\nfunc main() {}\n```\n\n" +
		"| Name | Value |\n|---|---|\n| alpha | 1 |\n\n" +
		"See [docs](https://example.com) for details."
	lines := markdown.Render(src, 80, theme.Terminal())
	if len(lines) == 0 {
		t.Fatal("glamour produced no lines")
	}
	plain := xansi.Strip(strings.Join(lines, "\n"))
	raw := strings.Join(lines, "")
	for i, l := range lines {
		if w := textutil.Width(l); w > 80 {
			t.Fatalf("line %d width %d > 80: %q", i, w, l)
		}
	}
	for _, want := range []string{"bold", "italic", "inline code", "func main()", "alpha", "Name", "docs"} {
		if !strings.Contains(plain, want) {
			t.Errorf("rendered markdown missing %q:\n%s", want, plain)
		}
	}
	for _, hidden := range []string{"**", "*italic*", "`inline code`", "```", "| Name | Value |"} {
		if strings.Contains(plain, hidden) {
			t.Errorf("markdown marker %q leaked:\n%s", hidden, plain)
		}
	}
	if !strings.Contains(plain, "│") {
		t.Errorf("table structure not visible:\n%s", plain)
	}
	if !italicSGR.MatchString(raw) {
		t.Errorf("italic ANSI styling missing from glamour output:\n%q", raw)
	}
}

func TestMarkdownGlamourCachesByWidth(t *testing.T) {
	src := "**bold** and *italic* with `code` and a long sentence that wraps differently at narrow widths."
	th := theme.Terminal()
	_, _, misses0 := markdown.CacheStats()

	first := markdown.Render(src, 80, th)
	_, hits1, misses1 := markdown.CacheStats()
	if misses1 != misses0+1 {
		t.Fatalf("first render: misses %d -> %d, want +1", misses0, misses1)
	}
	second := markdown.Render(src, 80, th)
	_, hits2, misses2 := markdown.CacheStats()
	if hits2 != hits1+1 || misses2 != misses1 {
		t.Fatalf("second identical render: hits %d -> %d, misses %d -> %d (want +1 hit, 0 miss)", hits1, hits2, misses1, misses2)
	}
	if strings.Join(first, "\n") != strings.Join(second, "\n") {
		t.Fatal("cached render diverged from first render")
	}

	narrow := markdown.Render(src, 40, th)
	_, _, misses3 := markdown.CacheStats()
	if misses3 != misses2+1 {
		t.Fatalf("width change: misses %d -> %d, want +1", misses2, misses3)
	}
	for i, l := range narrow {
		if w := textutil.Width(l); w > 40 {
			t.Fatalf("narrow line %d width %d > 40: %q", i, w, l)
		}
	}
	_ = markdown.Render(src, 40, th)
	_, hits4, misses4 := markdown.CacheStats()
	if hits4 != hits2+1 || misses4 != misses3 {
		t.Fatalf("cached narrow render: hits %d -> %d, misses %d -> %d", hits2, hits4, misses3, misses4)
	}
	_ = markdown.Render(src, 40, theme.Quantize(th, theme.Mono))
	_, _, misses5 := markdown.CacheStats()
	if misses5 != misses4+1 {
		t.Fatalf("theme change: misses %d -> %d, want +1", misses4, misses5)
	}
}
