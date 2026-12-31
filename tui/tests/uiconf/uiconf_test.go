package uiconf_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/keymap"
	"github.com/crayonlu/wonderful/tui/status"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func TestThemeQuantizeProfiles(t *testing.T) {
	base := theme.Terminal()
	if base.Bg != "" || base.FG != "" || base.Muted != "" {
		t.Fatalf("terminal theme must keep Bg/FG/Muted Reset: %+v", base)
	}
	if base.Border == "" || base.Accent == "" || base.Working == "" ||
		base.NeedsInput == "" || base.Success == "" || base.Danger == "" {
		t.Fatalf("terminal theme missing ANSI-16 semantic slot: %+v", base)
	}
	for _, lvl := range []theme.Level{theme.TrueColor, theme.ANSI256, theme.ANSI16} {
		q := theme.Quantize(base, lvl)
		if q != base {
			t.Fatalf("level %d altered named ANSI-16 terminal theme: %+v", lvl, q)
		}
	}
	mono := theme.Quantize(base, theme.Mono)
	if !mono.IsMono() || mono.Accent != "" || mono.Border != "" || mono.Danger != "" {
		t.Fatalf("mono quantize left colours: %+v", mono)
	}
	// Muted uses SGR Faint/DIM rather than a hardcoded gray colour.
	mutedOut := base.Style("muted").Render("hint")
	if !strings.Contains(mutedOut, "\x1b[2m") {
		t.Fatalf("muted style should use SGR dim (2): %q", mutedOut)
	}
	// NO_COLOR disables all ANSI escapes.
	noColor := theme.Detect(func(k string) string {
		if k == "NO_COLOR" {
			return "1"
		}
		return ""
	}, theme.TrueColor)
	if !noColor.IsMono() {
		t.Fatalf("NO_COLOR did not produce Mono theme: %+v", noColor)
	}
}

func TestThemeConfigAndAutoResolve(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	body := "[ui]\ntheme = \"terminal\"\nvim_mode = true\nstatus_line = [\"model\", \"git\", \"connection\"]\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Theme != "terminal" || !cfg.UI.VimMode || len(cfg.UI.StatusLine) != 3 {
		t.Fatalf("loaded config = %+v", cfg)
	}
	if strings.Join(cfg.UI.StatusLine, ",") != "model,git,connection" {
		t.Fatalf("status_line = %v", cfg.UI.StatusLine)
	}

	def, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if def.UI.Theme != "terminal" || def.UI.VimMode || strings.Join(def.UI.StatusLine, ",") != strings.Join(config.DefaultStatusLine, ",") {
		t.Fatalf("defaults = %+v", def)
	}
	missing, err := config.Load(filepath.Join(dir, "absent.toml"))
	if err != nil || missing.UI.Theme != "terminal" {
		t.Fatalf("missing file = %+v err=%v", missing, err)
	}
	bad := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(bad, []byte("[ui\ntheme = "), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(bad); err == nil {
		t.Fatal("malformed TOML was accepted")
	}
}

