package app

import (
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// scrollSession moves the transcript viewport according to the resolved
// scrollback action, including real user-turn jumps and half-page scrolls (0850).
func (m *Model) scrollSession(sid string, act keyAction) {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	body := clampInt(m.size.Height-3, 1, maxHeight)
	width := transcriptWrapWidth(clampInt(m.size.Width, minWidth, maxWidth))
	total := transcript.EstimateTotalHeight(sm, width, m.cache)
	maxTop := maxInt(total-body, 0)
	top := m.scrollTop
	follow := m.followTail
	switch act {
	case actMoveUp:
		top, follow = top-1, false
	case actMoveDown:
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
		top, follow = top-body, false
	case actPageDown:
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
	m.followTail = follow && m.scrollTop >= maxTop
}

// toggleToolCard expands or collapses the last tool card in the active
// transcript, revealing inline diff hunks (0825).
func (m *Model) toggleToolCard(sid string) {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	for i := len(sm.Entries) - 1; i >= 0; i-- {
		if sm.Entries[i].Kind == reducer.EntryToolCall {
			c := *sm
			c.Entries = append([]reducer.Entry(nil), sm.Entries...)
			c.Entries[i].Expanded = !c.Entries[i].Expanded
			m.state.Sessions[sid] = &c
			return
		}
	}
}
