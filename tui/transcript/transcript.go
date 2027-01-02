// Package transcript renders reducer.SessionModel transcripts into styled
// lines with a per-entry layout cache and a virtualized viewport (issue 0821).
package transcript

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/crayonlu/wonderful/tui/diffview"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// toolCollapseLines is how many output lines a collapsed tool card shows.
const toolCollapseLines = 5

// Line is one rendered transcript row. When Markdown is true, Styled holds the
// ANSI-styled visual line and Text holds its plain text for search and layout.
type Line struct {
	Text         string
	Styled       string
	Markdown     bool
	Gap          bool
	Continuation bool
	EntryID      string
	Kind         reducer.EntryKind
}

type blockKey struct {
	id     string
	width  int
	custom bool
}

type cachedBlock struct {
	sig   entrySig
	lines []Line
}

// RenderCache memoizes per-entry layouts keyed by (entryID, width) plus
// incremental prefix-sum height tables keyed by (sessionID, width). When
// AssistantCustom and LayoutAssistant are set, eligible completed assistant
// entries lay out directly as rendered Markdown visual lines so viewport and
// height index share exact row counts.
type RenderCache struct {
	blocks          map[blockKey]cachedBlock
	heights         map[heightKey]*heightIndex
	LayoutCalls     int
	AssistantCustom func(sm *reducer.SessionModel, i int) bool
	LayoutAssistant func(sm *reducer.SessionModel, i int, width int) []Line
	// BlockGap appends blank separator rows inside each cached block so height
	// index, viewport slicing and rendered lines share exact coordinates.
	BlockGap     int
	ToolExpanded func(sm *reducer.SessionModel, i int) bool
	// HideThinking collapses thinking entries to a bare 1-line label with no
	// preview text (ui.show_thinking_blocks = false).
	HideThinking bool
	// ThinkingMaxWidth caps the column width of thinking blocks (0 = full width).
	ThinkingMaxWidth int
}

// NewRenderCache returns an empty cache.
func NewRenderCache() *RenderCache {
	return &RenderCache{
		blocks:  map[blockKey]cachedBlock{},
		heights: map[heightKey]*heightIndex{},
	}
}

// CachedEntries returns how many entry blocks are currently memoized.
func (c *RenderCache) CachedEntries() int { return len(c.blocks) }

func (c *RenderCache) useAssistantCustom(sm *reducer.SessionModel, i int) bool {
	return c.AssistantCustom != nil && c.LayoutAssistant != nil && c.AssistantCustom(sm, i)
}

func (c *RenderCache) entrySig(sm *reducer.SessionModel, i int) entrySig {
	e := &sm.Entries[i]
	sig := computeEntrySig(e)
	if c.useAssistantCustom(sm, i) {
		sig = (sig ^ entrySig(0x9e3779b97f4a7c15)) * entrySig(fnvPrime64)
	}
	if e.Kind == reducer.EntryToolCall && c.ToolExpanded != nil {
		if c.ToolExpanded(sm, i) {
			sig = (sig ^ entrySig(0x517cc1b727220a95)) * entrySig(fnvPrime64)
		}
	}
	if e.Kind == reducer.EntryThinking {
		if c.HideThinking {
			sig = (sig ^ entrySig(0x6eed0e9da4d94a4f)) * entrySig(fnvPrime64)
		}
		if c.ThinkingMaxWidth > 0 {
			sig = (sig ^ entrySig(uint64(c.ThinkingMaxWidth))) * entrySig(fnvPrime64)
		}
	}
	return sig
}

func (c *RenderCache) layoutOpts(sm *reducer.SessionModel, i int) reducer.Entry {
	ec := sm.Entries[i]
	if ec.Kind == reducer.EntryToolCall && c.ToolExpanded != nil {
		ec.Expanded = c.ToolExpanded(sm, i)
	}
	return ec
}

