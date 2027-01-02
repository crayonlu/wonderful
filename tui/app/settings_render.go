package app

import (
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/settings"
	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// settingsFooterHints returns nil because Grok's Settings renders its own
// two-line hint bar inside the card bottom instead of the global footer bar.
func (m *Model) settingsFooterHints() []shortcuts.Hint { return nil }

type settingsHintPair struct{ key, label string }

func (m *Model) settingsHintGroups() []settingsHintPair {
	s := m.settings
	if s.EditInt {
		return []settingsHintPair{{"type", "number"}, {"Enter", "commit"}, {"Esc", "revert"}}
	}
	if s.Choosing {
		return []settingsHintPair{
			{"↑/↓", "nav"}, {"Enter", "select"}, {"double-click", "select"},
			{"Esc", "cancel"}, {"d", "reset"},
		}
	}
	if s.Filtering {
		return []settingsHintPair{
			{"type", "to filter"}, {"↑/↓", "nav"}, {"Backspace", "edit"},
			{"Enter", "commit"}, {"Esc", "clear"},
		}
	}
	if s.Filter != "" {
		return []settingsHintPair{
			{"↑/↓/j/k", "nav"}, {"Enter", "edit"}, {"/", "search"},
			{"d", "reset"}, {"Esc", "clear"},
		}
	}
	return []settingsHintPair{
		{"↑/↓/j/k", "nav"}, {"g/G", "top/btm"}, {"Space", "toggle"},
		{"Enter", "edit"}, {"→", "expand"}, {"/", "search"},
		{"d", "reset"}, {"F2/Esc", "close"},
	}
}

func paintSettingsHintGroups(th theme.Theme, groups []settingsHintPair) string {
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		part := paint(th, "", true, g.key)
		if g.label != "" {
			part += paint(th, "muted", false, " "+g.label)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, paint(th, "muted", false, "  |  "))
}

func (m *Model) settingsHintLines(th theme.Theme, innerW, maxRows int) []string {
	groups := m.settingsHintGroups()
	if innerW < 44 {
		s := m.settings
		if s.Choosing {
			groups = []settingsHintPair{{"Enter", "apply"}, {"Esc", "cancel"}}
		} else if s.Filtering {
			groups = []settingsHintPair{{"Enter", "ok"}, {"Esc", "clear"}}
		} else {
			groups = []settingsHintPair{{"Space", "toggle"}, {"/", "search"}, {"Esc", "close"}}
		}
	}
	var packed [][]settingsHintPair
	cur := []settingsHintPair{}
	for _, g := range groups {
		cand := append(append([]settingsHintPair(nil), cur...), g)
		if len(cur) > 0 && textutil.Width(paintSettingsHintGroups(th, cand)) > innerW-4 {
			packed = append(packed, cur)
			cur = []settingsHintPair{g}
		} else {
			cur = cand
		}
	}
	if len(cur) > 0 {
		packed = append(packed, cur)
	}
	for len(packed) > maxRows && len(packed) >= 2 {
		last := append(append([]settingsHintPair(nil), packed[len(packed)-2]...), packed[len(packed)-1]...)
		packed = append(packed[:len(packed)-2], last)
	}
	out := make([]string, 0, len(packed))
	for _, p := range packed {
		line := paintSettingsHintGroups(th, p)
		padLeft := maxInt((innerW-textutil.Width(line))/2, 0)
		out = append(out, strings.Repeat(" ", padLeft)+line)
	}
	return out
}

type settingsFlowItem struct {
	isHeader bool
	section  int
	visPos   int // index into s.Visible() when !isHeader
	rowIdx   int // index into s.Rows when !isHeader
}

func (m *Model) renderSettingsOverlay(width, height int) []string {
	th := m.cfg.Theme
	out := make([]string, maxInt(height, 1))
	m.settingsScreenClick = map[int]int{}

	if width < 28 {
		return m.renderSettingsTiny(width, height, out, th)
	}
	boxW := modalWidthCapped(width, modalMaxWidth)
	left := maxInt((width-boxW)/2, 0)
	top := 2
	if height < 16 {
		top = 1
	}
	limitY := modalAvailHeight(height, m.composerTop)
	boxH := maxInt(limitY-top-1, 5)
	if top+boxH > limitY {
		boxH = maxInt(limitY-top, 4)
	}
	innerW := maxInt(boxW-2, 4)
	innerH := maxInt(boxH-2, 1)

	hintLines := m.settingsHintLines(th, innerW, 2)
	blankCount := minInt(2, maxInt(innerH-len(hintLines)-3, 0))
	footerBlock := make([]string, 0, len(hintLines)+blankCount+1)
	if blankCount >= 1 {
		footerBlock = append(footerBlock, "")
	}
	footerBlock = append(footerBlock, m.settingsTipLine(th, innerW))
	if blankCount >= 2 {
		footerBlock = append(footerBlock, "")
	}
	footerBlock = append(footerBlock, hintLines...)

	mainRows := maxInt(innerH-len(footerBlock), 1)
	mainLines, mainClicks := m.buildSettingsMainBody(innerW, mainRows)
	mainLines = fitSettingsStrings(mainLines, mainRows)
	mainClicks = fitSettingsInts(mainClicks, mainRows)

	blankBody := strings.Repeat(" ", innerW)
	body := make([]string, innerH)
	for i := range body {
		body[i] = blankBody
	}
	for i := 0; i < mainRows && i < innerH; i++ {
		body[i] = textutil.Pad(textutil.Truncate(mainLines[i], innerW), innerW)
		if mainClicks[i] != 0 {
			m.settingsScreenClick[top+1+i] = mainClicks[i]
		}
	}
	fbStart := maxInt(innerH-len(footerBlock), 0)
	for i, l := range footerBlock {
		if fbStart+i < innerH {
			body[fbStart+i] = textutil.Pad(textutil.Truncate(l, innerW), innerW)
		}
	}
	return m.frameSettingsCard(out, th, left, top, boxW, boxH, innerW, body)
}

func fitSettingsStrings(in []string, n int) []string {
	if len(in) >= n {
		return in[:n]
	}
	out := make([]string, n)
	copy(out, in)
	return out
}

func fitSettingsInts(in []int, n int) []int {
	if len(in) >= n {
		return in[:n]
	}
	out := make([]int, n)
	copy(out, in)
	return out
}

func (m *Model) settingsTipLine(th theme.Theme, innerW int) string {
	if m.settingsStatusMsg != "" && (m.settingsStatusErr || m.now().Sub(m.settingsSavedAt) < 3*time.Second) {
		slot := "success"
		if m.settingsStatusErr {
			slot = "danger"
		}
		return "   " + paint(th, slot, false, textutil.Truncate(m.settingsStatusMsg, maxInt(innerW-3, 1)))
	}
	m.settingsStatusMsg = ""
	if m.settings.Choosing {
		hint := "Tip · Enter applies the highlighted choice; Esc keeps the current value."
		return "   " + paint(th, "muted", false, textutil.Truncate(hint, maxInt(innerW-3, 4)))
	}
	r := m.settings.SelectedRow()
	if r == nil {
		return ""
	}
	prefix := paint(th, "muted", false, "Tip · ")
	text := textutil.Truncate(r.Description, maxInt(innerW-10, 4))
	return "   " + prefix + paint(th, "muted", false, text)
}

func (m *Model) buildSettingsMainBody(innerW, rows int) ([]string, []int) {
	if m.settings.Choosing {
		return m.buildSettingsDetailBody(innerW, rows)
	}
	if rows < 4 {
		return m.buildSettingsFlowLines(innerW, rows)
	}
	s := m.settings
	th := m.cfg.Theme
	var searchLine string
	switch {
	case s.Filtering:
		searchLine = "   " + paint(th, "muted", false, "search: ") + s.Filter + paint(th, "accent", true, "▏")
	case s.Filter != "":
		searchLine = "   " + paint(th, "muted", false, "search: ") + s.Filter
	default:
		searchLine = "   " + paint(th, "muted", false, "/ to search")
	}
	rule := paint(th, "border", false, strings.Repeat("─", innerW))
	head := []string{"", searchLine, rule}
	flowBudget := maxInt(rows-len(head), 1)
	fl, fc := m.buildSettingsFlowLines(innerW, flowBudget)
	out := append(append([]string(nil), head...), fl...)
	clicks := append(make([]int, len(head)), fc...)
	return out, clicks
}

func (m *Model) buildSettingsFlowLines(innerW, budget int) ([]string, []int) {
	s := m.settings
	th := m.cfg.Theme
	vis := s.Visible()
	if len(vis) == 0 {
		return []string{"  " + paint(th, "muted", false, "No matching settings")}, []int{0}
	}
	s.Selected = min(max(s.Selected, 0), len(vis)-1)

	flow := make([]settingsFlowItem, 0, len(vis)+4)
	lastSec := -1
	selFlow := 0
	for vi, rowIdx := range vis {
		r := &s.Rows[rowIdx]
		if strings.TrimSpace(s.Filter) == "" && r.Tab != lastSec {
			flow = append(flow, settingsFlowItem{isHeader: true, section: r.Tab})
			lastSec = r.Tab
		}
		if vi == s.Selected {
			selFlow = len(flow)
		}
		flow = append(flow, settingsFlowItem{visPos: vi, rowIdx: rowIdx})
	}
	budget = maxInt(minInt(budget, len(flow)), 1)
	if m.settingsScrollFlow == -1 {
		m.settingsScrollFlow = maxInt(selFlow-1, 0)
	}
	first := m.settingsScrollFlow
	if first > selFlow {
		first = selFlow
	}
	if first+budget <= selFlow {
		first = selFlow - budget + 1
	}
	first = minInt(maxInt(first, 0), maxInt(len(flow)-budget, 0))
	m.settingsScrollFlow = first
	end := minInt(first+budget, len(flow))

	labelW := min(maxInt(innerW/2, 12), 40)
	var out []string
	var clicks []int
	for fi := first; fi < end; fi++ {
		item := flow[fi]
		if item.isHeader {
			name := settings.Categories[item.section]
			dashCount := maxInt(innerW-3-textutil.Width(name)-3, 1)
			line := "   " + paint(th, "muted", true, name) + " " +
				paint(th, "border", false, strings.Repeat("─", dashCount))
			out = append(out, textutil.Truncate(line, innerW))
			clicks = append(clicks, -300-item.section)
			continue
		}
		r := &s.Rows[item.rowIdx]
		sel := item.visPos == s.Selected
		out = append(out, settingsRowLine(th, s, r, sel, labelW, innerW))
		clicks = append(clicks, item.rowIdx)
	}
	return out, clicks
}

func settingsRowLine(th theme.Theme, s *settings.State, r *settings.Row, sel bool, labelW, innerW int) string {
	const prefixW = 4 // "  " + "▸ "

	valPlain := ""
	var valStyled string
	switch r.Kind {
	case settings.KindBool:
		if r.Value == "true" {
			valPlain = "On"
			valStyled = paint(th, "", sel, valPlain)
		} else {
			valPlain = "Off"
			valStyled = paint(th, "muted", false, valPlain)
		}
	case settings.KindInt:
		switch {
		case sel && s.EditInt:
			valPlain = s.EditBuf + "▏"
			valStyled = paint(th, "accent", true, valPlain)
		case (r.Key == "ui.max_thoughts_width" || r.Key == "ui.scroll_lines") && r.Value == "0":
			valPlain = "Auto"
			valStyled = paint(th, "", sel, valPlain)
		case r.Key == "ui.outer_hpad" && r.Value == "-1":
			valPlain = "Auto"
			valStyled = paint(th, "", sel, valPlain)
		case r.Key == "ui.max_content_width" && r.Value == "0":
			valPlain = "Full width"
			valStyled = paint(th, "", sel, valPlain)
		default:
			valPlain = r.Value
			valStyled = paint(th, "", sel, valPlain)
		}
	default:
		valPlain = r.OptionLabel()
		valStyled = paint(th, "", sel, valPlain)
	}

	suffixStyled := "      " // 6 cells from value end to inner right edge
	if r.Kind == settings.KindEnum {
		suffixStyled = "  " + paint(th, "muted", false, "›") + "   "
	}

	markerStyled := paint(th, "muted", false, "▸ ")
	if sel {
		if isMono(th) {
			markerStyled = "❯ "
		} else {
			markerStyled = paint(th, "accent", true, "▸ ")
		}
	}
	maxLabelW := maxInt(innerW-prefixW-textutil.Width(valPlain)-6-1, 4)
	labelW = min(labelW, maxLabelW)
	labelStr := textutil.Truncate(r.Label, labelW)
	labelStyled := paint(th, "", sel, labelStr)
	midSpaces := maxInt(innerW-prefixW-textutil.Width(labelStr)-textutil.Width(valPlain)-6, 1)
	return "  " + markerStyled + labelStyled + strings.Repeat(" ", midSpaces) + valStyled + suffixStyled
}

func (m *Model) buildSettingsDetailBody(innerW, rows int) ([]string, []int) {
	s := m.settings
	th := m.cfg.Theme
	r := s.SelectedRow()
	if r == nil {
		return []string{"  " + paint(th, "muted", false, "No matching settings")}, []int{0}
	}
	var lines []string
	var clicks []int
	lines = append(lines, "  "+paint(th, "", true, r.Label))
	clicks = append(clicks, 0)
	for _, dl := range wrapSettingsText(r.Description, maxInt(innerW-4, 10), 4) {
		lines = append(lines, "  "+paint(th, "muted", false, dl))
		clicks = append(clicks, 0)
	}
	lines = append(lines, "")
	clicks = append(clicks, 0)

	if rows <= len(lines) {
		return lines[:maxInt(rows, 1)], clicks[:maxInt(rows, 1)]
	}
	optBudget := maxInt(rows-len(lines), 1)
	type optBlock struct {
		oi    int
		lines []string
	}
	blocks := make([]optBlock, len(r.Options))
	for oi, opt := range r.Options {
		blocks[oi] = optBlock{oi: oi, lines: settingsOptionLines(th, s, r, oi, opt, innerW)}
	}
	cost := func(a, b int) int {
		n := 0
		for i := max(a, 0); i < min(b, len(blocks)); i++ {
			n += len(blocks[i].lines)
		}
		return n
	}
	start := min(max(s.ChoiceIndex, 0), len(blocks)-1)
	for start > 0 && cost(start-1, s.ChoiceIndex+1) <= optBudget {
		start--
	}
	outLines := append([]string(nil), lines...)
	outClicks := append([]int(nil), clicks...)
	used := 0
	for i := start; i < len(blocks) && used < optBudget; i++ {
		if i > s.ChoiceIndex && used+cost(i, i+1) > optBudget {
			break
		}
		used += len(blocks[i].lines)
		for _, l := range blocks[i].lines {
			outLines = append(outLines, l)
			outClicks = append(outClicks, 10000+blocks[i].oi)
		}
	}
	return outLines, outClicks
}

func settingsOptionLines(th theme.Theme, s *settings.State, r *settings.Row, oi int, opt settings.Option, innerW int) []string {
	currentIdx := 0
	for i, o := range r.Options {
		if o.Value == r.Value {
			currentIdx = i
			break
		}
	}
	mark, slot := "○", "muted"
	if oi == currentIdx {
		mark, slot = "●", ""
	}
	if isMono(th) {
		switch {
		case oi == currentIdx && oi == s.ChoiceIndex:
			mark = "◉"
		case oi == s.ChoiceIndex:
			mark = "❯"
		case oi == currentIdx:
			mark = "●"
		default:
			mark = "○"
		}
	}
	markStyled := paint(th, slot, false, mark)
	labelStyled := paint(th, "", oi == s.ChoiceIndex, opt.Label)
	if strings.TrimSpace(opt.Desc) == "" {
		return []string{textutil.Truncate("  "+markStyled+"  "+labelStyled, innerW)}
	}
	descCol := 5 + textutil.Width(opt.Label) + 3
	wrapW := maxInt(innerW-5-textutil.Width(opt.Label)-3, max(innerW-min(descCol, max(innerW/2, 10))-1, 12))
	dl := wrapSettingsText(opt.Desc, wrapW, 3)
	out := make([]string, 0, len(dl))
	firstLine := "  " + markStyled + "  " + labelStyled + paint(th, "muted", false, " · "+dl[0])
	out = append(out, textutil.Truncate(firstLine, innerW))
	for _, cont := range dl[1:] {
		padW := min(descCol, maxInt(innerW-textutil.Width(cont)-1, 4))
		line := strings.Repeat(" ", max(padW, 4)) + paint(th, "muted", false, cont)
		out = append(out, textutil.Truncate(line, innerW))
	}
	return out
}

func wrapSettingsText(text string, width, maxLines int) []string {
	if width < 8 {
		width = 8
	}
	var out []string
	for para := range strings.SplitSeq(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			continue
		}
		cur := words[0]
		for _, w := range words[1:] {
			if textutil.Width(cur)+1+textutil.Width(w) <= width {
				cur += " " + w
			} else {
				out = append(out, cur)
				cur = w
			}
		}
		out = append(out, cur)
	}
	if len(out) == 0 {
		out = []string{""}
	}
	if maxLines > 0 && len(out) > maxLines {
		out = out[:maxLines]
		out[maxLines-1] = textutil.Truncate(out[maxLines-1], maxInt(width-1, 4)) + "…"
	}
	return out
}

