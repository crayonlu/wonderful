package diffview_test

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/diffview"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func TestDiffReconstructsNewTextAndCounts(t *testing.T) {
	vocab := []string{"alpha", "beta", "gamma", "中文行", "", "delta 42", "  indented", "x"}
	rng := rand.New(rand.NewSource(99))

	check := func(oldText, newText string) {
		t.Helper()
		lines := diffview.ComputeLines(oldText, newText)
		hunks, added, removed := diffview.BuildHunks(lines, diffview.ContextLines)
		_ = hunks
		// Counts must match the actual kind counts.
		addCount, delCount := 0, 0
		var rebuilt []string
		oldNo, newNo := 1, 1
		for _, l := range lines {
			switch l.Kind {
			case diffview.DiffAdd:
				addCount++
				if l.OldNo != 0 {
					t.Fatalf("add line has OldNo=%d", l.OldNo)
				}
				if l.NewNo != newNo {
					t.Fatalf("add line NewNo=%d, want %d", l.NewNo, newNo)
				}
				newNo++
				rebuilt = append(rebuilt, l.Text)
			case diffview.DiffDel:
				delCount++
				if l.NewNo != 0 {
					t.Fatalf("del line has NewNo=%d", l.NewNo)
				}
				if l.OldNo != oldNo {
					t.Fatalf("del line OldNo=%d, want %d", l.OldNo, oldNo)
				}
				oldNo++
			default:
				if l.OldNo != oldNo || l.NewNo != newNo {
					t.Fatalf("equal line numbers = (%d,%d), want (%d,%d)", l.OldNo, l.NewNo, oldNo, newNo)
				}
				oldNo++
				newNo++
				rebuilt = append(rebuilt, l.Text)
			}
		}
		if added != addCount || removed != delCount {
			t.Fatalf("counts = (+%d -%d), want (+%d -%d)", added, removed, addCount, delCount)
		}
		want := strings.TrimSuffix(newText, "\n")
		if got := strings.Join(rebuilt, "\n"); got != want {
			t.Fatalf("reconstruction mismatch:\nold=%q\nnew=%q\ngot=%q\nwant=%q", oldText, newText, got, want)
		}
	}

	// Fixed edge cases: empty, no trailing newline, all delete, all insert.
	check("", "")
	check("", "a\nb\nc")
	check("a\nb\nc", "")
	check("x", "y")
	check("a\nb", "a\nb\nc\nd")
	check("a\nb\nc\nd", "a\nd")
	check("中文\n第二行\n", "中文\n第二行改\n")

	for i := 0; i < 200; i++ {
		nOld := rng.Intn(12)
		nNew := rng.Intn(12)
		var oldLines, newLines []string
		for j := 0; j < nOld; j++ {
			oldLines = append(oldLines, vocab[rng.Intn(len(vocab))])
		}
		for j := 0; j < nNew; j++ {
			newLines = append(newLines, vocab[rng.Intn(len(vocab))])
		}
		oldText := strings.Join(oldLines, "\n")
		newText := strings.Join(newLines, "\n")
		if rng.Intn(2) == 0 && oldText != "" {
			oldText += "\n"
		}
		if rng.Intn(2) == 0 && newText != "" {
			newText += "\n"
		}
		check(oldText, newText)
	}
}

