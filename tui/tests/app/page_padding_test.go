package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func TestOuterHPadConfigParsingAndEnv(t *testing.T) {
	def, err := config.Load("")
	if err != nil || def.UI.OuterHPad != -1 || def.UI.MaxContentWidth != 128 {
		t.Fatalf("defaults = %+v err=%v", def.UI, err)
	}
	p := filepath.Join(t.TempDir(), "pad.toml")
	if err := os.WriteFile(p, []byte("[ui]\nouter_hpad = 1\nmax_content_width = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil || cfg.UI.OuterHPad != 1 || cfg.UI.MaxContentWidth != 0 {
		t.Fatalf("file values = %+v err=%v", cfg.UI, err)
	}
	merged, err := config.LoadMerged("", p, func(k string) string {
		if k == "WF_OUTER_HPAD" {
			return "3"
		}
		return ""
	})
	if err != nil || merged.UI.OuterHPad != 3 {
		t.Fatalf("env WF_OUTER_HPAD override failed: %+v err=%v", merged.UI, err)
	}
}

func TestOuterHPadAndMaxContentWidthLayout(t *testing.T) {
	findComposerBorderCols := func(t *testing.T, h *harness) (int, int) {
		t.Helper()
		for _, l := range strings.Split(h.screen(), "\n") {
			if strings.Contains(l, "╭") {
				return textutil.Width(l[:strings.Index(l, "╭")]), textutil.Width(l[:strings.LastIndex(l, "╮")])
			}
		}
		return -1, -1
	}

	// Default: on 180 cols content centers in 128 columns -> left margin 26.
	h := newHarness(t, nil)
	h.ready()
	_, _ = h.m.Update(tea.WindowSizeMsg{Width: 180, Height: 32})
	left, right := findComposerBorderCols(t, h)
	if left != 26 || right != 26+128-1 {
		t.Fatalf("default 180-col composer borders = %d..%d, want 26..153", left, right)
	}

	// outer_hpad = 1 alone overrides 128 centered cap -> margins exactly 1 cell.
	h.writeConfig("[ui]\nouter_hpad = 1\n")
	h.rebuild()
	h.ready()
	_, _ = h.m.Update(tea.WindowSizeMsg{Width: 180, Height: 32})
	left, right = findComposerBorderCols(t, h)
	if left != 1 || right != 178 {
		t.Fatalf("outer_hpad=1 composer borders = %d..%d, want 1..178", left, right)
	}

	// outer_hpad = 2 + max_content_width = 160 on 200 cols -> centered 160 wide, >=2 gutter.
	h.writeConfig("[ui]\nouter_hpad = 2\nmax_content_width = 160\n")
	h.rebuild()
	h.ready()
	_, _ = h.m.Update(tea.WindowSizeMsg{Width: 200, Height: 32})
	left, right = findComposerBorderCols(t, h)
	if left != 20 || right != 179 {
		t.Fatalf("outer_hpad=2 max_content=160 borders = %d..%d, want 20..179", left, right)
	}
}

func TestSlashPaletteUnframedRulesAlignWithComposer(t *testing.T) {
	h := newHarness(t, nil)
	h.ready()
	_, _ = h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	seedSession(h, "s1", "pal-align", "/tmp", "idle")
	h.m.SelectSession("s1")
	h.runes("/")

	lines := strings.Split(h.screen(), "\n")
	selIdx := findRow(h.screen(), "❯ /compact")
	if selIdx <= 0 {
		t.Fatalf("selected slash row not found:\n%s", h.screen())
	}
	topRuleIdx := selIdx - 1 // selected first item sits directly below top rule
	compTop := -1
	for i := selIdx; i < len(lines); i++ {
		if strings.Contains(lines[i], "╭") {
			compTop = i
			break
		}
	}
	if compTop < 0 || topRuleIdx < 0 {
		t.Fatalf("palette rule rows not found:\n%s", h.screen())
	}

	compLine := lines[compTop]
	compLeftCol := textutil.Width(compLine[:strings.Index(compLine, "╭")])
	compRightCol := textutil.Width(compLine[:strings.Index(compLine, "╮")])

	// Bottom palette rule sits immediately above composer top and spans exact box width.
	bottomRule := lines[compTop-1]
	bRunes := []rune(strings.TrimSpace(bottomRule))
	if len(bRunes) != compRightCol-compLeftCol+1 {
		t.Fatalf("bottom rule length %d != composer width %d:\n%q", len(bRunes), compRightCol-compLeftCol+1, bottomRule)
	}
	bLeftCol := textutil.Width(bottomRule[:strings.Index(bottomRule, "─")])
	if bLeftCol != compLeftCol {
		t.Fatalf("bottom rule left col %d != composer left col %d:\n%q", bLeftCol, compLeftCol, bottomRule)
	}

	// Top rule ends with match count + "─".
	topRule := lines[topRuleIdx]
	trTrim := strings.TrimRight(topRule, " ")
	runes := []rune(trTrim)
	if len(runes) < 3 || runes[len(runes)-1] != '─' || runes[len(runes)-2] < '0' || runes[len(runes)-2] > '9' {
		t.Fatalf("top rule missing match count suffix (...N─): %q", topRule)
	}
}
