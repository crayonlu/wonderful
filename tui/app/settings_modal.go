package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/keybinds"
	"github.com/crayonlu/wonderful/tui/settings"
	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// openSettings opens the interactive settings modal (Grok /settings, F2, Ctrl+,).
func (m *Model) openSettings(initialFilter string) {
	if m.perm != nil || m.ask != nil || m.plan != nil {
		return
	}
	m.closePalette()
	m.helpOpen = false
	m.settingsStatusMsg = ""
	m.settingsStatusErr = false
	st := settings.NewState(m.currentSettingsValues())
	if strings.TrimSpace(initialFilter) != "" {
		st.Filter = initialFilter
		st.Filtering = true
	}
	m.settings = st
}

func (m *Model) closeSettings() {
	m.settings = nil
	m.settingsLineClick = nil
}

func (m *Model) currentSettingsValues() map[string]string {
	u := m.uiConfig.UI
	statusType := m.statusLineType
	if statusType == "" {
		statusType = "builtin"
	}
	doubleEsc := m.doubleEscape
	if doubleEsc == "" {
		doubleEsc = "none"
	}
	return map[string]string{
		"ui.theme":                       firstNonEmpty(u.Theme, "terminal"),
		"ui.auto_dark_theme":             u.AutoDarkTheme,
		"ui.auto_light_theme":            u.AutoLightTheme,
		"ui.compact_mode":                strconv.FormatBool(m.compactMode),
		"ui.show_thinking_blocks":        strconv.FormatBool(m.showThinkingBlocks),
		"ui.tool_call_density":           m.toolDensity,
		"ui.page_flip_on_send":           strconv.FormatBool(m.pageFlipOnSend),
		"ui.shortcut_hints":              m.shortcutHints,
		"ui.status_line.type":            statusType,
		"ui.status_line.has_command":     strconv.FormatBool(m.statusLineCommand != ""),
		"ui.max_thoughts_width":          strconv.Itoa(m.maxThoughtsWidth),
		"ui.tab_width":                   strconv.Itoa(m.tabWidth),
		"ui.scroll_speed":                strconv.Itoa(m.scrollSpeed),
		"ui.scroll_mode":                 firstNonEmpty(u.ScrollMode, "auto"),
		"ui.scroll_lines":                strconv.Itoa(m.scrollLines),
		"ui.invert_scroll":               strconv.FormatBool(m.invertScroll),
		"keys.vim":                       firstNonEmpty(m.vimSetting, "off"),
		"ui.multiline_default":           strconv.FormatBool(m.multilineDefault),
		"ui.follow_up_behavior":          m.followUpBehavior,
		"ui.double_escape":               doubleEsc,
		"ui.single_ctrl_c_quit":          strconv.FormatBool(m.singleCtrlCQuit),
		"ui.default_selected_permission": firstNonEmpty(m.defaultSelectedPerm, "allow_once"),
	}
}

