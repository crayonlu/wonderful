package app_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var appItalicSGR = regexp.MustCompile(`\x1b\[[0-9;]*3[0-9;]*mitalic`)

func TestAppMarkdownHidesFenceMarkers(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "fence-session", "/tmp", "idle")
	h.m.SelectSession("s1")
	seedAgentText(h, "s1", 1, "Here is **bold** and *italic* and `inline`.\n"+
		"```go\nfunc main() {}\n```\n"+
		"| Col | Val |\n|---|---|\n| ok | 1 |")

	raw := rawScreen(h)
	plain := ansi.Strip(raw)
	for _, want := range []string{"bold", "italic", "inline", "func main()", "Col", "ok"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("assistant markdown missing %q:\n%s", want, plain)
		}
	}
	for _, hidden := range []string{"```", "**", "*italic*", "`inline`", "| Col | Val |"} {
		if strings.Contains(plain, hidden) {
			t.Fatalf("assistant markdown marker %q leaked:\n%s", hidden, plain)
		}
	}
	if !appItalicSGR.MatchString(raw) {
		t.Fatalf("assistant markdown did not use glamour italic styling:\n%q", raw)
	}
}
