package app

import (
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/commands"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/status"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func statusItems(names []string) []status.Item {
	if len(names) == 0 {
		names = config.DefaultStatusLine
	}
	seen := map[status.Item]bool{}
	var items []status.Item
	valid := map[string]status.Item{
		"model":        status.ItemModel,
		"context":      status.ItemContext,
		"cwd":          status.ItemCWD,
		"git":          status.ItemGit,
		"turn-timer":   status.ItemTurnTimer,
		"session-name": status.ItemSessionName,
		"connection":   status.ItemConnection,
	}
	for _, name := range names {
		it, ok := valid[strings.ToLower(strings.TrimSpace(name))]
		if !ok || seen[it] {
			continue
		}
		seen[it] = true
		items = append(items, it)
	}
	// HEAD's status renderer always places the connection badge first and never
	// drops it, but only when ItemConnection is present in the item list.
	if !seen[status.ItemConnection] {
		items = append(items, status.ItemConnection)
	}
	return items
}

// statusState builds the semantic status-line data from the active roster row.
func (m *Model) statusState() status.State {
	sid := m.activeSessionID()
	st := status.State{
		SessionName: sid,
		ConnState:   "ready",
	}
	switch m.state.Conn.State {
	case "connecting", "reconnecting":
		st.ConnState = "reconnecting"
	case "closed", "offline":
		st.ConnState = "closed"
	}
	if row, ok := m.state.Roster[sid]; ok {
		st.Model = row.ModelID
		st.CWD = row.Cwd
		st.SessionName = row.Title
		st.ContextPercent = row.ContextPercent
		st.GitBranch = row.GitBranch
		if row.Activity == "working" {
			st.TurnElapsed = time.Duration(m.turnSeconds(sid)) * time.Second
		}
	}
	return st
}

func (m *Model) renderStatusLine(width int) string {
	st := m.statusState()
	items := statusItems(m.uiConfig.UI.StatusLine)
	// A 0% context placeholder carries no information in this C/S client;
	// the dashboard footer additionally omits model/session chrome.
	filtered := items[:0]
	sid := m.activeSessionID()
	liveTimer := m.state.View == reducer.ViewSession && m.isWorking(sid) && !m.uiConfig.UI.StatusLineExplicit
	for _, it := range items {
		if it == status.ItemModel && m.modelChooser() != nil {
			continue // the chooser already marks the current model
		}
		if it == status.ItemContext && st.ContextPercent <= 0 {
			continue
		}
		if m.state.View == reducer.ViewDashboard &&
			(it == status.ItemModel || it == status.ItemContext) {
			continue
		}
		if liveTimer && it == status.ItemTurnTimer {
			continue
		}
		filtered = append(filtered, it)
	}
	items = filtered
	return status.RenderStatusLine(items, st, width)
}

// paintFooterHints paints key hints with the key in normal contrast and the
// label muted, fitting into width by dropping unpinned hints first.
func paintFooterHints(th theme.Theme, hints []shortcuts.Hint, width int) string {
	kept := shortcuts.Fit(hints, width)
	if len(kept) == 0 {
		return ""
	}
	renderPart := func(h shortcuts.Hint, withLabel bool) string {
		key := paint(th, "", false, h.Keys)
		label := strings.TrimPrefix(h.Label, " ")
		if !withLabel || label == "" {
			return key
		}
		return key + " " + paint(th, "muted", false, label)
	}
	sep := paint(th, "muted", false, " · ")
	parts := make([]string, len(kept))
	for i, h := range kept {
		parts[i] = renderPart(h, true)
	}
	for len(parts) > 1 && textutil.Width(strings.Join(parts, sep)) > width {
		parts = parts[:len(parts)-1]
	}
	if textutil.Width(strings.Join(parts, sep)) > width && len(parts) == 1 {
		parts[0] = renderPart(kept[0], false)
	}
	return textutil.Truncate(strings.Join(parts, sep), width)
}

// renderSlashPalette renders slash entries in Grok Build's inline completion
// style: 4-cell marker area ("  ❯ " on selected, spaces otherwise), command name
// with accent-matched query letters, muted argument hint, and a fixed left
// column width so descriptions line up in one clean column.
func renderSlashPalette(items []rankedCommand, selected, width int, th theme.Theme, query ...string) string {
	if width < 1 {
		width = 1
	}
	q := ""
	if len(query) > 0 {
		q = strings.TrimPrefix(strings.TrimSpace(query[0]), "/")
	}
	leftFieldW := clampInt(width*28/100, 14, 32)
	markerW := 4 // "  ❯ " or "    "
	gapW := 2
	descOffset := markerW + leftFieldW + gapW

	lines := make([]string, 0, len(items))
	for i, item := range items {
		spec := item.Spec
		marker := "    "
		if i == selected {
			marker = "  " + paint(th, "accent", true, "❯ ")
		}
		nameStyled := styleSlashName(th, "/"+spec.Name, q, i == selected && item.Available)
		hintStyled := ""
		if spec.ArgHint != "" {
			hintStyled = paint(th, "muted", false, " "+spec.ArgHint)
		}
		shownLeft := textutil.Truncate(nameStyled+hintStyled, leftFieldW)
		midGap := strings.Repeat(" ", maxInt(descOffset-markerW-textutil.Width(shownLeft), 1))

		descText := spec.Description
		if spec.Source == "skill" {
			descText += " [skill]"
		}
		if !item.Available {
			descText += " [unavailable]"
			shownLeft = paint(th, "muted", false, nameStyled+hintStyled)
		}
		line := marker + shownLeft + midGap + paint(th, "muted", false, descText)
		lines = append(lines, textutil.Truncate(line, width))
	}
	return strings.Join(lines, "\n")
}

func styleSlashName(th theme.Theme, name, query string, selected bool) string {
	if query != "" {
		lower := strings.ToLower(name)
		idx := strings.Index(lower, strings.ToLower(query))
		if idx >= 0 {
			end := idx + len(query)
			return paint(th, "", selected, name[:idx]) +
				paint(th, "accent", true, name[idx:end]) +
				paint(th, "", selected, name[end:])
		}
	}
	return paint(th, "", selected, name)
}

// renderArgPalette draws the inline closed-set argument combobox above the
// composer, reusing the picker's fuzzy filter and current-item marker (0846).
func renderArgPalette(p *pickerModal, selected, width int, th theme.Theme) string {
	if p == nil {
		return ""
	}
	if p.Loading {
		return paint(th, "muted", false, "Loading models…")
	}
	if width < 1 {
		width = 1
	}
	items := p.filtered()
	lines := make([]string, 0, maxInt(len(items), 1))
	for i, it := range items {
		marker := "  "
		if i == selected {
			marker = paint(th, "accent", true, "❯ ")
		}
		current := "  "
		if it.ID == p.Current {
			current = paint(th, "success", false, "● ")
		}
		label := pickerFirstText(it.Label, it.ID)
		if i == selected {
			label = paint(th, "accent", true, label)
		}
		line := marker + current + label
		if pickerShowsDescription(it) {
			line += " " + paint(th, "muted", false, it.Description)
		}
		lines = append(lines, textutil.Truncate(line, width))
	}
	if len(items) == 0 {
		filter := strings.TrimSpace(p.Filter)
		switch {
		case filter != "" && p.Kind != pickerKindEffort:
			lines = append(lines, paint(th, "muted", false,
				"  (no matching items) · Enter applies \""+filter+"\" as custom value"))
		case p.Kind != pickerKindEffort:
			lines = append(lines, paint(th, "muted", false,
				"  (no matching items) · type a custom ID · Enter to apply"))
		default:
			lines = append(lines, paint(th, "muted", false, "  (no matching items)"))
		}
	}
	return strings.Join(lines, "\n")
}

func renderAtPalette(cands []commands.FileMatch, selected, width int, th theme.Theme) string {
	if width < 1 {
		width = 1
	}
	lines := make([]string, 0, len(cands))
	for i, c := range cands {
		marker := "  "
		if i == selected {
			marker = paint(th, "accent", true, "❯ ")
		}
		label := commands.ATTrigger + c.Path
		if i == selected {
			lines = append(lines, textutil.Truncate(marker+paint(th, "accent", true, label), width))
		} else {
			lines = append(lines, textutil.Truncate(marker+paint(th, "", false, label), width))
		}
	}
	if len(cands) == 0 {
		lines = append(lines, paint(th, "muted", false, "  (no matching files)"))
	}
	return strings.Join(lines, "\n")
}