func (m *Model) frameSettingsCard(out []string, th theme.Theme, left, top, boxW, boxH, innerW int, body []string) []string {
	s := m.settings
	titleStr := "Settings"
	if s.Choosing {
		if r := s.SelectedRow(); r != nil {
			titleStr = "Settings › " + r.Label
		}
	}
	titleStr = textutil.Truncate(titleStr, maxInt(boxW-16, 4))
	titleW := textutil.Width(titleStr)
	suffixW := textutil.Width(" [✗] ─┐")
	dashCount := maxInt(boxW-3-titleW-suffixW, 0)

	borderPaint := func(str string) string { return paint(th, "border", false, str) }
	topBorder := leftSpaces(left) + borderPaint("┌─ ") + paint(th, "", true, titleStr) +
		borderPaint(" "+strings.Repeat("─", maxInt(dashCount-1, 0))) + borderPaint(" ") + paint(th, "muted", false, "[✗]") + borderPaint(" ─┐")
	if top >= 0 && top < len(out) {
		out[top] = topBorder
	}
	// Inside " [✗] ─┐" (7 cells wide), '[' sits 1 cell into the suffix.
	m.settingsCloseX0 = left + boxW - suffixW + 1
	m.settingsCloseX1 = m.settingsCloseX0 + 3

	for i := 0; i < boxH-2; i++ {
		y := top + 1 + i
		if y < 0 || y >= len(out) {
			continue
		}
		b := body[i]
		b = textutil.Pad(textutil.Truncate(b, innerW), innerW)
		out[y] = leftSpaces(left) + borderPaint("│") + b + borderPaint("│")
	}
	bottomY := top + boxH - 1
	if bottomY >= 0 && bottomY < len(out) {
		out[bottomY] = leftSpaces(left) + borderPaint("└"+strings.Repeat("─", maxInt(boxW-2, 0))+"┘")
	}
	m.settingsBounds = overlayBounds{X: left, Y: top, W: boxW, H: boxH}
	return out
}

