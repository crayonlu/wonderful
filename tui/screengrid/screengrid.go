// Package screengrid interprets a narrow ANSI subset into a virtual terminal
// character grid for PTY assertions (issue 0831). It is a test helper, not a
// renderer: it understands cursor positioning, erase, CR/LF, tabs and auto-wrap,
// and skips SGR colour sequences.
package screengrid

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Grid is a cols x rows character matrix with a cursor.
type Grid struct {
	mu   sync.Mutex
	cols int
	rows int
	cell [][]rune
	cx   int
	cy   int
	// pending holds an incomplete escape sequence split across writes.
	pending []byte
}

// New returns a blank grid.
func New(cols, rows int) *Grid {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	g := &Grid{cols: cols, rows: rows}
	g.cell = make([][]rune, rows)
	for i := range g.cell {
		g.cell[i] = blankRow(cols)
	}
	return g
}

func blankRow(n int) []rune {
	r := make([]rune, n)
	for i := range r {
		r[i] = ' '
	}
	return r
}

// Resize resets the grid to a new size (contents are cleared).
func (g *Grid) Resize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cols, g.rows = cols, rows
	g.cell = make([][]rune, rows)
	for i := range g.cell {
		g.cell[i] = blankRow(cols)
	}
	g.cx, g.cy = 0, 0
	g.pending = nil
}

// Size returns the current grid dimensions.
func (g *Grid) Size() (cols, rows int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cols, g.rows
}

// Write feeds raw PTY bytes through the interpreter (io.Writer).
func (g *Grid) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pending = append(g.pending, p...)
	for len(g.pending) > 0 {
		n := g.step()
		if n <= 0 {
			break
		}
		g.pending = g.pending[n:]
	}
	return len(p), nil
}

// step consumes one token; it returns 0 when it needs more bytes.
func (g *Grid) step() int {
	b := g.pending
	if b[0] == 0x1b {
		if len(b) == 1 {
			return 0
		}
		switch b[1] {
		case '[':
			return g.stepCSI(b)
		case ']':
			// OSC: skip until BEL or ST.
			for i := 2; i < len(b); i++ {
				if b[i] == 0x07 {
					return i + 1
				}
				if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
					return i + 2
				}
			}
			return 0
		default:
			return 2 // two-byte escape: ignore
		}
	}
	switch b[0] {
	case '\r':
		g.cx = 0
		return 1
	case '\n':
		g.newline()
		return 1
	case '\b':
		if g.cx > 0 {
			g.cx--
		}
		return 1
	case '\t':
		next := ((g.cx / 8) + 1) * 8
		if next >= g.cols {
			next = g.cols - 1
		}
		g.cx = next
		return 1
	case 0x07:
		return 1 // bell
	}
	if b[0] < 0x20 {
		return 1
	}
	r, size := utf8.DecodeRune(b)
	if r == utf8.RuneError && size <= 1 {
		if !utf8.FullRune(b) {
			return 0 // incomplete rune
		}
		// Invalid byte: render a replacement and move on.
		r, size = '?', 1
	}
	g.put(r)
	return size
}

func (g *Grid) stepCSI(b []byte) int {
	end := -1
	for i := 2; i < len(b); i++ {
		c := b[i]
		if c >= 0x40 && c <= 0x7e {
			end = i
			break
		}
	}
	if end < 0 {
		return 0
	}
	params := string(b[2:end])
	final := b[end]
	n := parseParams(params)
	switch final {
	case 'H', 'f':
		row, col := 1, 1
		if len(n) > 0 && n[0] > 0 {
			row = n[0]
		}
		if len(n) > 1 && n[1] > 0 {
			col = n[1]
		}
		g.moveTo(row-1, col-1)
	case 'A':
		g.moveTo(g.cy-max1(first(n)), g.cx)
	case 'B':
		g.moveTo(g.cy+max1(first(n)), g.cx)
	case 'C':
		g.moveTo(g.cy, g.cx+max1(first(n)))
	case 'D':
		g.moveTo(g.cy, g.cx-max1(first(n)))
	case 'G':
		g.moveTo(g.cy, max1(first(n))-1)
	case 'd':
		g.moveTo(max1(first(n))-1, g.cx)
	case 'J':
		g.eraseScreen(first(n))
	case 'K':
		g.eraseLine(first(n))
	case 'm':
		// SGR: colours/styles are irrelevant to the character grid.
	}
	return end + 1
}

func parseParams(s string) []int {
	if s == "" {
		return nil
	}
	s = strings.TrimLeft(s, "?<=>")
	parts := strings.Split(s, ";")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			v = 0
		}
		out = append(out, v)
	}
	return out
}

func first(n []int) int {
	if len(n) > 0 {
		return n[0]
	}
	return 0
}

func max1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}

func (g *Grid) moveTo(row, col int) {
	if row < 0 {
		row = 0
	}
	if col < 0 {
		col = 0
	}
	if row >= g.rows {
		row = g.rows - 1
	}
	if col >= g.cols {
		col = g.cols - 1
	}
	g.cy, g.cx = row, col
}

func (g *Grid) eraseScreen(mode int) {
	switch mode {
	case 0:
		for c := g.cx; c < g.cols; c++ {
			g.cell[g.cy][c] = ' '
		}
		for r := g.cy + 1; r < g.rows; r++ {
			g.cell[r] = blankRow(g.cols)
		}
	case 1:
		for r := 0; r < g.cy; r++ {
			g.cell[r] = blankRow(g.cols)
		}
		for c := 0; c <= g.cx && c < g.cols; c++ {
			g.cell[g.cy][c] = ' '
		}
	default: // 2/3
		for r := 0; r < g.rows; r++ {
			g.cell[r] = blankRow(g.cols)
		}
	}
}

func (g *Grid) eraseLine(mode int) {
	switch mode {
	case 0:
		for c := g.cx; c < g.cols; c++ {
			g.cell[g.cy][c] = ' '
		}
	case 1:
		for c := 0; c <= g.cx && c < g.cols; c++ {
			g.cell[g.cy][c] = ' '
		}
	default:
		g.cell[g.cy] = blankRow(g.cols)
	}
}

func (g *Grid) newline() {
	if g.cy == g.rows-1 {
		// Scroll up by one row.
		copy(g.cell, g.cell[1:])
		g.cell[g.rows-1] = blankRow(g.cols)
		return
	}
	g.cy++
}

func (g *Grid) put(r rune) {
	if g.cx >= g.cols {
		g.cx = 0
		g.newline()
	}
	g.cell[g.cy][g.cx] = r
	g.cx++
}

// Grid returns a copy of the character matrix.
func (g *Grid) Grid() [][]rune {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([][]rune, g.rows)
	for i := range g.cell {
		out[i] = append([]rune(nil), g.cell[i]...)
	}
	return out
}

// Lines returns each row as a string with trailing blanks trimmed.
func (g *Grid) Lines() []string {
	grid := g.Grid()
	out := make([]string, len(grid))
	for i, row := range grid {
		out[i] = strings.TrimRight(string(row), " ")
	}
	return out
}

// Text returns the screen as newline-joined trimmed rows.
func (g *Grid) Text() string { return strings.Join(g.Lines(), "\n") }

// Contains reports whether substr appears anywhere on screen.
func (g *Grid) Contains(substr string) bool {
	if substr == "" {
		return true
	}
	return strings.Contains(g.Text(), substr)
}
