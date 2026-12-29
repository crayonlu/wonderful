package transcript

import "github.com/crayonlu/wonderful/tui/reducer"

// TurnStarts returns the starting line number of every EntryUser block in sm.
// It reuses the per-(session, width) prefix-sum height index so repeated
// navigation over long transcripts does not re-layout unchanged entries.
func TurnStarts(sm *reducer.SessionModel, width int, cache *RenderCache) []int {
	if sm == nil {
		return nil
	}
	if cache == nil {
		cache = NewRenderCache()
	}
	if width < 1 {
		width = 1
	}
	idx := cache.heightIndexFor(sm, width, true)
	var starts []int
	for i := range sm.Entries {
		if sm.Entries[i].Kind == reducer.EntryUser {
			starts = append(starts, idx.prefix[i])
		}
	}
	return starts
}

// JumpTurnTop aligns the viewport top with the adjacent user turn start in
// direction dir (-1 backward, +1 forward), clamped to [0, maxTop]. When no
// further turn exists it stops at the top (dir < 0) or bottom (dir > 0).
// starts must be sorted ascending, as returned by TurnStarts.
func JumpTurnTop(starts []int, top, dir, maxTop int) int {
	if maxTop < 0 {
		maxTop = 0
	}
	if top < 0 {
		top = 0
	}
	if top > maxTop {
		top = maxTop
	}
	if dir < 0 {
		best := 0
		for _, s := range starts {
			if s >= top {
				break
			}
			if s >= 0 && s <= maxTop {
				best = s
			}
		}
		return best
	}
	if dir > 0 {
		for _, s := range starts {
			if s > top {
				if s > maxTop {
					return maxTop
				}
				if s < 0 {
					return 0
				}
				return s
			}
		}
		return maxTop
	}
	return top
}
