// Package transcript renders reducer.SessionModel transcripts into styled
// lines with a per-entry layout cache and a virtualized viewport (issue 0821).
package transcript

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/diffview"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// toolCollapseLines is how many output lines a collapsed tool card shows.
const toolCollapseLines = 5

// Line is one rendered transcript row.
type Line struct {
	Text    string
	EntryID string
	Kind    reducer.EntryKind
}

type cachedBlock struct {
	sig   string
	lines []Line
}

// RenderCache memoizes per-entry layouts keyed by (entryID, width) and
// invalidated by an entry content signature.
type RenderCache struct {
	blocks      map[string]cachedBlock
	LayoutCalls int
}

// NewRenderCache returns an empty cache.
func NewRenderCache() *RenderCache {
	return &RenderCache{blocks: map[string]cachedBlock{}}
}

// CachedEntries returns how many entry blocks are currently memoized.
func (c *RenderCache) CachedEntries() int { return len(c.blocks) }

func entrySig(e *reducer.Entry) string {
	h := fnv.New64a()
	var buf [8]byte
	put := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		_, _ = h.Write(buf[:])
	}
	put(uint64(len(e.Text)))
	put(uint64(e.UpdatedSeq))
	put(uint64(len(e.RawOutput)))
	put(uint64(len(e.RawInput)))
	put(uint64(len(e.Diffs)))
	if e.Expanded {
		put(1)
	} else {
		put(0)
	}
	// Content bytes detect same-length edits; fmt.Fprintf here dominated the
	// per-frame cost on 10k-entry transcripts.
	_, _ = h.Write([]byte(e.Text))
	_, _ = h.Write([]byte(e.RawOutput))
	_, _ = h.Write([]byte(e.Title))
	_, _ = h.Write([]byte(e.ToolStatus))
	_, _ = h.Write([]byte(e.ToolKind))
	return strconv.FormatUint(h.Sum64(), 16)
}

// block returns the rendered lines for e, re-laying out only when the entry
// content or width changed. LayoutCalls counts real layout computations.
func (c *RenderCache) block(e *reducer.Entry, width int) []Line {
	key := e.ID + "|" + strconv.Itoa(width)
	sig := entrySig(e)
	if b, ok := c.blocks[key]; ok && b.sig == sig {
		return b.lines
	}
	c.LayoutCalls++
	lines := layoutEntry(e, width)
	c.blocks[key] = cachedBlock{sig: sig, lines: lines}
	return lines
}

// height returns the cached line count for e at width when the cached block is
// still current (no layout work).
func (c *RenderCache) height(e *reducer.Entry, width int) (int, bool) {
	key := e.ID + "|" + strconv.Itoa(width)
	sig := entrySig(e)
	if b, ok := c.blocks[key]; ok && b.sig == sig {
		return len(b.lines), true
	}
	return 0, false
}

// LayoutTranscript lays out every entry of sm (reusing cached blocks).
func LayoutTranscript(sm *reducer.SessionModel, width int, cache *RenderCache) []Line {
	if cache == nil {
		cache = NewRenderCache()
	}
	if sm == nil {
		return nil
	}
	if width < 1 {
		width = 1
	}
	var out []Line
	for i := range sm.Entries {
		out = append(out, cache.block(&sm.Entries[i], width)...)
	}
	return out
}