func (m *Model) handleSettingsKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := m.settings
	if s == nil {
		return m, nil
	}
	if act, ok := m.matchKeybinding(keybinds.TableAgentScreen, k); ok && act == "open_settings" {
		m.closeSettings()
		return m, nil
	}
	if k.Code == tea.KeyF2 || isCtrlKey(k, ",") {
		m.closeSettings()
		return m, nil
	}
	if s.EditInt {
		switch {
		case isSubmitKey(k):
			if act := s.CommitIntEdit(); act != nil {
				m.applySettingsAction(act)
			}
		case k.String() == "backspace":
			s.Backspace()
		default:
			for _, r := range printable(k) {
				if r >= '0' && r <= '9' && len(s.EditBuf) < 4 {
					s.EditBuf += string(r)
				}
			}
		}
		return m, nil
	}
	if s.Choosing {
		switch {
		case k.String() == "esc" || (k.Code == tea.KeyEscape && k.Mod == 0):
			s.ResetTransient() // Esc cancel/revert chooser without saving
		case isSubmitKey(k) || k.String() == "space":
			if act := s.CommitChoice(); act != nil {
				m.applySettingsAction(act)
			}
		case k.String() == "up":
			s.Move(-1)
		case k.String() == "down":
			s.Move(1)
		}
		return m, nil
	}
	switch {
	case k.String() == "esc" || (k.Code == tea.KeyEscape && k.Mod == 0):
		if s.Filtering || s.Filter != "" {
			s.Filter = ""
			s.Filtering = false
			s.Selected = 0
			return m, nil
		}
		m.closeSettings()
		return m, nil
	case k.String() == "tab":
		s.SwitchTab(1)
		return m, nil
	case k.String() == "shift+tab":
		s.SwitchTab(-1)
		return m, nil
	case k.String() == "up":
		s.Move(-1)
		return m, nil
	case k.String() == "down":
		s.Move(1)
		return m, nil
	case isCtrlKey(k, "r"):
		if row := s.SelectedRow(); row != nil {
			remove := []string{row.Key}
			if row.Key == "keys.vim" {
				remove = append(remove, "ui.vim_mode")
			}
			s.ResetTransient()
			m.saveSettings(nil, remove, "Reset to default")
		}
		return m, nil
	case k.String() == "backspace":
		if s.Filter != "" {
			s.Backspace()
		}
		return m, nil
	}
	if s.Filtering {
		switch {
		case isSubmitKey(k):
			s.Filtering = false
		case k.String() == "space":
			s.TypeFilter(" ")
		default:
			if text := printable(k); text != "" {
				s.TypeFilter(text)
			}
		}
		return m, nil
	}
	switch {
	case isSubmitKey(k) || k.String() == "space":
		if act := s.Activate(); act != nil {
			m.applySettingsAction(act)
		}
		return m, nil
	case k.String() == "left":
		m.stepSelectedSetting(-1)
		return m, nil
	case k.String() == "right":
		m.stepSelectedSetting(1)
		return m, nil
	default:
		if text := printable(k); text != "" {
			s.TypeFilter(text)
		}
		return m, nil
	}
}

func (m *Model) stepSelectedSetting(dir int) {
	s := m.settings
	if s == nil {
		return
	}
	r := s.SelectedRow()
	if r == nil {
		return
	}
	next, ok := s.CycleStep(r, dir)
	if !ok {
		return
	}
	var v any = next
	switch r.Kind {
	case settings.KindBool:
		v = next == "true"
	case settings.KindInt:
		if n, err := strconv.Atoi(next); err == nil {
			v = int64(n)
		}
	}
	m.applySettingsAction(&settings.Action{Key: r.Key, Value: v})
}

func (m *Model) applySettingsAction(act *settings.Action) {
	if act == nil || m.settings == nil {
		return
	}
	m.saveSettings(map[string]any{act.Key: act.Value}, nil, "Saved")
}

func (m *Model) saveSettings(set map[string]any, remove []string, okMsg string) {
	s := m.settings
	err := config.UpdateSettingsFile(m.tuiConfigPath, set, remove)
	if err != nil {
		m.settingsStatusErr = true
		m.settingsStatusMsg = oneLineText(err.Error())
		return
	}
	uiCfg, loadErr := loadUIConfig(os.Getenv)
	if loadErr != nil {
		m.settingsStatusErr = true
		m.settingsStatusMsg = oneLineText(loadErr.Error())
		return
	}
	m.applyUIPreferences(uiCfg)
	m.cfg.Theme = config.ResolveTheme(m.uiConfig.UI, os.Getenv)
	m.cache = m.newTranscriptCache()
	m.statusLineLastSig = "" // force external command status row refresh
	m.promptVimNormal = false
	m.settingsStatusErr = false
	m.settingsStatusMsg = okMsg + " · " + filepath.Base(m.tuiConfigPath)
	m.settingsSavedAt = m.now()
	if s != nil {
		s.RefreshValues(m.currentSettingsValues())
	}
}

func (m *Model) handleSettingsClick(code int) tea.Cmd {
	s := m.settings
	if s == nil {
		return nil
	}
	switch {
	case code == -200:
		s.SwitchTab(1)
	case code >= 10000:
		optIdx := code - 10000
		s.Choosing = true
		s.ChoiceIndex = optIdx
		if act := s.CommitChoice(); act != nil {
			m.applySettingsAction(act)
		}
	case code >= 0 && code < len(s.Rows):
		vis := s.Visible()
		for pos, rowIdx := range vis {
			if rowIdx == code {
				if s.Selected == pos && !s.Choosing {
					if act := s.Activate(); act != nil {
						m.applySettingsAction(act)
					}
				} else {
					s.ResetTransient()
					s.Filtering = false
					s.Selected = pos
				}
				break
			}
		}
	}
	return nil
}

func settingsOptionLabel(r *settings.Row, val string) string {
	for _, o := range r.Options {
		if o.Value == val {
			return o.Label
		}
	}
	return val
}

