package app_test

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// Completed assistant Markdown must render as exact visual lines shared by the
// height index and viewport: no interleaved blank rows inside code, no lost link
// text, no duplicated trailing paragraph, and aligned table columns.
func TestCompletedMarkdownExactLinesAndAlignment(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 110, Height: 44})
	seedSession(h, "s1", "md-exact", "/tmp", "idle")
	h.m.SelectSession("s1")

	md := strings.Join([]string{
		"## 标题 Result",
		"",
		"[链接锚文本](https://example.com/some/path)",
		"",
		"```go",
		"codeAlpha()",
		"codeBeta()",
		"```",
		"",
		"| 名称 Col | 值 Val |",
		"| --- | --- |",
		"| 短 | 1 |",
		"| 较长的中文项目 | 2 |",
		"",
		"末尾唯一句 ZYMARKER",
	}, "\n")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": md},
		},
	})

	screen := h.screen()
	for _, want := range []string{"链接锚文本", "codeAlpha()", "codeBeta()", "ZYMARKER"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("rendered screen missing %q:\n%s", want, screen)
		}
	}
	if n := strings.Count(screen, "ZYMARKER"); n != 1 {
		t.Fatalf("trailing paragraph rendered %d times, want 1:\n%s", n, screen)
	}

	lines := strings.Split(screen, "\n")
	rowOf := func(sub string) int {
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i
			}
		}
		return -1
	}
	rAlpha, rBeta := rowOf("codeAlpha()"), rowOf("codeBeta()")
	if rAlpha < 0 || rBeta != rAlpha+1 {
		t.Fatalf("code lines not adjacent (alpha=%d beta=%d):\n%s", rAlpha, rBeta, screen)
	}
	if !strings.Contains(lines[rAlpha], "│ ") {
		t.Fatalf("code line missing │ gutter: %q", lines[rAlpha])
	}

	firstSepCol := func(s string) int {
		before, _, ok := strings.Cut(s, "│")
		if !ok {
			return -1
		}
		return textutil.Width(before)
	}
	wantCol := firstSepCol(lines[rowOf("名称 Col")])
	for _, sub := range []string{"短", "较长的中文项目"} {
		r := rowOf(sub)
		if r < 0 || firstSepCol(lines[r]) != wantCol {
			t.Fatalf("table column misaligned on %q (col=%d want %d):\n%s",
				sub, firstSepCol(lines[r]), wantCol, screen)
		}
	}
	for _, l := range lines {
		if w := textutil.Width(l); w > 110 {
			t.Fatalf("line exceeds terminal width (%d): %q", w, l)
		}
	}
}

// A modal overlay captures keyboard input before the composer; the composer
// must not show an active caret while it is not receiving keys.
func TestSessionCodeBlockViewHasSyntaxColors(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	seedSession(h, "s1", "code-hl", "/tmp", "idle")
	h.m.SelectSession("s1")

	md := "```go\n// greet prints a message\nfunc greet(name string) int {\n\ttext := \"hello \" + name\n\tif len(text) > 3 {\n\t\tfmt.Println(text, 42)\n\t}\n\treturn 0\n}\n```\n"
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": md},
		},
	})

	raw := h.m.View().Content
	// Strip SGR and count distinct non-reset color codes in the full view.
	re := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	seen := map[string]bool{}
	for _, m := range re.FindAllString(raw, -1) {
		switch m {
		case "\x1b[m", "\x1b[0m", "\x1b[22m", "\x1b[39m":
			continue
		}
		seen[m] = true
	}
	if len(seen) < 4 {
		t.Fatalf("session view code block lacks syntax colors (got %d): %q", len(seen), raw)
	}
	if strings.Contains(h.screen(), "```") {
		t.Fatalf("fence markers visible in session view:\n%s", h.screen())
	}
}

func TestComposerCaretSuppressedWhileModalCapturesKeys(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	seedSession(h, "s1", "focus-modal", "/tmp", "idle")
	h.m.SelectSession("s1")

	if !strings.Contains(h.screen(), "▏Ask wonderful…") {
		t.Fatalf("focused composer missing caret before modal:\n%s", h.screen())
	}
	h.key("?")
	if !strings.Contains(h.screen(), "Keybindings") {
		t.Fatalf("? on empty focused prompt did not open help:\n%s", h.screen())
	}
	if strings.Contains(h.screen(), "▏Ask wonderful…") {
		t.Fatalf("composer still draws active caret while help modal captures keys:\n%s", h.screen())
	}
	h.key("esc")
	if strings.Contains(h.screen(), "Keybindings") || !strings.Contains(h.screen(), "▏Ask wonderful…") {
		t.Fatalf("composer caret did not return after closing modal:\n%s", h.screen())
	}
}
