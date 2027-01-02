package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/keybinds"
	"github.com/crayonlu/wonderful/tui/settings"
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
	m.settingsScrollFlow = 0
}

func (m *Model) closeSettings() {
	m.settings = nil
	m.settingsScreenClick = nil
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
		"ui.hover_preview":               strconv.FormatBool(m.hoverPreviewOn),
		"ui.tool_call_density":           m.toolDensity,
		"ui.page_flip_on_send":           strconv.FormatBool(m.pageFlipOnSend),
		"ui.shortcut_hints":              m.shortcutHints,
		"ui.status_line.type":            statusType,
		"ui.status_line.has_command":     strconv.FormatBool(m.statusLineCommand != ""),
		"ui.max_thoughts_width":          strconv.Itoa(m.maxThoughtsWidth),
		"ui.tab_width":                   strconv.Itoa(m.tabWidth),
		"ui.outer_hpad":                  strconv.Itoa(m.outerHPad),
		"ui.max_content_width":           strconv.Itoa(m.maxContentWidth),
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

func isSettingsEsc(k tea.KeyPressMsg) bool {
	return k.String() == "esc" || (k.Code == tea.KeyEscape && k.Mod == 0)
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
		case isSettingsEsc(k):
			s.EditInt = false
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
		case isSettingsEsc(k):
			s.ResetTransient() // Esc cancel: back to list without saving
		case isSubmitKey(k) || k.String() == "space":
			if act := s.CommitChoice(); act != nil {
				m.applySettingsAction(act)
			}
		case k.String() == "up" || k.String() == "k":
			s.Move(-1)
		case k.String() == "down" || k.String() == "j":
			s.Move(1)
		case k.String() == "d" || isCtrlKey(k, "r"):
			m.resetSelectedSetting()
		}
		return m, nil
	}

	// Search input mode (entered with /, committed with Enter).
	if s.Filtering {
		switch {
		case isSettingsEsc(k):
			s.Filter = ""
			s.Filtering = false
			s.Selected = 0
		case isSubmitKey(k):
			s.Filtering = false // Enter commit: keep filtered list, resume shortcuts
		case k.String() == "backspace":
			s.Backspace()
		case k.String() == "up":
			s.Move(-1)
		case k.String() == "down":
			s.Move(1)
		default:
			if text := printable(k); text != "" {
				s.TypeFilter(text)
			}
		}
		return m, nil
	}

	switch {
	case isSettingsEsc(k):
		if s.Filter != "" {
			s.Filter = ""
			s.Selected = 0
			return m, nil
		}
		m.closeSettings()
	case k.String() == "up" || k.String() == "k":
		s.Move(-1)
	case k.String() == "down" || k.String() == "j":
		s.Move(1)
	case k.String() == "g" || k.String() == "home":
		s.JumpEdge(true)
	case k.String() == "G" || k.String() == "shift+g" || k.String() == "end":
		s.JumpEdge(false)
	case k.String() == "tab":
		s.SwitchTab(1)
		m.settingsScrollFlow = -1 // anchor jumped section header at window top
	case k.String() == "shift+tab":
		s.SwitchTab(-1)
		m.settingsScrollFlow = -1
	case k.String() == "/":
		s.Filtering = true
	case k.String() == "space":
		if act := s.Activate(); act != nil {
			m.applySettingsAction(act)
		}
	case isSubmitKey(k):
		if act := s.Edit(); act != nil {
			m.applySettingsAction(act)
		}
	case k.String() == "right":
		if r := s.SelectedRow(); r != nil && r.Kind == settings.KindEnum {
			if act := s.Edit(); act != nil {
				m.applySettingsAction(act)
			}
		} else {
			m.stepSelectedSetting(1)
		}
	case k.String() == "left":
		m.stepSelectedSetting(-1)
	case k.String() == "d" || isCtrlKey(k, "r"):
		m.resetSelectedSetting()
	}
	return m, nil
}

func (m *Model) resetSelectedSetting() {
	s := m.settings
	if s == nil {
		return
	}
	row := s.SelectedRow()
	if row == nil {
		return
	}
	remove := []string{row.Key}
	if row.Key == "keys.vim" {
		remove = append(remove, "ui.vim_mode")
	}
	s.ResetTransient()
	m.saveSettings(nil, remove, "Reset to default")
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
	m.applySettingsAction(actionToPersist(r, next))
}

func actionToPersist(r *settings.Row, next string) *settings.Action {
	switch r.Kind {
	case settings.KindBool:
		return &settings.Action{Key: r.Key, Value: next == "true"}
	case settings.KindInt:
		n, _ := strconv.Atoi(next)
		return &settings.Action{Key: r.Key, Value: int64(n)}
	default:
		return &settings.Action{Key: r.Key, Value: next}
	}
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
	case code >= -300 && code <= -201: // section header click: jump to section's first row
		sec := -300 - code
		vis := s.Visible()
		for pos, rowIdx := range vis {
			if s.Rows[rowIdx].Tab == sec {
				s.ResetTransient()
				s.Selected = pos
				break
			}
		}
	case code >= 10000:
		s.ChoiceIndex = code - 10000
		if act := s.CommitChoice(); act != nil {
			m.applySettingsAction(act)
		}
	case code >= 0 && code < len(s.Rows):
		vis := s.Visible()
		for pos, rowIdx := range vis {
			if rowIdx == code {
				if s.Selected == pos {
					if act := s.Edit(); act != nil {
						m.applySettingsAction(act)
					}
				} else {
					s.ResetTransient()
					s.Filtering = false
					s.Selected = pos
					s.Tab = s.Rows[rowIdx].Tab
				}
				break
			}
		}
	}
	return nil
}

func (m *Model) handleSettingsMouseClick(v tea.MouseClickMsg) tea.Cmd {
	if m.settings == nil {
		return nil
	}
	b := m.settingsBounds
	if v.Y == b.Y && b.Y >= 0 && v.X >= m.settingsCloseX0 && v.X < m.settingsCloseX1 {
		m.closeSettings()
		return nil
	}
	if v.Y < b.Y || v.Y >= b.Y+b.H || v.X < b.X || v.X >= b.X+b.W {
		m.closeSettings()
		return nil
	}
	if code, ok := m.settingsScreenClick[v.Y]; ok {
		return m.handleSettingsClick(code)
	}
	return nil
}
