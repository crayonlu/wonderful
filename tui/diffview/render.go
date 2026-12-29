package diffview

import (
	"fmt"
	"strconv"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// CollapseThreshold and CollapseLines control the default rendering of very
// large change sets.
const (
	CollapseThreshold = 40
	CollapseLines     = 20
)

// RenderDiffCard renders a DiffCard as lines of at most width columns. It is
// pure and immediate: Computing/TimedOut cards render placeholders without
// doing any diff work (issue 0825 AC-4).
func RenderDiffCard(c DiffCard, width int, th theme.Theme) []string {
	_ = th
	if width < 1 {
		width = 1
	}
	if c.Computing {
		return []string{textutil.Truncate("  diff: computing…", width)}
	}
	if c.TimedOut {
		return []string{textutil.Truncate("  diff: too large or timed out ("+c.Path+")", width)}
	}
	header := fmt.Sprintf("%s  +%d -%d", c.Path, c.Added, c.Removed)
	out := []string{textutil.Truncate(header, width)}
	totalChanges := c.Added + c.Removed
	emittedChanges := 0
	truncated := false
	for hi, h := range c.Hunks {
		if hi > 0 {
			out = append(out, textutil.Truncate("  …", width))
		}
		for _, l := range h {
			if l.Kind != DiffEqual {
				if !c.Expanded && totalChanges > CollapseThreshold && emittedChanges >= CollapseLines {
					truncated = true
					break
				}
				emittedChanges++
			}
			out = append(out, renderLine(l, width))
		}
		if truncated {
			break
		}
	}
	if truncated {
		hint := fmt.Sprintf("  … (%d changed lines; Enter to expand)", totalChanges)
		out = append(out, textutil.Truncate(hint, width))
	}
	return out
}

func renderLine(l DiffLine, width int) string {
	marker := " "
	switch l.Kind {
	case DiffAdd:
		marker = "+"
	case DiffDel:
		marker = "-"
	}
	oldStr, newStr := "", ""
	if l.OldNo != 0 {
		oldStr = strconv.Itoa(l.OldNo)
	}
	if l.NewNo != 0 {
		newStr = strconv.Itoa(l.NewNo)
	}
	prefix := fmt.Sprintf("%4s %4s %s ", oldStr, newStr, marker)
	avail := width - textutil.Width(prefix)
	if avail < 1 {
		return textutil.Truncate(prefix, width)
	}
	text := textutil.Truncate(l.Text, avail)
	line := prefix + text
	if textutil.Width(line) > width {
		line = textutil.Truncate(line, width)
	}
	return line
}
