package app

import (
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/markdown"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

type markdownSegment struct {
	code bool
	lang string
	body string
}

// newTranscriptCache wires completed assistant entries to glamour-rendered
// Markdown lines so height index, viewport slicing and search all use the same
// visual rows. Streaming tail entries and raw-markdown mode use plain layout.
func (m *Model) newTranscriptCache() *transcript.RenderCache {
	c := transcript.NewRenderCache()
	c.BlockGap = 1
	if m.compactMode {
		c.BlockGap = 0
	}
	c.HideThinking = !m.showThinkingBlocks
	c.ThinkingMaxWidth = m.maxThoughtsWidth
	if m.toolDensity != "" && m.toolDensity != "compact-all-grouped" {
		c.ToolExpanded = m.effectiveToolExpanded
	}
	c.AssistantCustom = func(sm *reducer.SessionModel, i int) bool {
		e := &sm.Entries[i]
		if m.rawMarkdown || e.Kind != reducer.EntryAssistantText || strings.TrimSpace(e.Text) == "" {
			return false
		}
		return !(m.isWorking(sm.SessionID) && i == len(sm.Entries)-1)
	}
	c.LayoutAssistant = func(sm *reducer.SessionModel, i int, width int) []transcript.Line {
		return renderAssistantBlockWithTabs(&sm.Entries[i], width, m.cfg.Theme, m.tabWidth)
	}
	return c
}

// renderAssistantBlock converts one completed assistant entry into exact
// visual lines: prose via glamour and fenced code via syntax-styled hardwrapped
// lines with a calm `│ ` gutter. Text holds plain content for search.
func renderAssistantBlock(e *reducer.Entry, width int, th theme.Theme) []transcript.Line {
	return renderAssistantBlockWithTabs(e, width, th, 4)
}

func renderAssistantBlockWithTabs(e *reducer.Entry, width int, th theme.Theme, tabWidth int) []transcript.Line {
	width = max(width, 1)
	mkLine := func(styled string) transcript.Line {
		styled = textutil.Truncate(styled, width)
		return transcript.Line{
			Text: strings.TrimRight(xansi.Strip(styled), " \t"), Styled: styled,
			Markdown: true, EntryID: e.ID, Kind: e.Kind,
		}
	}
	blank := transcript.Line{EntryID: e.ID, Kind: e.Kind, Markdown: true}

	segs := splitMarkdownSegments(e.Text)
	var blocks [][]transcript.Line
	for _, seg := range segs {
		if strings.TrimSpace(seg.body) == "" {
			continue
		}
		if !seg.code {
			rich := markdown.Render(seg.body, width, th)
			block := make([]transcript.Line, 0, len(rich))
			prevBlank := true
			for _, l := range rich {
				plain := strings.TrimRight(xansi.Strip(l), " \t")
				if strings.TrimSpace(plain) == "" {
					if !prevBlank {
						block = append(block, blank)
					}
					prevBlank = true
					continue
				}
				block = append(block, mkLine(l))
				prevBlank = false
			}
			for len(block) > 0 && strings.TrimSpace(block[len(block)-1].Text) == "" {
				block = block[:len(block)-1]
			}
			if len(block) > 0 {
				blocks = append(blocks, block)
			}
			continue
		}

		rich := markdown.RenderCodeBlockTabWidth(seg.body, seg.lang, width, tabWidth, th)
		block := make([]transcript.Line, 0, len(rich))
		for _, l := range rich {
			plain := strings.TrimPrefix(strings.TrimRight(xansi.Strip(l), " \t"), "│ ")
			block = append(block, transcript.Line{
				Text: plain, Styled: l, Markdown: true, EntryID: e.ID, Kind: e.Kind,
			})
		}
		blocks = append(blocks, block)
	}

	total := 0
	for i, b := range blocks {
		if i > 0 {
			total++
		}
		total += len(b)
	}
	out := make([]transcript.Line, 0, max(total, 1))
	for i, b := range blocks {
		if i > 0 {
			out = append(out, blank)
		}
		out = append(out, b...)
	}
	if len(out) == 0 {
		out = append(out, blank)
	}
	return out
}

// splitMarkdownSegments splits CommonMark source into prose and fenced code
// segments so code fences never reach prose layout heuristics.
func splitMarkdownSegments(src string) []markdownSegment {
	var segs []markdownSegment
	var prose, code []string
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	lang := ""

	flushProse := func() {
		if len(prose) > 0 {
			segs = append(segs, markdownSegment{body: strings.Join(prose, "\n")})
			prose = nil
		}
	}
	flushCode := func() {
		segs = append(segs, markdownSegment{code: true, lang: lang, body: strings.Join(code, "\n")})
		code = nil
	}

	for line := range strings.SplitSeq(src, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimLeft(line, " ")
		if !inFence {
			ch, n, info, ok := fenceOpen(trimmed)
			if ok {
				flushProse()
				inFence, fenceChar, fenceLen, lang = true, ch, n, info
				continue
			}
			prose = append(prose, line)
			continue
		}
		if fenceClose(trimmed, fenceChar, fenceLen) {
			flushCode()
			inFence = false
			continue
		}
		code = append(code, line)
	}
	if inFence {
		flushCode()
	} else {
		flushProse()
	}
	return segs
}

func fenceOpen(trimmed string) (ch byte, n int, info string, ok bool) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, "", false
	}
	ch = trimmed[0]
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	info = strings.TrimSpace(trimmed[n:])
	return ch, n, info, true
}

func fenceClose(trimmed string, ch byte, n int) bool {
	count := 0
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	return count >= n && strings.TrimSpace(trimmed[count:]) == ""
}
