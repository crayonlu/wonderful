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
	title := "wonderful / " + sid
	if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
		title = "wonderful / " + row.Title
	}
	th := m.cfg.Theme
	lines := m.sessionHeaderLines(title, width)
	composer := m.renderComposerLines(sid, width)
	var search []string
	if m.searchActive {
		search = []string{m.renderSearchBar(width)}
	}

	var cards []string
	if len(sm.SubagentIDs) > 0 {
		cards = append(cards, paint(th, "accent", true, "子代理活动 ("+strconv.Itoa(len(sm.SubagentIDs))+")"))
		for i, id := range sm.SubagentIDs {
			v, ok := sm.Subagents[id]
			if !ok {
				continue
			}
			selected := i == m.subagentSelected
			marker := "  "
			if selected {
				marker = "› "
			}
			cards = append(cards, paint(th, "accent", selected,
				textutil.Truncate(marker+subagents.RenderCard(v), width)))
		}
	}
	body := clampInt(height-len(lines)-len(search)-len(composer)-1, 0, maxHeight)
	cardLines := minInt(len(cards), body)
	lines = append(lines, m.styledViewport(sm, width, body-cardLines, m.scrollTop)...)
	for len(lines) < height-len(search)-len(composer)-1-cardLines {
		lines = append(lines, "")
	}
	lines = append(lines, cards[:cardLines]...)
	for len(lines) < height-len(search)-len(composer)-1 {
		lines = append(lines, "")
	}
	lines = append(lines, search...)
	m.composerTop = len(lines)
	lines = append(lines, composer...)
	lines = append(lines, "")
	return strings.Join(finalizeScreen(lines, width, height), "\n")
}

func (m *Model) renderChildDetail(sid string, sm *reducer.SessionModel, width, height int) string {
	th := m.cfg.Theme
	v := m.parentSubagentView(sm)
	banner := subagents.RenderChildBanner(sm, v)
	lines := m.sessionHeaderLines(banner, width)
	action := childBanner
	info := "read-only observer"
	if v != nil {
		if v.HasCancelCap {
			action = "Ctrl+X cancels · " + childBanner
		}
		info += " · " + v.State
	}
	composer := []string{
		paint(th, "muted", false, strings.Repeat("─", width)),
		paint(th, "accent", true, "› ") + paint(th, "", false, textutil.Truncate(action, width-2)),
		paint(th, "muted", false, textutil.Truncate(info, width)),
	}
	body := clampInt(height-len(lines)-len(composer)-1, 0, maxHeight)
	lines = append(lines, m.styledViewport(sm, width, body, m.scrollTop)...)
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