func leftSpaces(n int) string { return strings.Repeat(" ", maxInt(n, 0)) }

func (m *Model) renderSettingsTiny(width, height int, out []string, th theme.Theme) []string {
	avail := modalAvailHeight(height, m.composerTop)
	rows := maxInt(minInt(avail-2, 8), 1)
	s := m.settings
	searchTxt := "/ to search"
	if s.Filter != "" || s.Filtering {
		searchTxt = "search: " + s.Filter
	}
	lines := []string{searchTxt}
	vis := s.Visible()
	for i := s.Selected; i >= 0 && i < len(vis) && len(lines) < rows-1; i++ {
		r := &s.Rows[vis[i]]
		mk := "▸ "
		if i == s.Selected {
			mk = "❯ "
		}
		lines = append(lines, mk+r.Label+" "+r.OptionLabel())
	}
	lines = append(lines, "Esc close")
	for i := 0; i < rows && i < len(out); i++ {
		txt := ""
		if i < len(lines) {
			txt = textutil.Truncate(lines[i], maxInt(width, 1))
		}
		out[i] = textutil.Pad(txt, maxInt(width, 1))
	}
	m.settingsBounds = overlayBounds{X: 0, Y: 0, W: maxInt(width, 1), H: maxInt(minInt(rows, len(out)), 1)}
	return out
}
