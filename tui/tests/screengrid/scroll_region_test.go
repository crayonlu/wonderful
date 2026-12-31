package screengrid_test

import (
	"fmt"
	"testing"

	"github.com/crayonlu/wonderful/tui/screengrid"
)

// TestScreenGridScrollRegionAndSU verifies DECSTBM, CSI S/T and CSI X operate
// only inside the active scroll region (issue 0857, AC-0857-1).
func TestScreenGridScrollRegionAndSU(t *testing.T) {
	g := screengrid.New(10, 6)
	// Fill six distinct rows; rows 0 and 5 must never move while the scroll
	// region is [2,4] (1-based 2;4).
	for r := 0; r < 6; r++ {
		fmt.Fprintf(g, "\x1b[%d;1Hrow%d", r+1, r)
	}
	g.Write([]byte("\x1b[2;4r")) // DECSTBM
	g.Write([]byte("\x1b[S"))    // SU 1
	assertLines(t, g, []string{"row0", "row2", "row3", "", "row4", "row5"}, "after CSI S")

	// CSI T (SD) reverses the scroll inside the same region.
	g.Write([]byte("\x1b[2T"))
	assertLines(t, g, []string{"row0", "", "", "row2", "row4", "row5"}, "after CSI T")

	// LF at the bottom margin scrolls only the region and keeps the cursor there.
	g.Write([]byte("\x1b[4;1Hbottom\r\nnext"))
	assertLines(t, g, []string{"row0", "", "bottom", "next", "row4", "row5"}, "after LF at bottom margin")

	// CSI X erases n cells at the cursor without moving the cursor.
	g.Write([]byte("\x1b[3;1Habcdef\x1b[1;3H\x1b[3X"))
	assertLines(t, g, []string{"ro", "", "abcdef", "next", "row4", "row5"}, "after CSI X")
	g.Write([]byte("Z"))
	assertLines(t, g, []string{"roZ", "", "abcdef", "next", "row4", "row5"}, "after writing post-CSI X")

	// Resetting DECSTBM restores full-screen scrolling for CSI S.
	g.Write([]byte("\x1b[r\x1b[S"))
	assertLines(t, g, []string{"", "abcdef", "next", "row4", "row5", ""}, "after DECSTBM reset + CSI S")
}

// TestScreenGridReverseIndexAndIndex verifies ESC M / ESC D move the cursor
// and scroll only at the active region margins (issue 0868).
func TestScreenGridReverseIndexAndIndex(t *testing.T) {
	g := screengrid.New(8, 4)
	g.Write([]byte("\x1b[1;1HAAAA\x1b[2;1HBBBB\x1b[3;1HCCCC\x1b[4;1HDDDD"))
	g.Write([]byte("\x1b[3;1H\x1bMXX"))
	assertLines(t, g, []string{"AAAA", "XXBB", "CCCC", "DDDD"}, "after RI from row 3")

	g.Write([]byte("\x1b[2;1H\x1bDYY"))
	assertLines(t, g, []string{"AAAA", "XXBB", "YYCC", "DDDD"}, "after IND from row 2")

	g.Write([]byte("\x1b[1;1H\x1bMZZ"))
	assertLines(t, g, []string{"ZZ", "AAAA", "XXBB", "YYCC"}, "after RI at top margin")
}

func assertLines(t *testing.T, g *screengrid.Grid, want []string, stage string) {
	t.Helper()
	got := g.Lines()
	if len(got) != len(want) {
		t.Fatalf("%s: %d rows, want %d\nscreen:\n%s", stage, len(got), len(want), g.Text())
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: row %d = %q, want %q\nscreen:\n%s", stage, i, got[i], want[i], g.Text())
		}
	}
}