// block returns the rendered lines for entry i of sm, re-laying out only when
// the entry content, width or layout mode changed.
func (c *RenderCache) block(sm *reducer.SessionModel, i, width int) []Line {
	e := &sm.Entries[i]
	custom := c.useAssistantCustom(sm, i)
	key := blockKey{id: e.ID, width: width, custom: custom}
	sig := c.entrySig(sm, i)
	if b, ok := c.blocks[key]; ok && b.sig == sig {
		return b.lines
	}
	c.LayoutCalls++
	var body []Line
	if custom {
		body = c.LayoutAssistant(sm, i, width)
	} else {
		ec := c.layoutOpts(sm, i)
		body = layoutEntryWithOpts(&ec, width, c.HideThinking, c.ThinkingMaxWidth)
	}
	lines := body
	if c.BlockGap > 0 {
		lines = make([]Line, len(body), len(body)+c.BlockGap)
		copy(lines, body)
		for range c.BlockGap {
			lines = append(lines, Line{Kind: e.Kind, EntryID: e.ID, Gap: true})
		}
	}
	c.blocks[key] = cachedBlock{sig: sig, lines: lines}
	return lines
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
		out = append(out, cache.block(sm, i, width)...)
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
	return layoutEntryWithOpts(e, width, false, 0)
}

func layoutEntryWithOpts(e *reducer.Entry, width int, hideThinking bool, thinkingMaxWidth int) []Line {
	switch e.Kind {
	case reducer.EntryUser:
		return prefixBlock("› ", textutil.StripHarnessUserText(e.Text), width, e)
	case reducer.EntryAssistantText:
		return plainBlock(e.Text, width, e)
	case reducer.EntryThinking:
		return thinkingLinesWithOpts(e, width, hideThinking, thinkingMaxWidth)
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

func thinkingLines(e *reducer.Entry, width int) []Line {
	return thinkingLinesWithOpts(e, width, false, 0)
}

func thinkingLinesWithOpts(e *reducer.Entry, width int, hideThinking bool, thinkingMaxWidth int) []Line {
	if hideThinking {
		return []Line{{Text: textutil.Truncate("◇ thinking", width), EntryID: e.ID, Kind: e.Kind}}
	}
	if !e.Expanded {
		preview := firstLine(e.Text)
		text := "◇ thinking"
		if preview != "" {
			text += " · " + preview
		}
		return []Line{{Text: textutil.Truncate(text, width), EntryID: e.ID, Kind: e.Kind}}
	}
	if strings.TrimSpace(e.Text) == "" {
		return []Line{{Text: textutil.Truncate("◇ thinking", width), EntryID: e.ID, Kind: e.Kind}}
	}
	if thinkingMaxWidth >= 40 && width > thinkingMaxWidth {
		width = thinkingMaxWidth
	}
	return prefixBlock("◇ ", e.Text, width, e)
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
		for _, l := range diffCardLines(e, maxInt(width-2, 1)) {
			lines = append(lines, Line{Text: textutil.Truncate("  "+l.Text, width), EntryID: e.ID, Kind: e.Kind})
		}
	} else {
		for _, d := range e.Diffs {
			lines = append(lines, Line{Text: textutil.Truncate("  ± "+d.Path, width), EntryID: e.ID, Kind: e.Kind})
		}
	}
	if strings.TrimSpace(e.RawOutput) != "" {
		out := toolOutputLines(e, width)
		if e.Expanded || len(out) <= toolCollapseLines {
			lines = append(lines, out...)
		} else {
			lines = append(lines, out[:toolCollapseLines]...)
			more := fmt.Sprintf("  │ … (%d lines; Enter to expand)", len(out))
			lines = append(lines, Line{Text: textutil.Truncate(more, width), EntryID: e.ID, Kind: e.Kind})
		}
	}
	return lines
}

// displayToolOutput formats known structured tool payloads into concise human
// text; unknown payloads pass through unchanged.
func displayToolOutput(e *reducer.Entry) string {
	if e.Title != "ask_user" || strings.TrimSpace(e.RawOutput) == "" {
		return e.RawOutput
	}
	var res struct {
		Outcome string `json:"outcome"`
		Answers []struct {
			ID       string   `json:"id"`
			Selected []string `json:"selected"`
			Custom   *string  `json:"custom"`
		} `json:"answers"`
	}
	if json.Unmarshal([]byte(e.RawOutput), &res) != nil {
		return e.RawOutput
	}
	questions := map[string]string{}
	var rawIn struct {
		Questions []struct {
			ID       string `json:"id"`
			Question string `json:"question"`
		} `json:"questions"`
	}
	if json.Unmarshal([]byte(e.RawInput), &rawIn) == nil {
		for _, q := range rawIn.Questions {
			questions[q.ID] = q.Question
		}
	}
	var lines []string
	for _, a := range res.Answers {
		vals := slices.Clone(a.Selected)
		if a.Custom != nil && strings.TrimSpace(*a.Custom) != "" {
			vals = append(vals, strings.TrimSpace(*a.Custom))
		}
		answer := strings.Join(vals, ", ")
		if answer == "" {
			answer = "(none)"
		}
		if q := questions[a.ID]; q != "" {
			lines = append(lines, q+" → "+answer)
		} else if a.ID != "" {
			lines = append(lines, a.ID+": "+answer)
		} else {
			lines = append(lines, answer)
		}
	}
	if len(lines) == 0 {
		if res.Outcome == "cancelled" || res.Outcome == "canceled" {
			return "Cancelled"
		}
		return e.RawOutput
	}
	return strings.Join(lines, "\n")
}

func toolOutputLines(e *reducer.Entry, width int) []Line {
	gutter := "  │ "
	avail := width - textutil.Width(gutter)
	if avail < 1 {
		avail = 1
	}
	wrapped := wrapLines(normalizeToolOutput(displayToolOutput(e)), avail)
	if len(wrapped) == 0 {
		return []Line{{Text: textutil.Truncate(gutter, width), EntryID: e.ID, Kind: e.Kind}}
	}
	out := make([]Line, 0, len(wrapped))
	for _, l := range wrapped {
		out = append(out, Line{Text: textutil.Truncate(gutter+l.Text, width), EntryID: e.ID, Kind: e.Kind})
	}
	return out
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
		card.Expanded = true // tool entry itself is already expanded by the user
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
		out = append(out, Line{Text: textutil.Truncate(s, width), Continuation: i > 0, EntryID: e.ID, Kind: e.Kind})
	}
	return out
}

func trimTrailingBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(strings.TrimRight(lines[len(lines)-1], "\r")) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// normalizeToolOutput trims trailing blank rows and strips a common leading
// indent shared by every non-empty line (for example read's line-number pad).
func normalizeToolOutput(s string) string {
	s = trimTrailingBlankLines(s)
	lines := strings.Split(s, "\n")
	minLead := -1
	for _, l := range lines {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := 0
		for n < len(l) && l[n] == ' ' {
			n++
		}
		if minLead < 0 || n < minLead {
			minLead = n
		}
	}
	if minLead <= 0 {
		return s
	}
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		if len(l) >= minLead && strings.TrimSpace(l[:minLead]) == "" {
			lines[i] = l[minLead:]
		} else {
			lines[i] = l
		}
	}
	return strings.Join(lines, "\n")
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

// ViewportResult is the outcome of one virtual viewport render.
type ViewportResult struct {
	Lines   []string
	Top     int
	Total   int
	Layouts int
}

// ViewportLinesResult is the outcome of one virtual viewport render with each
// line's semantic Kind preserved for themed rendering.
type ViewportLinesResult struct {
	Lines   []Line
	Top     int
	Total   int
	Layouts int
}

// RenderViewport lays out only the entries overlapping [top, top+height),
// returning their text lines (at most height). A negative top follows the tail
// (top = total-height). cache may be nil.
func RenderViewport(sm *reducer.SessionModel, width, height, top int, cache *RenderCache) ViewportResult {
	r := viewportLines(sm, width, height, top, cache, false)
	out := make([]string, len(r.Lines))
	for i, l := range r.Lines {
		out[i] = l.Text
	}
	return ViewportResult{Lines: out, Top: r.Top, Total: r.Total, Layouts: r.Layouts}
}