func (m *Model) settingsFooterHints() []shortcuts.Hint {
	s := m.settings
	if s == nil {
		return nil
	}
	if s.EditInt {
		return []shortcuts.Hint{
			{Keys: "type", Label: "number", Pinned: true},
			{Keys: "Enter", Label: "commit", Pinned: true},
			{Keys: "Esc", Label: "revert", Pinned: true},
		}
	}
	if s.Choosing {
		return []shortcuts.Hint{
			{Keys: "↑/↓", Label: "select"},
			{Keys: "Enter", Label: "apply", Pinned: true},
			{Keys: "Esc", Label: "cancel", Pinned: true},
		}
	}
	if s.Filtering {
		return []shortcuts.Hint{
			{Keys: "↑/↓", Label: "nav"},
			{Keys: "Backspace", Label: "edit"},
			{Keys: "Enter", Label: "commit", Pinned: true},
			{Keys: "Esc", Label: "clear", Pinned: true},
		}
	}
	if s.Filter != "" {
		return []shortcuts.Hint{
			{Keys: "↑/↓", Label: "nav"},
			{Keys: "Space", Label: "change", Pinned: true},
			{Keys: "Esc", Label: "clear", Pinned: true},
		}
	}
	return []shortcuts.Hint{
		{Keys: "↑/↓", Label: "nav"},
		{Keys: "Tab", Label: "tabs"},
		{Keys: "Space/Enter", Label: "change"},
		{Keys: "^R", Label: "reset"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

func (m *Model) renderSettingsOverlay(width, height int) []string {
	s := m.settings
	th := m.cfg.Theme
	avail := modalAvailHeight(height, m.composerTop)
	maxBody := maxInt(avail-4, 1)
	boxW := modalWidthCapped(width, modalMaxWidth)
	hPad, _ := modalPadding(width, height)
	innerW := maxInt(boxW-2-2*hPad, 1)

	m.settingsLineClick = map[int]int{}
	var body []string
	addLine := func(styled string, click int) int {
		body = append(body, textutil.Truncate(styled, innerW))
		idx := len(body) - 1
		if click != 0 {
			m.settingsLineClick[idx] = click
		}
		return idx
	}

	// Tab bar (clicking switches to the next tab).
	var tabParts []string
	for i, cat := range settings.Categories {
		if i == s.Tab {
			tabParts = append(tabParts, paint(th, "accent", true, cat))
		} else {
			tabParts = append(tabParts, paint(th, "muted", false, cat))
		}
	}
	addLine(strings.Join(tabParts, "   "), -200)

	// Filter line.
	if s.Filtering {
		addLine(paint(th, "accent", false, "Filter: ")+s.Filter+paint(th, "accent", true, "▏"), 0)
	} else if s.Filter != "" {
		addLine(paint(th, "accent", false, "Filter: ")+s.Filter, 0)
	} else {
		addLine(paint(th, "muted", false, "Type to filter settings…"), 0)
	}

	// Reserve the final body line for save status or selected row description.
	blankHeader := maxBody >= 12
	headerLines := 2
	if blankHeader {
		headerLines++
		addLine("", 0)
	}
	availRows := max(maxBody-headerLines-1, 1)

	vis := s.Visible()
	if len(vis) == 0 {
		addLine(paint(th, "muted", false, "No matching settings"), 0)
	} else {
		s.Selected = min(max(s.Selected, 0), len(vis)-1)
		chooserExtra := 0
		if s.Choosing {
			chooserExtra = min(len(s.SelectedRow().Options), max(availRows-1, 0))
		}
		itemCost := func(i int) int {
			if i == s.Selected {
				return 1 + chooserExtra
			}
			return 1
		}
		// Expand window from s.Selected outward within availRows.
		first, last := s.Selected, s.Selected+1
		used := itemCost(s.Selected)
		for {
			grew := false
			if first > 0 && used+itemCost(first-1) <= availRows {
				first--
				used += itemCost(first)
				grew = true
			}
			if last < len(vis) && used+itemCost(last) <= availRows {
				last++
				used += itemCost(last - 1)
				grew = true
			}
			if !grew {
				break
			}
		}

		labelW := min(max(innerW/2-2, 10), 32)
		valW := max(innerW-labelW-4, 4) // 2-cell marker + 2-cell gap
		for vi := first; vi < last; vi++ {
			r := &s.Rows[vis[vi]]
			sel := vi == s.Selected
			marker := "  "
			if sel {
				marker = paint(th, "accent", true, "▌ ")
			}
			valText := settingsRowValueText(s, r, sel)
			valStyled := paint(th, "accent", sel, valText)
			if r.Kind == settings.KindBool {
				if r.Value == "true" {
					valStyled = paint(th, "success", true, valText)
				} else {
					valStyled = paint(th, "muted", false, valText)
				}
			} else if s.Choosing && sel {
				valStyled = paint(th, "muted", false, valText)
			}
			rowLine := marker + textutil.Pad(textutil.Truncate(r.Label, labelW), labelW) + "  " +
				textutil.Pad(textutil.Truncate(valStyled, valW), valW)
			addLine(rowLine, vis[vi])

			if s.Choosing && sel && chooserExtra > 0 {
				opts := r.Options
				startOpt := min(max(s.ChoiceIndex-chooserExtra/2, 0), max(len(opts)-chooserExtra, 0))
				for oi := startOpt; oi < len(opts) && oi < startOpt+chooserExtra; oi++ {
					mark, slot := "○ ", "muted"
					if oi == s.ChoiceIndex {
						mark, slot = "● ", "accent"
					}
					optLine := "    " + paint(th, slot, oi == s.ChoiceIndex, mark+settingsOptionLabel(r, opts[oi].Value))
					addLine(optLine, 10000+oi)
				}
			}
		}
	}

	for len(body) < maxBody-1 {
		body = append(body, strings.Repeat(" ", innerW))
	}
	statusText, statusSlot := "", "muted"
	boldStatus := false
	if m.settingsStatusMsg != "" && (m.settingsStatusErr || m.now().Sub(m.settingsSavedAt) < 3*time.Second) {
		statusText = m.settingsStatusMsg
		if m.settingsStatusErr {
			statusSlot = "danger"
		} else {
			statusSlot, boldStatus = "success", true
		}
	} else {
		m.settingsStatusMsg = ""
		if r := s.SelectedRow(); r != nil {
			statusText = r.Description
		}
	}
	body = append(body, paint(th, statusSlot, boldStatus, textutil.Truncate(statusText, innerW)))

	card := frameModalWithMax(th, "Settings", "accent", body, width, height, modalMaxWidth, m.composerTop)
	card = drawSettingsCardTitle(card, th, "Settings")
	m.settingsCardBodyStart = settingsBodyStartIndex(card, body)
	return card
}

func drawSettingsCardTitle(card []string, th theme.Theme, title string) []string {
	for i, l := range card {
		plain := xansi.Strip(l)
		u := strings.IndexRune(plain, '╭')
		if u < 0 {
			continue
		}
		leftPad := strings.Repeat(" ", strings.Count(plain[:u], " "))
		rest := []rune(plain[u:])
		boxW := len(rest)
		label := " " + title + " "
		dashAfter := max(boxW-2-1-textutil.Width(label), 0)
		borderLeft := paint(th, "accent", false, "╭─")
		borderRight := paint(th, "accent", false, strings.Repeat("─", dashAfter)+"╮")
		card[i] = leftPad + borderLeft + paint(th, "accent", true, label) + borderRight
		break
	}
	return card
}

func settingsRowValueText(s *settings.State, r *settings.Row, selected bool) string {
	switch r.Kind {
	case settings.KindBool:
		if r.Value == "true" {
			return "On"
		}
		return "Off"
	case settings.KindInt:
		if selected && s.EditInt {
			return s.EditBuf + "▏"
		}
		if r.Key == "ui.max_thoughts_width" && r.Value == "0" {
			return "Auto (full width)"
		}
		if r.Key == "ui.scroll_lines" && r.Value == "0" {
			return "Auto (speed)"
		}
		return r.Value
	default:
		lbl := settingsOptionLabel(r, r.Value)
		if selected && !s.Choosing {
			return lbl + "  ›"
		}
		return lbl
	}
}

// settingsBodyStartIndex finds the exact index in card where body[0] sits.
func settingsBodyStartIndex(card, body []string) int {
	if len(body) == 0 {
		return 1
	}
	first := xansi.Strip(body[0])
	if strings.TrimSpace(first) == "" {
		return 1
	}
	for i, l := range card {
		if strings.Contains(xansi.Strip(l), strings.TrimSpace(first)) && i > 0 {
			return i
		}
	}
	// Fallback: find top border row.
	for i, l := range card {
		if strings.Contains(l, "╭") {
			return i + 1
		}
	}
	return 0
}