func TestKeymapContextsAndModesExhaustive(t *testing.T) {
	contexts := []keymap.KeyContext{
		keymap.CtxModal, keymap.CtxAutocomplete, keymap.CtxDashboard,
		keymap.CtxPrompt, keymap.CtxScrollback,
	}
	for _, ctx := range contexts {
		for _, vim := range []bool{false, true} {
			// Global keys in every context/mode.
			if got := keymap.ResolveKey(keymap.KeyStroke{Key: "esc"}, ctx, vim); got != keymap.ActCancel {
				t.Fatalf("ctx=%d vim=%v Esc = %v", ctx, vim, got)
			}
			if got := keymap.ResolveKey(keymap.KeyStroke{Key: "c", ModCtrl: true}, ctx, vim); got != keymap.ActQuit {
				t.Fatalf("ctx=%d vim=%v Ctrl+C = %v", ctx, vim, got)
			}
			if got := keymap.ResolveKey(keymap.KeyStroke{Key: "l", ModCtrl: true}, ctx, vim); got != keymap.ActRedraw {
				t.Fatalf("ctx=%d vim=%v Ctrl+L = %v", ctx, vim, got)
			}
			if got := keymap.ResolveKey(keymap.KeyStroke{Key: "pageup"}, ctx, vim); got != keymap.ActPageUp {
				t.Fatalf("ctx=%d vim=%v PageUp = %v", ctx, vim, got)
			}
			if got := keymap.ResolveKey(keymap.KeyStroke{Key: "pagedown"}, ctx, vim); got != keymap.ActPageDown {
				t.Fatalf("ctx=%d vim=%v PageDown = %v", ctx, vim, got)
			}
			// Letters never navigate in the prompt context.
			for r := 'a'; r <= 'z'; r++ {
				got := keymap.ResolveKey(keymap.KeyStroke{Key: string(r), Rune: r}, keymap.CtxPrompt, vim)
				if got != keymap.ActInsertRune {
					t.Fatalf("CtxPrompt letter %q vim=%v = %v, want ActInsertRune", r, vim, got)
				}
			}
		}
	}

	// Scrollback: Simple letters focus+insert; Vim letters navigate.
	for r := 'a'; r <= 'z'; r++ {
		got := keymap.ResolveKey(keymap.KeyStroke{Key: string(r), Rune: r}, keymap.CtxScrollback, false)
		if got != keymap.ActFocusPromptAndInsert {
			t.Fatalf("Simple scrollback letter %q = %v", r, got)
		}
	}
	vimCases := map[rune]keymap.KeyAction{
		'j': keymap.ActMoveDown, 'k': keymap.ActMoveUp,
		'h': keymap.ActFold, 'l': keymap.ActExpand,
		'H': keymap.ActJumpPrevTurn, 'L': keymap.ActJumpNextTurn,
		'i': keymap.ActFocusPrompt, 'x': keymap.ActFocusPromptAndInsert,
	}
	for r, want := range vimCases {
		if got := keymap.ResolveKey(keymap.KeyStroke{Key: string(r), Rune: r}, keymap.CtxScrollback, true); got != want {
			t.Fatalf("Vim scrollback %q = %v, want %v", r, got, want)
		}
	}
	// Arrow keys work in both modes; Shift+Arrow jumps turns.
	for _, vim := range []bool{false, true} {
		if got := keymap.ResolveKey(keymap.KeyStroke{Key: "up"}, keymap.CtxScrollback, vim); got != keymap.ActMoveUp {
			t.Fatalf("scrollback up vim=%v = %v", vim, got)
		}
		if got := keymap.ResolveKey(keymap.KeyStroke{Key: "up", ModShift: true}, keymap.CtxScrollback, vim); got != keymap.ActJumpPrevTurn {
			t.Fatalf("scrollback Shift+Up vim=%v = %v", vim, got)
		}
	}
	// Modal / autocomplete / dashboard basics.
	modalCases := []struct {
		stroke keymap.KeyStroke
		want   keymap.KeyAction
	}{
		{keymap.KeyStroke{Key: "up"}, keymap.ActMoveUp},
		{keymap.KeyStroke{Key: "down"}, keymap.ActMoveDown},
		{keymap.KeyStroke{Key: "enter"}, keymap.ActSubmit},
		{keymap.KeyStroke{Key: "tab"}, keymap.ActTab},
	}
	for _, c := range modalCases {
		for _, ctx := range []keymap.KeyContext{keymap.CtxModal, keymap.CtxAutocomplete, keymap.CtxDashboard} {
			if got := keymap.ResolveKey(c.stroke, ctx, false); got != c.want {
				t.Fatalf("ctx=%d stroke=%+v = %v, want %v", ctx, c.stroke, got, c.want)
			}
		}
	}
	// Prompt Enter submits; Shift/Alt+Enter insert a newline; Ctrl+U clears.
	if got := keymap.ResolveKey(keymap.KeyStroke{Key: "enter"}, keymap.CtxPrompt, false); got != keymap.ActSubmit {
		t.Fatalf("prompt Enter = %v", got)
	}
	if got := keymap.ResolveKey(keymap.KeyStroke{Key: "enter", ModShift: true}, keymap.CtxPrompt, false); got != keymap.ActNewline {
		t.Fatalf("prompt Shift+Enter = %v", got)
	}
	if got := keymap.ResolveKey(keymap.KeyStroke{Key: "u", ModCtrl: true}, keymap.CtxPrompt, false); got != keymap.ActClearLine {
		t.Fatalf("prompt Ctrl+U = %v", got)
	}
}