// RenderViewportLines is RenderViewport with semantic Line values preserved so
// callers can style the visible window without re-laying out the transcript.
func RenderViewportLines(sm *reducer.SessionModel, width, height, top int, cache *RenderCache) ViewportLinesResult {
	return viewportLines(sm, width, height, top, cache, false)
}

// RenderPinnedViewportLines renders from top without clamping to total-height,
// so ui.page_flip_on_send can pin a just-sent prompt at the top row of the
// viewport while its response is still short.
func RenderPinnedViewportLines(sm *reducer.SessionModel, width, height, top int, cache *RenderCache) ViewportLinesResult {
	return viewportLines(sm, width, height, top, cache, true)
}

func viewportLines(sm *reducer.SessionModel, width, height, top int, cache *RenderCache, pinTop bool) ViewportLinesResult {
	if cache == nil {
		cache = NewRenderCache()
	}
	if sm == nil {
		return ViewportLinesResult{}
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	before := cache.LayoutCalls
	if top < 0 {
		return cache.renderTail(sm, width, height, before)
	}
	idx := cache.heightIndexFor(sm, width, true)
	total := idx.prefix[len(idx.prefix)-1]
	maxTop := total - height
	if maxTop < 0 {
		maxTop = 0
	}
	if !pinTop && top > maxTop {
		top = maxTop
	}
	start := idx.sortSearchEntry(top)
	offset := top - idx.prefix[start]
	var out []Line
	for i := start; i < len(sm.Entries) && len(out) < height; i++ {
		block := cache.block(sm, i, width)
		if len(block) != idx.ests[i] {
			idx.ests[i] = len(block)
			for k := i; k < len(idx.ests); k++ {
				idx.prefix[k+1] = idx.prefix[k] + idx.ests[k]
			}
		}
		skip := 0
		if i == start {
			skip = offset
		}
		for j := skip; j < len(block) && len(out) < height; j++ {
			out = append(out, block[j])
		}
	}
	return ViewportLinesResult{
		Lines:   out,
		Top:     top,
		Total:   idx.prefix[len(idx.prefix)-1],
		Layouts: cache.LayoutCalls - before,
	}
}

// renderTail follows the transcript tail by walking backwards from the last
// entry until at least height exact lines are collected. It touches only the
// entries overlapping the visible window: O(height) even for 10k entries, and
// 100% exact for in-place Expanded/Text mutations anywhere in the transcript.
func (c *RenderCache) renderTail(sm *reducer.SessionModel, width, height, before int) ViewportLinesResult {
	idx := c.heightIndexFor(sm, width, false)
	n := len(sm.Entries)
	var exactHeights []int
	collected := 0
	start := n
	for i := n - 1; i >= 0; i-- {
		block := c.block(sm, i, width)
		exactHeights = append(exactHeights, len(block))
		collected += len(block)
		start = i
		if collected >= height {
			break
		}
	}
	// Keep the tail portion of the prefix index exact across streaming appends.
	dirty := false
	for i := start; i < n; i++ {
		h := exactHeights[n-1-i]
		idx.sigs[i] = c.entrySig(sm, i)
		if idx.ests[i] != h {
			idx.ests[i] = h
			dirty = true
		}
	}
	if dirty {
		for i := start; i < n; i++ {
			idx.prefix[i+1] = idx.prefix[i] + idx.ests[i]
		}
	}
	total := idx.prefix[n]
	skip := collected - height
	if skip < 0 {
		skip = 0
	}
	var out []Line
	for i := start; i < n && len(out) < height; i++ {
		block := c.block(sm, i, width)
		if skip >= len(block) {
			skip -= len(block)
			continue
		}
		for j := skip; j < len(block) && len(out) < height; j++ {
			out = append(out, block[j])
		}
		skip = 0
	}
	top := total - height
	if top < 0 {
		top = 0
	}
	return ViewportLinesResult{
		Lines:   out,
		Top:     top,
		Total:   total,
		Layouts: c.LayoutCalls - before,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
