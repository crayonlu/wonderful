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

var sgrRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func distinctColors(lines []string) map[string]bool {
	out := map[string]bool{}
	for _, l := range lines {
		for _, s := range sgrRE.FindAllString(l, -1) {
			switch s {
			case "\x1b[m", "\x1b[0m", "\x1b[22m", "\x1b[39m":
				continue
			}
			out[s] = true
		}
	}
	return out
}

func TestRenderCodeBlockSyntaxHighlightsMultipleTokens(t *testing.T) {
	src := "package main\n\nimport \"fmt\"\n\n// greet says hello\nfunc greet(name string) int {\n    text := \"hello \" + name\n    if len(text) > 3 {\n        fmt.Println(text, 42, true)\n    }\n    return 0\n}\n"
	lines := markdown.RenderCodeBlock(src, "go", 60, theme.Terminal())
	colors := distinctColors(lines)
	if len(colors) < 4 {
		t.Fatalf("expected >= 4 distinct syntax colors, got %d (%v):\n%q", len(colors), colors, strings.Join(lines, "\n"))
	}
	plain := xansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"package main", "import \"fmt\"", "// greet says hello", "fmt.Println", "return 0"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("highlighted code missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "```") {
		t.Fatalf("fence marker leaked into code block:\n%s", plain)
	}
	// Intentional blank line between package and import must be preserved.
	pkgRow, impRow := -1, -1
	for i, l := range lines {
		p := xansi.Strip(l)
		if strings.Contains(p, "package main") {
			pkgRow = i
		}
		if strings.Contains(p, "import \"fmt\"") {
			impRow = i
		}
	}
	if pkgRow < 0 || impRow != pkgRow+2 {
		t.Fatalf("blank line inside code block lost (pkg=%d import=%d): %q", pkgRow, impRow, lines)
	}
}

func TestRenderCodeBlockMultilineStringAndWrapStayBalanced(t *testing.T) {
	src := "s := `first line\nsecond ` + \"str\" + `\nthird` // trailing comment\nlong := \"" + strings.Repeat("abcdefghij", 10) + "\"\n"
	const width = 40
	lines := markdown.RenderCodeBlock(src, "go", width, theme.Terminal())
	for i, l := range lines {
		if w := textutil.Width(l); w > width {
			t.Fatalf("line %d width %d exceeds %d: %q", i, w, width, l)
		}
	}
	// Render twice through a plain text check to verify raw backtick string content survives.
	plain := xansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"first line", "third", "trailing comment"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("wrapped code lost %q:\n%s", want, plain)
		}
	}
}

func TestRenderCodeBlockPythonAndMonoFallback(t *testing.T) {
	src := "def hello(name):\n    # comment\n    return \"hi \" + str(len(name)) + str(123)\n"
	py := markdown.RenderCodeBlock(src, "python", 50, theme.Terminal())
	if len(distinctColors(py)) < 3 {
		t.Fatalf("python code not syntax highlighted: %q", py)
	}
	mono := markdown.RenderCodeBlock(src, "python", 50, theme.Quantize(theme.Terminal(), theme.Mono))
	for _, l := range mono {
		if strings.Contains(l, "\x1b") {
			t.Fatalf("mono code block contains ANSI escapes: %q", l)
		}
	}
	if !strings.Contains(xansi.Strip(strings.Join(mono, "\n")), "return") {
		t.Fatalf("mono code lost content: %q", mono)
	}
}
