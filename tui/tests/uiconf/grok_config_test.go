package uiconf_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/config"
)

func writeTempFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadMergedGrokPrecedenceAndVimKeys(t *testing.T) {
	mainCfg := writeTempFile(t, "config.toml", `
[keys]
vim = "nav"
[ui]
theme = "dark"
compact_mode = true
follow_up_behavior = "queue"
`)
	tuiCfg := writeTempFile(t, "tui.toml", `
[ui]
theme = "light"
double_escape = "rewind"
`)
	cfg, err := config.LoadMerged(tuiCfg, mainCfg, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Theme != "light" || !cfg.UI.ThemeExplicit {
		t.Fatalf("tui.toml theme override lost: %+v", cfg.UI)
	}
	if cfg.KeysVim != "nav" || cfg.UI.Vim != "nav" || !cfg.UI.VimMode {
		t.Fatalf("keys.vim=nav not applied: %+v", cfg.UI)
	}
	if !cfg.UI.CompactMode || cfg.UI.FollowUpBehavior != "queue" || cfg.UI.DoubleEscape != "rewind" {
		t.Fatalf("merged flags wrong: %+v", cfg.UI)
	}

	// Legacy ui.vim_mode in a higher layer overrides lower-layer keys.vim.
	tuiLegacy := writeTempFile(t, "legacy.toml", "[ui]\nvim_mode = false\n")
	legacy, err := config.LoadMerged(tuiLegacy, mainCfg, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if legacy.UI.Vim != "off" || legacy.UI.VimMode {
		t.Fatalf("legacy vim_mode=false did not override nav: %+v", legacy.UI)
	}

	// Same file: keys.vim wins over ui.vim_mode.
	same := writeTempFile(t, "same.toml", "[ui]\nvim_mode = true\n[keys]\nvim = \"all\"\n")
	got, err := config.Load(same)
	if err != nil {
		t.Fatal(err)
	}
	if got.UI.Vim != "all" || !got.UI.VimMode {
		t.Fatalf("keys.vim=all did not win: %+v", got.UI)
	}

	// Env overrides file values and clamps numeric ranges.
	envCfg, err := config.LoadMerged(tuiCfg, mainCfg, func(k string) string {
		return map[string]string{
			"WF_KEYS_VIM":     "all",
			"WF_THEME":        "mono",
			"WF_SCROLL_LINES": "99",
			"WF_SCROLL_SPEED": "0",
			"WF_COMPACT_MODE": "false",
		}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if envCfg.UI.Theme != "mono" || envCfg.UI.Vim != "all" || envCfg.UI.ScrollLines != 10 ||
		envCfg.UI.ScrollSpeed != 1 || envCfg.UI.CompactMode {
		t.Fatalf("env overrides wrong: %+v", envCfg.UI)
	}
}

func TestStatusLineArrayTableAndErrors(t *testing.T) {
	arr, err := config.Load(writeTempFile(t, "arr.toml", "[ui]\nstatus_line = [\"model\", \"git\"]\n"))
	if err != nil || !arr.UI.StatusLineExplicit || strings.Join(arr.UI.StatusLine, ",") != "model,git" {
		t.Fatalf("legacy array broken: %+v err=%v", arr.UI, err)
	}
	cmdCfg, err := config.Load(writeTempFile(t, "cmd.toml", `
[ui.status_line]
type = "command"
command = "echo hi"
padding = 40
refresh_interval = 15
`))
	if err != nil {
		t.Fatal(err)
	}
	if cmdCfg.UI.StatusLineType != "command" || cmdCfg.UI.StatusLineCommand != "echo hi" ||
		cmdCfg.UI.StatusLinePadding != 16 || cmdCfg.UI.StatusLineRefreshSec != 15 {
		t.Fatalf("status_line command table = %+v", cmdCfg.UI)
	}
	dis, err := config.Load(writeTempFile(t, "dis.toml", "[ui.status_line]\ntype = \"off\"\n"))
	if err != nil || dis.UI.StatusLineType != "disabled" {
		t.Fatalf("disabled alias failed: %+v err=%v", dis.UI, err)
	}
	if _, err := config.Load(writeTempFile(t, "bad.toml", "[ui]\nstatus_line = 123\n")); err == nil ||
		!strings.Contains(err.Error(), "WF0828") {
		t.Fatalf("invalid status_line accepted: %v", err)
	}
}

func TestResolveThemeAutoDarkLightAndMono(t *testing.T) {
	ui := config.UI{Theme: "auto"}
	dark := config.ResolveTheme(ui, func(k string) string {
		if k == "WF_APPEARANCE" {
			return "dark"
		}
		if k == "COLORTERM" {
			return "truecolor"
		}
		return ""
	})
	if dark.Name != "dark" || dark.IsMono() {
		t.Fatalf("auto dark resolved wrong: %+v", dark)
	}
	light := config.ResolveTheme(ui, func(k string) string {
		if k == "WF_APPEARANCE" {
			return "light"
		}
		if k == "TERM" {
			return "xterm-256color"
		}
		return ""
	})
	if light.Name != "light" || light.Accent != "4" {
		t.Fatalf("auto light resolved wrong: %+v", light)
	}
	monoAuto := config.ResolveTheme(config.UI{Theme: "auto", AutoDarkTheme: "mono"}, func(k string) string {
		if k == "WF_APPEARANCE" {
			return "dark"
		}
		return ""
	})
	if !monoAuto.IsMono() {
		t.Fatalf("auto_dark_theme=mono ignored: %+v", monoAuto)
	}
	nc := config.ResolveTheme(config.UI{Theme: "dark"}, func(k string) string {
		if k == "NO_COLOR" {
			return "1"
		}
		return ""
	})
	if !nc.IsMono() {
		t.Fatalf("NO_COLOR did not force mono: %+v", nc)
	}
}
