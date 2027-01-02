package transcript

import (
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// entrySig is a compact, allocation-free content fingerprint of one entry.
// Storing it contiguously alongside prefix sums lets a height index detect
// in-place entry mutations (Expanded toggles, streaming text deltas) with no
// per-entry map lookup or string allocation.
type entrySig uint64

const (
	fnvOffset64 = uint64(14695981039346656037)
	fnvPrime64  = uint64(1099511628211)
)

func computeEntrySig(e *reducer.Entry) entrySig {
	h := fnvOffset64
	mixUint := func(v uint64) {
		for i := 0; i < 8; i++ {
			h = (h ^ ((v >> (8 * i)) & 0xff)) * fnvPrime64
		}
	}
	mixStr := func(s string) {
		for i := 0; i < len(s); i++ {
			h = (h ^ uint64(s[i])) * fnvPrime64
		}
	}
	mixUint(uint64(len(e.Text)))
	mixUint(e.UpdatedSeq)
	mixUint(uint64(len(e.RawOutput)))
	mixUint(uint64(len(e.RawInput)))
	mixUint(uint64(len(e.Diffs)))
	if e.Expanded {
		mixUint(1)
	} else {
		mixUint(0)
	}
	mixStr(e.Text)
	mixStr(e.RawOutput)
	mixStr(e.Title)
	mixStr(e.ToolStatus)
	mixStr(e.ToolKind)
	return entrySig(h)
}

// heightKey identifies a prefix-sum table for one session at one width.
type heightKey struct {
	sessionID string
	width     int
}

// heightIndex holds prefix sums of per-entry heights plus the signature of
// each indexed entry. prefix[i] is the sum of ests[0..i-1], so prefix has
// len(entries)+1 elements and prefix[len(entries)] is the total height.
type heightIndex struct {
	prefix []int
	sigs   []entrySig
	ests   []int
}

// heightIndexFor returns the index for (sm.SessionID, width), extending it for
// appended entries. When validateAll is true every entry signature is checked
// and any changed entry's height is refreshed before prefix sums are repaired.
func (c *RenderCache) heightIndexFor(sm *reducer.SessionModel, width int, validateAll bool) *heightIndex {
	key := heightKey{sessionID: sm.SessionID, width: width}
	idx := c.heights[key]
	if idx == nil {
		idx = &heightIndex{prefix: []int{0}}
		c.heights[key] = idx
	}
	if len(idx.sigs) > len(sm.Entries) {
		// Entries were removed or the session was reset: rebuild from scratch.
		idx.prefix = []int{0}
		idx.sigs = nil
		idx.ests = nil
		c.extendIndex(idx, sm, width)
		return idx
	}
	c.extendIndex(idx, sm, width)
	if validateAll {
		c.validateIndex(idx, sm, width, 0, len(idx.sigs))
	}
	return idx
}

func (c *RenderCache) extendIndex(idx *heightIndex, sm *reducer.SessionModel, width int) {
	for i := len(idx.sigs); i < len(sm.Entries); i++ {
		sig := c.entrySig(sm, i)
		h := c.estimatedHeight(sm, i, width, sig)
		idx.sigs = append(idx.sigs, sig)
		idx.ests = append(idx.ests, h)
		idx.prefix = append(idx.prefix, idx.prefix[len(idx.prefix)-1]+h)
	}
}

// validateIndex checks signatures in [lo, hi) and updates prefix sums once if
// any entry changed. Both slices are contiguous, so validation is O(hi-lo)
// with zero map lookups or allocations.
func (c *RenderCache) validateIndex(idx *heightIndex, sm *reducer.SessionModel, width, lo, hi int) {
	if lo < 0 {
		lo = 0
	}
	if hi > len(idx.sigs) {
		hi = len(idx.sigs)
	}
	dirty := false
	for i := lo; i < hi; i++ {
		sig := c.entrySig(sm, i)
		if sig == idx.sigs[i] {
			continue
		}
		idx.sigs[i] = sig
		idx.ests[i] = c.estimatedHeight(sm, i, width, sig)
		dirty = true
	}
	if dirty {
		for i := lo; i < len(idx.ests); i++ {
			idx.prefix[i+1] = idx.prefix[i] + idx.ests[i]
		}
	}
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// estimatedHeight reuses a cached block's exact height when its signature
// matches, otherwise falls back to a cheap layout estimate.
func (c *RenderCache) estimatedHeight(sm *reducer.SessionModel, i, width int, sig entrySig) int {
	if c.useAssistantCustom(sm, i) {
		return max1(len(c.block(sm, i, width)))
	}
	e := &sm.Entries[i]
	if b, ok := c.blocks[blockKey{id: e.ID, width: width}]; ok && b.sig == sig {
		return max1(len(b.lines))
	}
	ec := c.layoutOpts(sm, i)
	return max1(estimateEntryHeightWithOpts(&ec, width, c.HideThinking, c.ThinkingMaxWidth)) + c.BlockGap
}

// sortSearchEntry returns the index of the first entry whose cumulative height
// is greater than offset (used by the scrolled viewport path in O(log N)).
func (idx *heightIndex) sortSearchEntry(offset int) int {
	return sort.Search(len(idx.ests), func(i int) bool { return idx.prefix[i+1] > offset })
}

// estimateEntryHeight is a cheap upper estimate (no wrapping allocations per
// line beyond counting). It lets a height index locate visible entries without
// laying out the whole transcript.
func estimateEntryHeight(e *reducer.Entry, width int) int {
	return estimateEntryHeightWithOpts(e, width, false, 0)
}

func estimateEntryHeightWithOpts(e *reducer.Entry, width int, hideThinking bool, thinkingMaxWidth int) int {
	if width < 1 {
		width = 1
	}
	switch e.Kind {
	case reducer.EntryToolCall:
		h := 1
		if e.Expanded && len(e.Diffs) > 0 {
			h += len(diffCardLines(e, maxInt(width-2, 1)))
		} else {
			h += len(e.Diffs)
		}
		if strings.TrimSpace(e.RawOutput) != "" {
			avail := width - textutil.Width("  │ ")
			if avail < 1 {
				avail = 1
			}
			n := wrappedLineCount(normalizeToolOutput(displayToolOutput(e)), avail)
			if e.Expanded || n <= toolCollapseLines {
				h += n
			} else {
				h += toolCollapseLines + 1
			}
		}
		return h
	case reducer.EntryThinking:
		if hideThinking || !e.Expanded {
			return 1
		}
		if strings.TrimSpace(e.Text) == "" {
			return 1
		}
		if thinkingMaxWidth >= 40 && width > thinkingMaxWidth {
			width = thinkingMaxWidth
		}
		avail := width - textutil.Width("◇ ")
		if avail < 1 {
			avail = 1
		}
		return wrappedLineCount(e.Text, avail)
	case reducer.EntryUser:
		avail := width - textutil.Width("› ")
		if avail < 1 {
			avail = 1
		}
		return wrappedLineCount(e.Text, avail)
	case reducer.EntryPlan:
		return 1 + wrappedLineCount(e.Text, width)
	default:
		return wrappedLineCount(e.Text, width)
	}
}

func wrappedLineCount(text string, width int) int {
	if width < 1 {
		width = 1
	}
	n := 0
	for _, raw := range strings.Split(text, "\n") {
		if raw == "" {
			n++
			continue
		}
		n += len(strings.Split(ansi.Hardwrap(raw, width, true), "\n"))
	}
	if n == 0 {
		n = 1
	}
	return n
}

// EstimateTotalHeight returns the total line count of a transcript, using
// cached block heights and signatures when available.
func EstimateTotalHeight(sm *reducer.SessionModel, width int, cache *RenderCache) int {
	if sm == nil {
		return 0
	}
	if width < 1 {
		width = 1
	}
	if cache == nil {
		cache = NewRenderCache()
	}
	idx := cache.heightIndexFor(sm, width, true)
	return idx.prefix[len(idx.prefix)-1]
}

// Viewport tracks the scroll offset and tail-follow flag of one transcript.
type Viewport struct {
	Top        int
	FollowTail bool
	Height     int
}

// NewViewport starts at the tail of the transcript.
func NewViewport() Viewport { return Viewport{FollowTail: true} }

func (v *Viewport) maxTop(total int) int {
	if total < 0 {
		total = 0
	}
	h := v.Height
	if h < 0 {
		h = 0
	}
	m := total - h
	if m < 0 {
		m = 0
	}
	return m
}

// ContentChanged reconciles Top with a new total line count: while FollowTail
// is true the viewport stays pinned to the bottom; otherwise Top is only
// clamped so content never scrolls away from under the reader.
func (v *Viewport) ContentChanged(total int) {
	m := v.maxTop(total)
	if v.FollowTail {
		v.Top = m
		return
	}
	if v.Top > m {
		v.Top = m
	}
}

// ScrollBy moves the viewport by delta lines (negative scrolls up).
// Reaching the bottom re-enables FollowTail.
func (v *Viewport) ScrollBy(delta, total int) {
	m := v.maxTop(total)
	next := v.Top + delta
	if next < 0 {
		next = 0
	}
	if next >= m {
		next = m
		v.FollowTail = true
	} else {
		v.FollowTail = false
	}
	v.Top = next
}
