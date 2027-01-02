package app

import (
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// sessionViewportHeight returns the visible transcript viewport height for the
// active session, matching renderSessionLines and subagent detail views so
// scroll bounds, PgUp/PgDn, and mouse wheel math never diverge from rendering.
func (m *Model) sessionViewportHeight() int {
	width := clampInt(m.size.Width, minWidth, maxWidth)
	height := clampInt(m.size.Height, minHeight, maxHeight)
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]
	if sm != nil && sm.IsChild {
		// Child detail: 2 header rows, 3 banner/action rows, 1 footer row.
		return maxInt(height-2-3-1, 1)
	}
	if sm != nil && len(sm.SubagentIDs) > 0 {
		return maxInt(m.parentSubagentViewportHeight(sid, sm, width, height), 1)
	}
	return maxInt(m.computeSessionLayout(sid, width, height).body, 1)
}

func (m *Model) parentSubagentViewportHeight(sid string, sm *reducer.SessionModel, width, height int) int {
	headerRows := 2
	if height >= 14 {
		headerRows = 3
	}
	searchRows := 0
	if m.searchActive {
		searchRows = 1
	}
	cardRows := 2
	for _, id := range sm.SubagentIDs {
		if _, ok := sm.Subagents[id]; ok {
			cardRows++
		}
	}
	composerRows := len(m.renderSessionComposer(sid, width, height, headerRows+searchRows))
	reserved := 1
	preComposerGap := 0
	if height >= 12 {
		preComposerGap = 1
	}
	body := height - headerRows - searchRows - composerRows - reserved - preComposerGap - cardRows
	if body < 0 {
		preComposerGap = 0
		body = height - headerRows - searchRows - composerRows - reserved - cardRows
	}
	if body < 0 {
		body = 0
	}
	if availCards := maxInt(height-headerRows-searchRows-composerRows-reserved, 0); availCards < cardRows {
		body = 0
	}
	return body
}

// scrollSession moves the transcript viewport according to the resolved
// scrollback action, including real user-turn jumps and half-page scrolls (0850).
func (m *Model) scrollSession(sid string, act keyAction) {
	m.pinnedSendTop = false
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	body := m.sessionViewportHeight()
	width := m.transcriptWrapWidth(clampInt(m.size.Width, minWidth, maxWidth))
	total := transcript.EstimateTotalHeight(sm, width, m.cache)
	maxTop := maxInt(total-body, 0)
	top := m.scrollTop
	follow := m.followTail
	switch act {
	case actMoveUp:
		if follow {
			top = maxTop
		}
		top, follow = top-1, false
	case actMoveDown:
		if follow {
			top = maxTop
		}
		top, follow = top+1, true
	case actPrevTurn, actNextTurn:
		// While following the tail m.scrollTop is stale; anchor jumps at maxTop.
		if follow {
			top = maxTop
		}
		dir := -1
		if act == actNextTurn {
			dir = 1
		}
		starts := transcript.TurnStarts(sm, width, m.cache)
		top = transcript.JumpTurnTop(starts, top, dir, maxTop)
		follow = dir > 0
	case actPageUp:
		if follow {
			top = maxTop
		}
		top, follow = top-body, false
	case actPageDown:
		if follow {
			top = maxTop
		}
		top, follow = top+body, true
	case actHalfPageUp, actHalfPageDown:
		if follow {
			top = maxTop
		}
		delta := maxInt(body/2, 1)
		if act == actHalfPageUp {
			top, follow = top-delta, false
		} else {
			top, follow = top+delta, true
		}
	case actTop:
		top, follow = 0, false
	case actBottom:
		top, follow = maxTop, true
	}
	m.scrollTop = clampInt(top, 0, maxTop)
	m.followTail = m.scrollTop >= maxTop
}

// toggleToolCard toggles the first visible tool card on screen (falling back to
// the last tool card when no card is visible).
func (m *Model) toggleToolCard(sid string) { m.setToolCardState(sid, -1) }

// foldToolCard applies an explicit collapse (false) or expand (true) direction
// to the visible target card (Vim h/l).
func (m *Model) foldToolCard(sid string, expand bool) {
	m.setToolCardState(sid, map[bool]int{true: 1, false: 0}[expand])
}

func (m *Model) setToolCardState(sid string, mode int) {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	target := -1
	// Prefer a tool card currently visible in the viewport, topmost first.
	for y := 0; y < m.size.Height; y++ {
		id := m.transcriptRowEntry[y]
		if id == "" {
			continue
		}
		for i := range sm.Entries {
			if sm.Entries[i].ID == id && sm.Entries[i].Kind == reducer.EntryToolCall {
				target = i
				break
			}
		}
		if target >= 0 {
			break
		}
	}
	if target < 0 {
		for i := len(sm.Entries) - 1; i >= 0; i-- {
			if sm.Entries[i].Kind == reducer.EntryToolCall {
				target = i
				break
			}
		}
	}
	if target < 0 {
		return
	}
	c := *sm
	c.Entries = append([]reducer.Entry(nil), sm.Entries...)
	curExpanded := c.Entries[target].Expanded
	if m.toolDensity != "" && m.toolDensity != "compact-all-grouped" {
		curExpanded = m.effectiveToolExpanded(sm, target)
	}
	nextExpanded := mode == 1 || (mode < 0 && !curExpanded)
	c.Entries[target].Expanded = nextExpanded
	m.recordToolToggle(sm, c.Entries[target].ID, nextExpanded)
	m.state.Sessions[sid] = &c
}
