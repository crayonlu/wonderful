package app

import (
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/subagents"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/transcript"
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
	lines := []string{textutil.Truncate(title, width)}
	var cards []string
	if len(sm.SubagentIDs) > 0 {
		cards = append(cards, textutil.Truncate("子代理活动 ("+strconv.Itoa(len(sm.SubagentIDs))+")", width))
		for i, id := range sm.SubagentIDs {
			v, ok := sm.Subagents[id]
			if !ok {
				continue
			}
			marker := "  "
			if i == m.subagentSelected {
				marker = "› "
			}
			cards = append(cards, textutil.Truncate(marker+subagents.RenderCard(v), width))
		}
	}
	body := clampInt(height-3, 0, maxHeight)
	cardLines := minInt(len(cards), body)
	lines = append(lines, m.transcriptLines(sm, width, body-cardLines)...)
	lines = append(lines, cards[:cardLines]...)
	for len(lines) < height-2 {
		lines = append(lines, "")
	}
	lines = append(lines, textutil.Truncate("> "+m.draftOf(sid), width))
	lines = append(lines, textutil.Truncate("wf.server.v1", width))
	return finalizeScreen(lines, width, height)
}

func (m *Model) renderChildDetail(sid string, sm *reducer.SessionModel, width, height int) string {
	v := m.parentSubagentView(sm)
	banner := subagents.RenderChildBanner(sm, v)
	lines := []string{textutil.Truncate(banner, width)}
	lines = append(lines, m.transcriptLines(sm, width, clampInt(height-3, 0, maxHeight))...)
	action := childBanner
	info := "read-only observer"
	if v != nil {
		if v.HasCancelCap {
			action = "Ctrl+X cancels · " + childBanner
		}
		info += " · " + v.State
	}
	lines = append(lines, textutil.Truncate(action, width))
	lines = append(lines, textutil.Truncate(info, width))
	return finalizeScreen(lines, width, height)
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

func (m *Model) transcriptLines(sm *reducer.SessionModel, width, body int) []string {
	out := make([]string, 0, body)
	if body <= 0 {
		return out
	}
	top := m.scrollTop
	if m.followTail {
		total := transcript.EstimateTotalHeight(sm, width, m.cache)
		if t := total - body; t > 0 {
			top = t
		} else {
			top = 0
		}
	}
	res := transcript.RenderViewport(sm, width, body, top, m.cache)
	for i := 0; i < body; i++ {
		if i < len(res.Lines) {
			out = append(out, res.Lines[i])
		} else {
			out = append(out, "")
		}
	}
	return out
}

func finalizeScreen(lines []string, width, height int) string {
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Pad(lines[i], width)
	}
	return strings.Join(lines, "\n")
}
