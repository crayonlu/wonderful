package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/keybinds"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// applyUIPreferences wires the merged UI config into Model fields and loads
// keybindings.toml when features.keybindings is enabled.
func (m *Model) applyUIPreferences(uiCfg config.File) {
	u := uiCfg.UI
	m.uiConfig = uiCfg
	m.vimSetting = u.Vim
	if m.vimSetting == "" {
		m.vimSetting = "off"
	}
	m.vimMode = m.vimSetting != "off"
	m.compactMode = u.CompactMode
	m.showThinkingBlocks = u.ShowThinkingBlocks
	m.hoverPreviewOn = u.HoverPreview
	m.toolDensity = u.ToolCallDensity
	if m.toolDensity == "" {
		m.toolDensity = "compact-all-grouped"
	}
	m.toolExpandedExplicit = map[string]bool{}
	m.pageFlipOnSend = u.PageFlipOnSend
	m.multilineDefault = u.MultilineDefault
	m.followUpBehavior = u.FollowUpBehavior
	if m.followUpBehavior == "" {
		m.followUpBehavior = "steer"
	}
	m.doubleEscape = u.DoubleEscape
	m.scrollLines = u.ScrollLines
	m.scrollSpeed = u.ScrollSpeed
	if m.scrollSpeed < 1 || m.scrollSpeed > 100 {
		m.scrollSpeed = 50
	}
	m.invertScroll = u.InvertScroll
	m.scrollMode = u.ScrollMode
	if m.scrollMode == "" {
		m.scrollMode = "auto"
	}
	m.outerHPad = u.OuterHPad
	m.maxContentWidth = u.MaxContentWidth
	m.maxContentWidthExplicit = u.MaxContentWidthExplicit
	m.tuiConfigPath = resolveTUIConfigPath(os.Getenv)
	m.shortcutHints = u.ShortcutHints
	if m.shortcutHints == "" {
		m.shortcutHints = "full"
	}
	m.singleCtrlCQuit = u.SingleCtrlCQuit
	m.defaultSelectedPerm = u.DefaultSelectedPerm
	m.maxThoughtsWidth = u.MaxThoughtsWidth
	m.tabWidth = u.TabWidth
	if m.tabWidth < 1 {
		m.tabWidth = 4
	}
	m.statusLineType = u.StatusLineType
	m.statusLineCommand = u.StatusLineCommand
	m.statusLinePadding = u.StatusLinePadding
	m.statusLineRefreshSec = u.StatusLineRefreshSec
	if m.statusLineCommand == "" && os.Getenv("WF_STATUS_LINE_COMMAND") != "" {
		m.statusLineCommand = strings.TrimSpace(os.Getenv("WF_STATUS_LINE_COMMAND"))
	}

	if uiCfg.Keybindings {
		path := os.Getenv("WF_KEYBINDINGS_FILE")
		if path == "" {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, ".wonderful", "keybindings.toml")
			}
		}
		kb, err := keybinds.Load(path)
		if err != nil {
			m.pushError(err)
		} else {
			m.keybinds = kb
		}
	}
}

func toolOverrideKey(sid, entryID string) string { return sid + "\x00" + entryID }

// effectiveToolExpanded computes a tool card's expanded state given ui.tool_call_density
// and any explicit per-card user toggle.
func (m *Model) effectiveToolExpanded(sm *reducer.SessionModel, i int) bool {
	if sm == nil || i < 0 || i >= len(sm.Entries) {
		return false
	}
	e := &sm.Entries[i]
	if m.toolDensity == "" || m.toolDensity == "compact-all-grouped" {
		return e.Expanded
	}
	if v, ok := m.toolExpandedExplicit[toolOverrideKey(sm.SessionID, e.ID)]; ok {
		return v
	}
	if e.Expanded {
		return true
	}
	switch m.toolDensity {
	case "detailed":
		return true
	case "compact-shells":
		return isShellToolEntry(e)
	default:
		return false
	}
}

func isShellToolEntry(e *reducer.Entry) bool {
	kind := strings.ToLower(e.ToolKind + " " + e.Title)
	for _, token := range []string{"execute", "shell", "bash", "run_shell", "terminal"} {
		if strings.Contains(kind, token) {
			return true
		}
	}
	return false
}

func (m *Model) recordToolToggle(sm *reducer.SessionModel, entryID string, expanded bool) {
	if m.toolExpandedExplicit == nil {
		m.toolExpandedExplicit = map[string]bool{}
	}
	m.toolExpandedExplicit[toolOverrideKey(sm.SessionID, entryID)] = expanded
}

func (m *Model) setVimSetting(mode string) {
	switch mode {
	case "off", "nav", "all":
	default:
		return
	}
	m.vimSetting = mode
	m.vimMode = mode != "off"
	m.promptVimNormal = false
	m.setNotice("Vim keys: " + mode)
}

// selectDefaultPermissionOption applies ui.default_selected_permission only
// when explicitly set to a non-default choice (preserving index 0 by default).
func (m *Model) selectDefaultPermissionOption(pm *prompt.PermissionModalModel) {
	if pm == nil || len(pm.Options) == 0 {
		return
	}
	switch m.defaultSelectedPerm {
	case "reject":
		for i, opt := range pm.Options {
			if strings.HasPrefix(opt.Kind, "reject") {
				pm.Selected = i
				return
			}
		}
	case "allow_command_always", "always_allow_all_sessions":
		for i, opt := range pm.Options {
			if opt.Kind == "allow_always" {
				pm.Selected = i
				return
			}
		}
	}
}

func (m *Model) wheelLinesPerTick() int {
	if m.scrollLines >= 1 {
		return m.scrollLines
	}
	if m.scrollMode == "trackpad" {
		return 1
	}
	speed := m.scrollSpeed
	if speed < 1 {
		speed = 50
	}
	// Grok maps scroll_speed 50 to 1.0x, 1 to 0.1x, and 100 to 6.0x (piecewise).
	var mult float64
	if speed <= 50 {
		mult = 0.1 + float64(speed-1)/49.0*0.9
	} else {
		mult = 1.0 + float64(speed-50)/50.0*5.0
	}
	return max(1, int(float64(wheelScrollLines)*mult+0.5))
}