func TestStatusLineOverflowDropsLowPriorityFirst(t *testing.T) {
	st := status.State{
		Model:          strings.Repeat("very-long-model-name-", 3),
		ContextPercent: 34,
		CWD:            "/Users/someone/a-rather-long-directory-name-for-tests",
		GitBranch:      "feature/some-very-long-branch-name",
		TurnElapsed:    12 * 1e9,
		SessionName:    "a session title that is quite long indeed",
		ConnState:      "ready",
	}
	items := []status.Item{status.ItemModel, status.ItemContext, status.ItemCWD, status.ItemGit, status.ItemTurnTimer, status.ItemSessionName}
	for _, w := range []int{20, 60, 100} {
		out := status.RenderStatusLine(items, st, w)
		if strings.Contains(out, "\n") {
			t.Fatalf("width %d: status line has a newline: %q", w, out)
		}
		if got := textutil.Width(out); got > w {
			t.Fatalf("width %d: status line width %d: %q", w, got, out)
		}
		if !strings.Contains(out, "ctx") {
			t.Fatalf("width %d: context item was dropped before lower-priority items: %q", w, out)
		}
		if strings.Contains(out, "git:") {
			t.Fatalf("width %d: git should be dropped first: %q", w, out)
		}
	}
	if !status.ContextAlarm(status.State{ContextPercent: 85}) {
		t.Fatal("85% context did not alarm")
	}
	if status.ContextAlarm(status.State{ContextPercent: 34}) {
		t.Fatal("34% context alarmed")
	}

	// Connection badge survives every width and is shown first.
	st.ConnState = "reconnecting"
	for _, w := range []int{10, 20, 60} {
		out := status.RenderStatusLine(items, st, w)
		if !strings.Contains(out, "recon") {
			t.Fatalf("width %d: connection badge missing: %q", w, out)
		}
		if w >= 20 && !strings.Contains(out, "reconnecting") {
			t.Fatalf("width %d: connection badge truncated too early: %q", w, out)
		}
		if !strings.HasPrefix(out, "[") {
			t.Fatalf("width %d: connection badge not first: %q", w, out)
		}
		if got := textutil.Width(out); got > w {
			t.Fatalf("width %d: width %d: %q", w, got, out)
		}
	}
}

func TestStatusLineGoldenWithAndWithoutGit(t *testing.T) {
	dir := filepath.Join("..", "testdata", "uiconf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	st := status.State{
		Model: "qiniu/conatus-free", ContextPercent: 42, CWD: "/Users/dev/projects/wonderful",
		GitBranch: "main", TurnElapsed: 3 * 1e9, SessionName: "TUI build", ConnState: "ready",
	}
	items := []status.Item{status.ItemModel, status.ItemContext, status.ItemCWD, status.ItemGit, status.ItemTurnTimer, status.ItemSessionName}
	withGit := status.RenderStatusLine(items, st, 80) + "\n"
	noGitState := st
	noGitState.GitBranch = ""
	noGit := status.RenderStatusLine(items, noGitState, 80) + "\n"
	cases := []struct{ name, got string }{
		{"status_with_git_80.golden", withGit},
		{"status_no_git_80.golden", noGit},
	}
	for _, c := range cases {
		p := filepath.Join(dir, c.name)
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(p, []byte(c.got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
		}
		if string(want) != c.got {
			t.Fatalf("golden mismatch %s:\nwant %q\ngot  %q", c.name, string(want), c.got)
		}
	}
	if !strings.Contains(withGit, "git:main") || strings.Contains(noGit, "git:") {
		t.Fatalf("git presence wrong: with=%q without=%q", withGit, noGit)
	}
	_ = fmt.Sprintf
}