func statusGlyph(status string) string {
	switch status {
	case "completed":
		return "✓"
	case "failed":
		return "✗"
	default:
		return "◌"
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func layoutEntry(e *reducer.Entry, width int) []Line {
	switch e.Kind {
	case reducer.EntryUser:
		return prefixBlock("› ", e.Text, width, e)
	case reducer.EntryAssistantText:
		return plainBlock(e.Text, width, e)
	case reducer.EntryThinking:
		if e.Expanded {
			return prefixBlock("· ", e.Text, width, e)
		}
		return []Line{{Text: textutil.Truncate("· thinking: "+firstLine(e.Text), width), EntryID: e.ID, Kind: e.Kind}}
	case reducer.EntryToolCall:
		return toolCard(e, width)
	case reducer.EntryPlan:
		lines := []Line{{Text: textutil.Truncate("◆ plan", width), EntryID: e.ID, Kind: e.Kind}}
		if e.Text != "" {
			lines = append(lines, plainBlock(e.Text, width, e)...)
		}
		return lines
	case reducer.EntryError:
		return prefixBlock("! ", e.Text, width, e)
	case reducer.EntryNotice:
		return prefixBlock("· ", e.Text, width, e)
	case reducer.EntryCompaction:
		return prefixBlock("⟳ ", e.Text, width, e)
	case reducer.EntrySubagentRef:
		return prefixBlock("⎇ ", e.Text, width, e)
	default:
		return plainBlock(e.Text, width, e)
	}
}

func toolCard(e *reducer.Entry, width int) []Line {
	title := e.Title
	if title == "" {
		title = e.ToolCallID
	}
	if e.ToolKind != "" {
		title = "[" + e.ToolKind + "] " + title
	}
	lines := []Line{{Text: textutil.Truncate(statusGlyph(e.ToolStatus)+" "+title, width), EntryID: e.ID, Kind: e.Kind}}
	if e.Expanded && len(e.Diffs) > 0 {
		lines = append(lines, diffCardLines(e, width)...)
	} else {
		for _, d := range e.Diffs {
			lines = append(lines, Line{Text: textutil.Truncate("  ± "+d.Path, width), EntryID: e.ID, Kind: e.Kind})
		}
	}
	if e.RawOutput != "" {
		out := wrapLines(e.RawOutput, width)
		if e.Expanded || len(out) <= toolCollapseLines {
			lines = append(lines, out...)
		} else {
			lines = append(lines, out[:toolCollapseLines]...)
			more := fmt.Sprintf("  … (%d lines; Tab to expand)", len(out))
			lines = append(lines, Line{Text: textutil.Truncate(more, width), EntryID: e.ID, Kind: e.Kind})
		}
	}
	return lines
}

// diffCardLines renders inline diff hunks for an expanded tool card using
// diffview.RenderDiffCard and diffview.DefaultBudget (0825). Collapsed cards
// keep the compact "  ± path" summary so existing golden views are stable.
func diffCardLines(e *reducer.Entry, width int) []Line {
	if !e.Expanded || len(e.Diffs) == 0 {
		return nil
	}
	var out []Line
	for _, d := range e.Diffs {
		card := diffview.ComputeCard(d.Path, d.OldText, d.NewText, diffview.DefaultBudget)
		for _, l := range diffview.RenderDiffCard(card, width, theme.Theme{}) {
			out = append(out, Line{Text: l, EntryID: e.ID, Kind: e.Kind})
		}
	}
	return out
}

func plainBlock(text string, width int, e *reducer.Entry) []Line {
	wrapped := wrapLines(text, width)
	for i := range wrapped {
		wrapped[i].EntryID = e.ID
		wrapped[i].Kind = e.Kind
	}
	return wrapped
}

func prefixBlock(prefix, text string, width int, e *reducer.Entry) []Line {
	pw := textutil.Width(prefix)
	avail := width - pw
	if avail < 1 {
		avail = 1
	}
	wrapped := wrapLines(text, avail)
	if len(wrapped) == 0 {
		return []Line{{Text: textutil.Truncate(prefix, width), EntryID: e.ID, Kind: e.Kind}}
	}
	out := make([]Line, 0, len(wrapped))
	for i, l := range wrapped {
		var s string
		if i == 0 {
			s = prefix + l.Text
		} else {
			s = strings.Repeat(" ", pw) + l.Text
		}
		out = append(out, Line{Text: textutil.Truncate(s, width), EntryID: e.ID, Kind: e.Kind})
	}
	return out
}

func wrapLines(text string, width int) []Line {
	if width < 1 {
		width = 1
	}
	var out []Line
	for _, raw := range strings.Split(text, "\n") {
		raw = strings.TrimRight(raw, "\r")
		if raw == "" {
			out = append(out, Line{Text: ""})
			continue
		}
		wrapped := ansi.Hardwrap(raw, width, true)
		for _, l := range strings.Split(wrapped, "\n") {
			out = append(out, Line{Text: textutil.Truncate(l, width)})
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// virtualized viewport
// ---------------------------------------------------------------------------

// estimateEntryHeight is a cheap upper estimate (no wrapping allocations per
// line beyond counting). It lets RenderViewport locate the visible entries
// without laying out the whole transcript.
func estimateEntryHeight(e *reducer.Entry, width int) int {
	if width < 1 {
		width = 1
	}
	switch e.Kind {
	case reducer.EntryToolCall:
		h := 1
		if e.Expanded && len(e.Diffs) > 0 {
			h += len(diffCardLines(e, width))
		} else {
			h += len(e.Diffs)
		}
		if e.RawOutput != "" {
			n := wrappedLineCount(e.RawOutput, width)
			if e.Expanded || n <= toolCollapseLines {
				h += n
			} else {
				h += toolCollapseLines + 1
			}
		}
		return h
	case reducer.EntryThinking:
		if !e.Expanded {
			return 1
		}
		return wrappedLineCount(e.Text, width)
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
// cached block heights when available.
func EstimateTotalHeight(sm *reducer.SessionModel, width int, cache *RenderCache) int {
	if sm == nil {
		return 0
	}
	total := 0
	for i := range sm.Entries {
		h := 0
		if cache != nil {
			if n, ok := cache.height(&sm.Entries[i], width); ok {
				h = n
			}
		}
		if h < 1 {
			h = estimateEntryHeight(&sm.Entries[i], width)
		}
		if h < 1 {
			h = 1
		}
		total += h
	}
	return total
}

// ViewportResult is the outcome of one virtual viewport render.
type ViewportResult struct {
	Lines   []string
	Top     int
	Total   int
	Layouts int
}

// RenderViewport lays out only the entries overlapping [top, top+height),
// returning their text lines (at most height). A negative top follows the tail
// (top = total-height). cache may be nil.
func RenderViewport(sm *reducer.SessionModel, width, height, top int, cache *RenderCache) ViewportResult {
	if cache == nil {
		cache = NewRenderCache()
	}
	if sm == nil {
		return ViewportResult{}
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	before := cache.LayoutCalls
	ests := make([]int, len(sm.Entries))
	total := 0
	for i := range sm.Entries {
		h := 0
		if n, ok := cache.height(&sm.Entries[i], width); ok {
			h = n
		}
		if h < 1 {
			h = estimateEntryHeight(&sm.Entries[i], width)
		}
		if h < 1 {
			h = 1
		}
		ests[i] = h
		total += h
	}
	follow := top < 0
	if follow {
		if maxTop := total - height; maxTop > 0 {
			top = maxTop
		} else {
			top = 0
		}
	}
	if top < 0 {
		top = 0
	}
	if maxTop := total - height; maxTop < 0 {
		top = 0
	} else if top > maxTop {
		top = maxTop
	}
	idx := 0
	offset := top
	for idx < len(sm.Entries) && offset >= ests[idx] {
		offset -= ests[idx]
		idx++
	}
	var out []string
	for i := idx; i < len(sm.Entries) && len(out) < height; i++ {
		block := cache.block(&sm.Entries[i], width)
		total += len(block) - ests[i]
		skip := 0
		if i == idx {
			skip = offset
		}
		for j := skip; j < len(block) && len(out) < height; j++ {
			out = append(out, block[j].Text)
		}
	}
	if total < 0 {
		total = 0
	}
	return ViewportResult{Lines: out, Top: top, Total: total, Layouts: cache.LayoutCalls - before}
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
