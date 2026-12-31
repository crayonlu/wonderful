package screengrid

// eraseScreen implements CSI J (ED).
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

// eraseLine implements CSI K (EL).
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

// setScrollRegion implements DECSTBM (CSI top;bottom r). Omitted or zero
// parameters default to the full screen; invalid ranges are ignored.
func (g *Grid) setScrollRegion(n []int) {
	top, bottom := 1, g.rows
	if len(n) > 0 && n[0] > 0 {
		top = n[0]
	}
	if len(n) > 1 && n[1] > 0 {
		bottom = n[1]
	}
	top--
	bottom--
	if top < 0 {
		top = 0
	}
	if bottom >= g.rows {
		bottom = g.rows - 1
	}
	if top >= bottom {
		return
	}
	g.scrollTop, g.scrollBottom = top, bottom
	g.cx, g.cy = 0, 0
}

// scrollUp implements CSI S (SU): rows inside the scroll region move up by n,
// and blank rows enter from the bottom of the region.
func (g *Grid) scrollUp(n int) {
	if n <= 0 {
		return
	}
	top, bottom := g.scrollTop, g.scrollBottom
	height := bottom - top + 1
	if n >= height {
		for r := top; r <= bottom; r++ {
			g.cell[r] = blankRow(g.cols)
		}
		return
	}
	for r := top; r <= bottom-n; r++ {
		g.cell[r] = g.cell[r+n]
	}
	for r := bottom - n + 1; r <= bottom; r++ {
		g.cell[r] = blankRow(g.cols)
	}
}

// scrollDown implements CSI T (SD): rows inside the scroll region move down by
// n, and blank rows enter from the top of the region.
func (g *Grid) scrollDown(n int) {
	if n <= 0 {
		return
	}
	top, bottom := g.scrollTop, g.scrollBottom
	height := bottom - top + 1
	if n >= height {
		for r := top; r <= bottom; r++ {
			g.cell[r] = blankRow(g.cols)
		}
		return
	}
	for r := bottom; r >= top+n; r-- {
		g.cell[r] = g.cell[r-n]
	}
	for r := top; r < top+n; r++ {
		g.cell[r] = blankRow(g.cols)
	}
}

// eraseCharacters implements CSI X (ECH): blanks n cells from the cursor
// without moving the cursor.
func (g *Grid) eraseCharacters(n int) {
	for c := g.cx; c < g.cols && c < g.cx+n; c++ {
		g.cell[g.cy][c] = ' '
	}
}

// reverseIndex implements ESC M (RI): move up one row, or scroll the active
// region down when the cursor is already on the top margin.
func (g *Grid) reverseIndex() {
	if g.cy == g.scrollTop {
		g.scrollDown(1)
		return
	}
	if g.cy > 0 {
		g.cy--
	}
}

// index implements ESC D (IND): move down one row, or scroll the active
// region up when the cursor is already on the bottom margin.
func (g *Grid) index() {
	if g.cy == g.scrollBottom {
		g.scrollUp(1)
		return
	}
	if g.cy < g.rows-1 {
		g.cy++
	}
}

func (g *Grid) newline() {
	if g.cy == g.scrollBottom && g.cy >= g.scrollTop {
		// At the bottom margin: scroll only the active region and keep the
		// cursor on the last line of that region (VT510 LF behaviour).
		g.scrollUp(1)
		return
	}
	if g.cy == g.rows-1 {
		// Outside the region at the bottom of the screen: scroll the whole screen.
		copy(g.cell, g.cell[1:])
		g.cell[g.rows-1] = blankRow(g.cols)
		return
	}
	g.cy++
}