func numberedLines(n int) ([]string, string) {
	lines := make([]string, n)
	for i := 0; i < n; i++ {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	return lines, strings.Join(lines, "\n")
}

func TestDiffContextThreeLinesAndHunkMerge(t *testing.T) {
	base, oldText := numberedLines(20)

	changed := func(idx ...int) string {
		mut := append([]string(nil), base...)
		for _, i := range idx {
			mut[i-1] = fmt.Sprintf("line %d CHANGED", i)
		}
		return strings.Join(mut, "\n")
	}

	// Two changes 10 lines apart: separate hunks with 3-line contexts.
	lines := diffview.ComputeLines(oldText, changed(5, 15))
	hunks, added, removed := diffview.BuildHunks(lines, diffview.ContextLines)
	if len(hunks) != 2 {
		t.Fatalf("hunks for changes at 5 and 15 = %d, want 2", len(hunks))
	}
	if added != 2 || removed != 2 {
		t.Fatalf("counts = (+%d -%d), want (+2 -2)", added, removed)
	}
	first := hunks[0]
	if first[0].Text != "line 2" || first[len(first)-1].Text != "line 8" {
		t.Fatalf("hunk 1 context = %q..%q, want line 2..line 8", first[0].Text, first[len(first)-1].Text)
	}
	second := hunks[1]
	if second[0].Text != "line 12" || second[len(second)-1].Text != "line 18" {
		t.Fatalf("hunk 2 context = %q..%q, want line 12..line 18", second[0].Text, second[len(second)-1].Text)
	}

	// Overlapping contexts (changes at 5 and 10): merged into one hunk.
	lines = diffview.ComputeLines(oldText, changed(5, 10))
	hunks, _, _ = diffview.BuildHunks(lines, diffview.ContextLines)
	if len(hunks) != 1 {
		t.Fatalf("overlapping contexts produced %d hunks, want 1", len(hunks))
	}

	// Adjacent contexts (changes at 5 and 12: spans 2..8 and 9..15): merged.
	lines = diffview.ComputeLines(oldText, changed(5, 12))
	hunks, _, _ = diffview.BuildHunks(lines, diffview.ContextLines)
	if len(hunks) != 1 {
		t.Fatalf("adjacent contexts produced %d hunks, want 1", len(hunks))
	}
}

func TestDiffCardGolden(t *testing.T) {
	oldText := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n\treturn\n}\n"
	newText := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"你好世界\")\n\treturn\n}\n"
	card := diffview.ComputeCard("main.go", oldText, newText, time.Second)
	if card.TimedOut || card.Added != 3 || card.Removed != 1 {
		t.Fatalf("card stats = +%d -%d timedOut=%v, want +3 -1", card.Added, card.Removed, card.TimedOut)
	}
	out := strings.Join(diffview.RenderDiffCard(card, 60, theme.Terminal()), "\n") + "\n"
	for _, l := range strings.Split(out, "\n") {
		if w := textutil.Width(l); w > 60 {
			t.Fatalf("rendered diff line wider than 60 (%d): %q", w, l)
		}
	}

	dir := filepath.Join("..", "testdata", "diffview")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "card_60.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing golden %s (run with UPDATE_GOLDEN=1): %v", p, err)
	}
	if string(want) != out {
		t.Fatalf("diff card golden mismatch:\n--- want ---\n%s\n--- got ---\n%s", want, out)
	}
}

func TestDiffCardOverlongLineTruncated(t *testing.T) {
	long := strings.Repeat("很长的行", 60)
	card := diffview.ComputeCard("a.txt", "short", long, time.Second)
	for _, l := range diffview.RenderDiffCard(card, 60, theme.Terminal()) {
		if w := textutil.Width(l); w > 60 {
			t.Fatalf("overlong diff line not truncated: width %d %q", w, l)
		}
	}
}

func TestLargeDiffDoesNotBlockRender(t *testing.T) {
	// Two ~20 MB texts must be rejected instantly by the size guard.
	line := "some long line of text for a large diff test 中文 0123456789\n"
	n := (20 << 20) / len(line)
	oldText := strings.Repeat(line, n)
	newText := strings.Repeat("other "+line, n)

	start := time.Now()
	card := diffview.ComputeCard("huge.txt", oldText, newText, 500*time.Millisecond)
	elapsed := time.Since(start)
	if !card.TimedOut {
		t.Fatalf("20MB diff did not time out")
	}
	if elapsed > time.Second {
		t.Fatalf("large diff guard took %v, want near-immediate", elapsed)
	}

	// Rendering a TimedOut card is a constant-time placeholder.
	start = time.Now()
	var lines []string
	const iters = 100
	for i := 0; i < iters; i++ {
		lines = diffview.RenderDiffCard(card, 80, theme.Terminal())
	}
	avg := time.Since(start) / iters
	if avg > 2*time.Millisecond {
		t.Fatalf("render of a timed-out card averaged %v, want < 2ms", avg)
	}
	if len(lines) == 0 || !strings.Contains(strings.Join(lines, "\n"), "too large") {
		t.Fatalf("timed-out placeholder missing: %v", lines)
	}

	// Computing cards render a placeholder immediately as well.
	comp := diffview.DiffCard{Path: "x.go", Computing: true}
	out := diffview.RenderDiffCard(comp, 50, theme.Terminal())
	if len(out) != 1 || !strings.Contains(out[0], "computing") {
		t.Fatalf("computing placeholder = %v", out)
	}
}
