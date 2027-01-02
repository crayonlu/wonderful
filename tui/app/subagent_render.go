package app

import (
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/subagents"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// childBanner is the read-only action bar shown in place of the prompt line.
const childBanner = "Esc returns to parent"

// renderSubagentDetail renders the parent's subagent activity cards or the
// read-only child observation view using HEAD's pure subagents helpers.
func (m *Model) renderSubagentDetail(sid string, sm *reducer.SessionModel, width, height int) string {
	if sm == nil {
		return ""
	}
	if sm.IsChild {
		return m.renderChildDetail(sid, sm, width, height)
	}
	return m.renderParentDetail(sid, sm, width, height)
}

func (m *Model) renderParentDetail(sid string, sm *reducer.SessionModel, width, height int) string {
	title := sid
	if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
		title = row.Title
	}
	th := m.cfg.Theme
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
	lines := m.sessionHeaderLines(title, width)
	if height >= 14 {
		lines = append(lines, "")
	}
	var search []string
	if m.searchActive {
		search = []string{insetLine(m.renderSearchBar(inner), pad, width)}
	}

	var cards []string
	if len(sm.SubagentIDs) > 0 {
		cards = append(cards, insetLine(paint(th, "accent", true, "Subagents ("+strconv.Itoa(len(sm.SubagentIDs))+")"), pad, width))
		cards = append(cards, insetLine(horizontalRule(th, inner, ""), pad, width))
		for i, id := range sm.SubagentIDs {
			v, ok := sm.Subagents[id]
			if !ok {
				continue
			}
			selected := i == m.subagentSelected
			marker := selectMarkerIdle
			slot := ""
			if selected {
				marker = selectMarker
				slot = "accent"
			}
			cards = append(cards, insetLine(paint(th, slot, selected,
				textutil.Truncate(marker+subagents.RenderCard(v), inner)), pad, width))
		}
	}
	composer := m.renderSessionComposer(sid, width, height, len(lines)+len(search))
	reserved := 1
	preComposerGap := 0
	if height >= 12 {
		preComposerGap = 1
	}
	body := height - len(lines) - len(search) - len(composer) - reserved - preComposerGap - len(cards)
	if body < 0 {
		preComposerGap = 0
		body = height - len(lines) - len(search) - len(composer) - reserved - len(cards)
	}
	if body < 0 {
		body = 0
	}
	cardLines := minInt(len(cards), maxInt(height-len(lines)-len(search)-len(composer)-reserved, 0))
	if cardLines < len(cards) {
		body = 0
	}
	viewStart := len(lines)
	lines = append(lines, m.styledViewport(sm, width, body, m.scrollTop, viewStart)...)
	if preComposerGap > 0 {
		lines = append(lines, "")
	}
	lines = append(lines, cards[:cardLines]...)
	lines = append(lines, search...)
	for len(lines) < height-len(composer)-1 {
		lines = append(lines, "")
	}
	m.composerTop = len(lines)
	lines = append(lines, composer...)
	lines = append(lines, "")
	return strings.Join(finalizeScreen(lines, width, height), "\n")
}

func (m *Model) renderChildDetail(sid string, sm *reducer.SessionModel, width, height int) string {
	th := m.cfg.Theme
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
	v := m.parentSubagentView(sm)
	banner := subagents.RenderChildBanner(sm, v)
	lines := m.sessionHeaderLines(banner, width)
	action := childBanner
	var stateInfo string
	if v != nil {
		if v.HasCancelCap {
			action = "Ctrl+X cancels · " + childBanner
		}
		if v.State != "" {
			stateInfo = v.State
		}
	}
	composer := []string{
		insetLine(horizontalRule(th, inner, ""), pad, width),
		insetLine(paint(th, "accent", true, selectMarker)+paint(th, "", false, textutil.Truncate(action, maxInt(inner-2, 1))), pad, width),
	}
	if stateInfo != "" {
		composer = append(composer, insetLine(paint(th, "muted", false, textutil.Truncate(stateInfo, inner)), pad, width))
	}
	body := clampInt(height-len(lines)-len(composer)-1, 0, maxHeight)
	viewStart := len(lines)
	lines = append(lines, m.styledViewport(sm, width, body, m.scrollTop, viewStart)...)
	m.composerTop = len(lines)
	lines = append(lines, composer...)
	lines = append(lines, "")
	return strings.Join(finalizeScreen(lines, width, height), "\n")
}

func (m *Model) parentSubagentView(sm *reducer.SessionModel) *reducer.SubagentView {
	if sm == nil || sm.ParentSessionID == "" {
		return nil
	}
	parent := m.state.Sessions[sm.ParentSessionID]
	if parent == nil {
		return nil
	}
	v, ok := parent.Subagents[sm.SessionID]
	if !ok {
		return nil
	}
	return &v
}
