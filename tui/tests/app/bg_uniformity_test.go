package app_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/theme"
)

// assertBandlessCanvas verifies that no rendered cell emits an opaque
// background SGR (40-47, 48, 100-107), ensuring the terminal's own canvas
// always shows through on both dark and light profiles (grok-build Theme::terminal).
func assertBandlessCanvas(t *testing.T, label, raw string) {
	t.Helper()
	for rowIdx, line := range strings.Split(raw, "\n") {
		p := ansi.NewParser()
		var state byte
		hasBg := false
		col := 0
		for i := 0; i < len(line); {
			_, cw, n, next := ansi.DecodeSequence(line[i:], state, p)
			seq := line[i : i+n]
			if cw == 0 {
				if ansi.HasCsiPrefix(seq) && strings.HasSuffix(seq, "m") {
					hasBg = trackSGRBg(p.Params(), hasBg)
				}
			} else {
				if hasBg {
					t.Fatalf("%s row %d col %d painted opaque background on %q:\nraw=%q",
						label, rowIdx, col, seq, line)
				}
				col += cw
			}
			state = next
			i += n
		}
	}
}

func trackSGRBg(params ansi.Params, hasBg bool) bool {
	if len(params) == 0 {
		return false
	}
	skip := 0
	for i, p := range params {
		if i > 0 && params[i-1].HasMore() {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		v := p.Param(0)
		switch {
		case v == 0 || v == 49:
			hasBg = false
		case (v >= 40 && v <= 47) || (v >= 100 && v <= 107):
			hasBg = true
		case v == 48:
			hasBg = true
			if !p.HasMore() && i+1 < len(params) {
				switch params[i+1].Param(0) {
				case 5:
					skip = 2
				case 2:
					skip = 4
				}
			}
		case v == 38 || v == 58:
			if !p.HasMore() && i+1 < len(params) {
				switch params[i+1].Param(0) {
				case 5:
					skip = 2
				case 2:
					skip = 4
				}
			}
		}
	}
	return hasBg
}

func TestTerminalNativeThemeIsBandlessAcrossViews(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("WF_TUI_CONFIG", filepath.Join(t.TempDir(), "empty.toml"))

	th := theme.Terminal()
	if th.Bg != "" || th.FG != "" || th.Muted != "" {
		t.Fatalf("terminal theme must keep Bg/FG/Muted unset (Reset): %+v", th)
	}

	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	// 1. Empty dashboard.
	assertBandlessCanvas(t, "empty-dashboard", rawScreen(h))

	// 2. Populated dashboard.
	seedThreeSessions(h)
	h.key("down")
	assertBandlessCanvas(t, "populated-dashboard", rawScreen(h))

	// 3. Empty session view.
	h.m.SelectSession("s1")
	assertBandlessCanvas(t, "empty-session", rawScreen(h))

	// 4. Session with user prompt + markdown assistant reply.
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       map[string]any{"type": "text", "text": "hello world"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": "# Title\nUse `code` and **bold** text.\n```go\nfmt.Println(1)\n```"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 2},
	})
	assertBandlessCanvas(t, "populated-session", rawScreen(h))

	// 5. Help modal over session view.
	h.key("?")
	assertBandlessCanvas(t, "session-help-modal", rawScreen(h))
}
