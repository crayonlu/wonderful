package app_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func setupCaretSession(t *testing.T, width, height int) *harness {
	t.Helper()
	h := newHarness(t, nil)
	h.ready()
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	seedSession(h, "s1", "caret-resize", "/tmp", "idle")
	h.m.SelectSession("s1")
	return h
}

func locateDisplayedCell(t *testing.T, screen, rowNeedle, target string) (int, int) {
	t.Helper()
	row := findRow(screen, rowNeedle)
	if row < 0 {
		t.Fatalf("row containing %q not found on screen:\n%s", rowNeedle, screen)
	}
	line := strings.Split(screen, "\n")[row]
	col := displayColOf(line, target)
	if col < 0 {
		t.Fatalf("target %q not found on row %d (%q):\n%s", target, row, line, screen)
	}
	return col, row
}

func TestMultilineCJKClickAfterResizeBoxed(t *testing.T) {
	h := setupCaretSession(t, 100, 30)
	h.runes("第一行甲乙")
	keyPress(h, altEnter())
	h.runes("第二行丙丁")
	keyPress(h, altEnter())
	h.runes("第三行戊己")

	// Ultra-wide resize shifts outer layoutPad to centered 128-col canvas.
	h.m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	x, y := locateDisplayedCell(t, h.screen(), "第一行甲乙", "甲")
	clickAt(h, x, y)
	h.runes("A")
	want := "第一行A甲乙\n第二行丙丁\n第三行戊己"
	if got := h.m.State().Sessions["s1"].Draft; got != want {
		t.Fatalf("after ultra-wide resize click on line 1 left cell of 甲: got %q, want %q", got, want)
	}

	// Narrow resize drops outer layoutPad to 0; click right cell of wide rune 丙.
	h.m.Update(tea.WindowSizeMsg{Width: 44, Height: 20})
	x, y = locateDisplayedCell(t, h.screen(), "第二行丙丁", "丙")
	clickAt(h, x+1, y)
	h.runes("B")
	want = "第一行A甲乙\n第二行丙B丁\n第三行戊己"
	if got := h.m.State().Sessions["s1"].Draft; got != want {
		t.Fatalf("after narrow resize click on line 2 right cell of 丙: got %q, want %q", got, want)
	}

	// Tight width reduces composerInnerPad from 2 to 1; click past line 3 end.
	h.m.Update(tea.WindowSizeMsg{Width: 22, Height: 18})
	x, y = locateDisplayedCell(t, h.screen(), "第三行戊己", "己")
	clickAt(h, x+3, y)
	h.runes("C")
	want = "第一行A甲乙\n第二行丙B丁\n第三行戊己C"
	if got := h.m.State().Sessions["s1"].Draft; got != want {
		t.Fatalf("after tight resize click past end of line 3: got %q, want %q", got, want)
	}
}

