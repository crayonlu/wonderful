// Package diffview computes line-level diffs (via go-diff) into ACP-style
// DiffCards and renders them as inline diff cards (issue 0825).
package diffview

import (
	"strings"
	"time"

	"github.com/sergi/go-diff/diffmatchpatch"
)

// DiffLineKind is the kind of one diff line.
type DiffLineKind uint8

const (
	DiffEqual DiffLineKind = iota
	DiffAdd
	DiffDel
)

// DiffLine is one line of a diff. Delete lines carry only OldNo; add lines
// carry only NewNo; equal lines carry both.
type DiffLine struct {
	OldNo int
	NewNo int
	Kind  DiffLineKind
	Text  string
}

// DiffCard is the renderable diff of one file.
type DiffCard struct {
	Path      string
	Hunks     [][]DiffLine
	Added     int
	Removed   int
	Computing bool
	TimedOut  bool
	Expanded  bool
}

// ContextLines is how many unchanged lines surround each hunk.
const ContextLines = 3

// MaxDiffBytes guards huge inputs: above this size the card is marked TimedOut
// immediately instead of running a multi-second diff.
const MaxDiffBytes = 2 << 20

// DefaultBudget is the wall-clock budget of one diff computation.
const DefaultBudget = 500 * time.Millisecond

// splitInputLines returns the logical lines of text. A single trailing
// newline is treated as a line terminator, not an extra empty line.
func splitInputLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// ComputeLines computes the full line-level diff sequence between oldText and
// newText (including unchanged lines).
func ComputeLines(oldText, newText string) []DiffLine {
	oldLines := splitInputLines(oldText)
	newLines := splitInputLines(newText)
	if len(oldLines) == 0 && len(newLines) == 0 {
		return nil
	}
	codes := map[string]rune{}
	rev := map[rune]string{}
	next := rune(0xE000)
	encode := func(lines []string) string {
		var b strings.Builder
		for _, l := range lines {
			r, ok := codes[l]
			if !ok {
				r = next
				next++
				codes[l] = r
				rev[r] = l
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	a := encode(oldLines)
	b := encode(newLines)

	dmp := diffmatchpatch.New()
	dmp.DiffTimeout = 2 * time.Second
	diffs := dmp.DiffMain(a, b, false)

	var out []DiffLine
	oldNo, newNo := 1, 1
	for _, d := range diffs {
		for _, r := range d.Text {
			txt := rev[r]
			switch d.Type {
			case diffmatchpatch.DiffEqual:
				out = append(out, DiffLine{OldNo: oldNo, NewNo: newNo, Kind: DiffEqual, Text: txt})
				oldNo++
				newNo++
			case diffmatchpatch.DiffDelete:
				out = append(out, DiffLine{OldNo: oldNo, NewNo: 0, Kind: DiffDel, Text: txt})
				oldNo++
			case diffmatchpatch.DiffInsert:
				out = append(out, DiffLine{OldNo: 0, NewNo: newNo, Kind: DiffAdd, Text: txt})
				newNo++
			}
		}
	}
	return out
}

// BuildHunks keeps ctx unchanged lines around every change and merges ranges
// whose contexts overlap or are adjacent.
func BuildHunks(lines []DiffLine, ctx int) ([][]DiffLine, int, int) {
	added, removed := 0, 0
	var changes []int
	for i, l := range lines {
		switch l.Kind {
		case DiffAdd:
			added++
			changes = append(changes, i)
		case DiffDel:
			removed++
			changes = append(changes, i)
		}
	}
	if len(changes) == 0 {
		return nil, 0, 0
	}
	type span struct{ start, end int }
	var spans []span
	for _, ci := range changes {
		s, e := ci-ctx, ci+ctx
		if s < 0 {
			s = 0
		}
		if e >= len(lines) {
			e = len(lines) - 1
		}
		if n := len(spans); n > 0 && s <= spans[n-1].end+1 {
			if e > spans[n-1].end {
				spans[n-1].end = e
			}
			continue
		}
		spans = append(spans, span{s, e})
	}
	hunks := make([][]DiffLine, 0, len(spans))
	for _, sp := range spans {
		hunks = append(hunks, lines[sp.start:sp.end+1])
	}
	return hunks, added, removed
}

// ComputeCard computes a DiffCard synchronously, enforcing the size guard and
// the time budget (issue 0825 AC-4).
func ComputeCard(path, oldText, newText string, budget time.Duration) DiffCard {
	if len(oldText)+len(newText) > MaxDiffBytes {
		return DiffCard{Path: path, TimedOut: true}
	}
	if budget <= 0 {
		budget = DefaultBudget
	}
	type result struct {
		hunks          [][]DiffLine
		added, removed int
	}
	done := make(chan result, 1)
	go func() {
		lines := ComputeLines(oldText, newText)
		h, a, r := BuildHunks(lines, ContextLines)
		done <- result{h, a, r}
	}()
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case res := <-done:
		return DiffCard{Path: path, Hunks: res.hunks, Added: res.added, Removed: res.removed}
	case <-timer.C:
		return DiffCard{Path: path, TimedOut: true}
	}
}