func TestMultilineCJKClickAfterResizeShortUnboxed(t *testing.T) {
	h := setupCaretSession(t, 100, 30)
	h.runes("你好世界")

	// Short height triggers plain unboxed composer fallback on a wide canvas.
	h.m.Update(tea.WindowSizeMsg{Width: 160, Height: 5})
	screen := h.screen()
	x, y := locateDisplayedCell(t, screen, "你好世界", "世")
	clickAt(h, x, y)
	h.runes("X")
	want := "你好X世界"
	if got := h.m.State().Sessions["s1"].Draft; got != want {
		t.Fatalf("short unboxed 160x5 click at displayed 世 (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
	}
}

func TestMultilineCJKClickInVerticallyScrolledComposerAfterResize(t *testing.T) {
	h := setupCaretSession(t, 100, 30)
	lines := []string{"一甲乙", "二丙丁", "三戊己", "四庚辛", "五壬癸"}
	for i, line := range lines {
		if i > 0 {
			keyPress(h, altEnter())
		}
		h.runes(line)
	}

	// Resize while 5-line draft exceeds composerMaxLines (4), scrolling line 1 off top.
	h.m.Update(tea.WindowSizeMsg{Width: 70, Height: 20})
	screen := h.screen()
	if strings.Contains(screen, "一甲乙") {
		t.Fatalf("expected line 1 to scroll above 4-line composer window:\n%s", screen)
	}
	x, y := locateDisplayedCell(t, screen, "四庚辛", "辛")
	clickAt(h, x, y)
	h.runes("X")
	want := "一甲乙\n二丙丁\n三戊己\n四庚X辛\n五壬癸"
	if got := h.m.State().Sessions["s1"].Draft; got != want {
		t.Fatalf("vertically scrolled composer click at displayed 辛 (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
	}
}

func TestCaretMidStringClickAndEdit(t *testing.T) {
	t.Run("session_cross_line_mid_string_edit", func(t *testing.T) {
		h := setupCaretSession(t, 100, 30)
		h.runes("甲乙丙丁")
		keyPress(h, altEnter())
		h.runes("戊己庚辛")

		x, y := locateDisplayedCell(t, h.screen(), "甲乙丙丁", "丙")
		clickAt(h, x, y)
		h.runes("中")
		navKey(h, tea.KeyDelete)
		h.key("backspace")
		h.runes("新")

		want := "甲乙新丁\n戊己庚辛"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("mid-string insert/delete/backspace: got %q, want %q", got, want)
		}
		if screen := h.screen(); !strings.Contains(screen, "甲乙新▏丁") {
			t.Fatalf("expected caret rendered mid-string as 甲乙新▏丁:\n%s", screen)
		}
	})

	t.Run("session_click_right_of_caret_cjk", func(t *testing.T) {
		h := setupCaretSession(t, 100, 30)
		h.runes("你好世界甲乙")
		for range 5 {
			navKey(h, tea.KeyLeft)
		}
		screen := h.screen()
		if !strings.Contains(screen, "你▏好世界甲乙") {
			t.Fatalf("setup: expected caret after 你:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "你▏好世界甲乙", "世")
		clickAt(h, x, y)
		h.runes("Z")
		want := "你好Z世界甲乙"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("click displayed 世 right of mid-string caret (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
		}
	})

	t.Run("session_click_right_of_caret_ascii_delete", func(t *testing.T) {
		h := setupCaretSession(t, 100, 30)
		h.runes("abcdef")
		for range 4 {
			navKey(h, tea.KeyLeft)
		}
		screen := h.screen()
		if !strings.Contains(screen, "ab▏cdef") {
			t.Fatalf("setup: expected ab▏cdef:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "ab▏cdef", "e")
		clickAt(h, x, y)
		navKey(h, tea.KeyDelete)
		want := "abcdf"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("click displayed e right of caret (%d,%d) + Delete: got %q, want %q\n%s", x, y, got, want, screen)
		}
	})

	t.Run("dashboard_click_right_of_caret_cjk", func(t *testing.T) {
		h := newHarness(t, nil)
		h.ready()
		h.m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		h.runes("你好世界甲乙")
		for range 5 {
			navKey(h, tea.KeyLeft)
		}
		screen := h.screen()
		if !strings.Contains(screen, "你▏好世界甲乙") {
			t.Fatalf("setup: expected dashboard caret after 你:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "你▏好世界甲乙", "世")
		clickAt(h, x, y)
		h.runes("Z")
		after := h.screen()
		if !strings.Contains(after, "你好Z▏世界甲乙") {
			t.Fatalf("dashboard click displayed 世 right of caret (%d,%d): want 你好Z▏世界甲乙\n%s", x, y, after)
		}
	})
}

func TestLongLineHorizontalScrollClickAndEdit(t *testing.T) {
	t.Run("focused_tail_scrolled_ascii", func(t *testing.T) {
		h := setupCaretSession(t, 30, 20)
		h.runes("0123456789abcdefghijklmnopqrstuvwxyz")
		screen := h.screen()
		if strings.Contains(screen, "01234") {
			t.Fatalf("expected long ASCII line head scrolled off:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "mnopqrstuvwxyz▏", "p")
		clickAt(h, x, y)
		h.runes("*")
		want := "0123456789abcdefghijklmno*pqrstuvwxyz"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("tail-scrolled ASCII click at displayed p (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
		}
	})

	t.Run("focused_tail_scrolled_cjk", func(t *testing.T) {
		h := setupCaretSession(t, 30, 20)
		h.runes("一二三四五六七八九十甲乙丙丁戊己庚辛")
		screen := h.screen()
		if strings.Contains(screen, "一二三") {
			t.Fatalf("expected long CJK line head scrolled off:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "丙丁戊己庚辛▏", "丙")
		clickAt(h, x, y)
		h.runes("X")
		want := "一二三四五六七八九十甲乙X丙丁戊己庚辛"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("tail-scrolled CJK click at displayed 丙 (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
		}
	})

	t.Run("focused_mid_string_scrolled_click_right_of_caret", func(t *testing.T) {
		h := setupCaretSession(t, 34, 20)
		h.runes("0123456789abcdefghijklmnopqrstuvwxyz")
		navKey(h, tea.KeyHome)
		for range 8 {
			navKey(h, tea.KeyRight)
		}
		screen := h.screen()
		if !strings.Contains(screen, "01234567▏89abcd") {
			t.Fatalf("setup: expected long line with mid-string caret:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "01234567▏89abcd", "c")
		clickAt(h, x, y)
		h.runes("*")
		want := "0123456789ab*cdefghijklmnopqrstuvwxyz"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("mid-string long line click at displayed c (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
		}
	})

	t.Run("unfocused_long_cjk_click_places_caret_at_displayed_head_rune", func(t *testing.T) {
		h := setupCaretSession(t, 30, 20)
		h.runes("一二三四五六七八九十甲乙丙丁戊己庚辛")
		h.key("esc") // unfocus composer so display resets to head of long line
		screen := h.screen()
		if !strings.Contains(screen, "一二三四五") {
			t.Fatalf("setup: expected unfocused long CJK line head visible:\n%s", screen)
		}
		x, y := locateDisplayedCell(t, screen, "一二三四五", "三")
		clickAt(h, x, y)
		h.runes("X")
		want := "一二X三四五六七八九十甲乙丙丁戊己庚辛"
		if got := h.m.State().Sessions["s1"].Draft; got != want {
			t.Fatalf("unfocused long CJK click at displayed 三 (%d,%d): got %q, want %q\n%s", x, y, got, want, screen)
		}
	})
}
