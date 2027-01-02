package app

import (
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/commands"
	"github.com/crayonlu/wonderful/tui/config"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// skillSpec is a user-invocable skill discovered via skill.list.
type skillSpec struct {
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	ArgHint     string   `json:"argHint"`
	Aliases     []string `json:"aliases"`
}

// rankedCommand is one fuzzy-ranked slash palette entry.
type rankedCommand struct {
	Spec      commands.CommandSpec
	Score     int
	Available bool
}

func normaliseCommand(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "/")))
}

// mergeSkills appends skill commands to the builtin catalogue. Builtins keep
// their bare names; a colliding skill is namespaced as <category>:<name>.
func mergeSkills(builtins []commands.CommandSpec, skills []skillSpec) []commands.CommandSpec {
	out := append([]commands.CommandSpec(nil), builtins...)
	reserved := make(map[string]bool, len(builtins)*2)
	for _, b := range builtins {
		reserved[normaliseCommand(b.Name)] = true
		for _, a := range b.Aliases {
			reserved[normaliseCommand(a)] = true
		}
	}
	for _, s := range skills {
		name := normaliseCommand(s.Name)
		if name == "" {
			continue
		}
		cat := strings.Trim(strings.TrimSpace(s.Category), "/")
		if cat == "" {
			cat = "skill"
		}
		spec := commands.CommandSpec{
			Name:        name,
			Aliases:     append([]string(nil), s.Aliases...),
			Description: s.Description,
			ArgHint:     s.ArgHint,
			Source:      "skill",
			Category:    cat,
		}
		if reserved[name] {
			spec.Name = cat + ":" + name
		}
		out = append(out, spec)
	}
	return out
}

// visibleCommands ranks the command catalogue for query and annotates op
// availability against the server's op.list result.
func visibleCommands(query string, cmds []commands.CommandSpec, availableOps map[string]bool) []rankedCommand {
	found := commands.VisibleCommands(query, cmds, 15)
	out := make([]rankedCommand, 0, len(found))
	for _, spec := range found {
		available := spec.Action.OpID == "" || availableOps == nil || availableOps[spec.Action.OpID]
		out = append(out, rankedCommand{Spec: spec, Available: available})
	}
	return out
}

func (m *Model) effectiveCommands() []commands.CommandSpec {
	out := mergeSkills(commands.Builtin(), m.skills)
	return append(out,
		commands.CommandSpec{
			Name: "followup", Aliases: []string{"fup"}, Description: "Queue a follow-up for the live turn",
			ArgHint: "<text>", Action: commands.CommandAction{UIKind: uiKindFollowUp},
			Source: "builtin", Category: "live",
		},
		commands.CommandSpec{
			Name: "help", Aliases: []string{"?"}, Description: "Show keybindings help",
			Action: commands.CommandAction{UIKind: "help"}, Source: "builtin", Category: "view",
		},
		commands.CommandSpec{
			Name: "copy", Aliases: []string{"cp"}, Description: "Copy last assistant reply",
			Action: commands.CommandAction{UIKind: uiKindCopyLast}, Source: "builtin", Category: "view",
		},
		commands.CommandSpec{
			Name: "export", Description: "Export the session to Markdown", ArgHint: "[path]",
			Action: commands.CommandAction{UIKind: uiKindExport}, Source: "builtin", Category: "session",
		},
	)
}

func (m *Model) cwdOf(sid string) string {
	if row, ok := m.state.Roster[sid]; ok && row.Cwd != "" {
		return row.Cwd
	}
	return commands.CWD()
}

func (m *Model) closePalette() {
	m.paletteKind = paletteNone
	m.paletteQuery = ""
	m.palette = nil
	m.atCands = nil
	m.argBox = nil
	m.paletteSelected = 0
	m.palettePrevDraft = ""
	m.palettePrevDraftSet = false
}

func (m *Model) restorePalettePrevDraft(sid string) {
	saved, ok := m.palettePrevDraft, m.palettePrevDraftSet
	m.closePalette()
	if ok {
		m.setDraft(sid, saved)
		m.setCursor(sid, len([]rune(saved)))
	}
}

func byteOffsetAtRune(s string, runeIdx int) int {
	if runeIdx <= 0 {
		return 0
	}
	n := 0
	for i := range s {
		if n >= runeIdx {
			return i
		}
		n++
	}
	return len(s)
}

// slashPaletteTriggerDraft reports whether draft is only the slash trigger that
// opened the palette ("/", "/quit", "/mod"), with no argument text yet (0853).
// Esc drops this draft together with the panel so the next keystroke does not
// silently become "/hello".
func slashPaletteTriggerDraft(draft string) bool {
	return strings.HasPrefix(draft, "/") && !strings.ContainsAny(draft, " \t\r\n")
}

// atPaletteTriggerDraft reports whether draft is only the @ file trigger that
// opened the palette (0853 §3.1).
func atPaletteTriggerDraft(draft string) bool {
	return strings.HasPrefix(draft, commands.ATTrigger) && !strings.ContainsAny(draft, " \t\r\n")
}

// openCommandPalette opens the slash command palette (Ctrl+P, 0851),
// equivalent to typing "/" on an empty draft from either the Dashboard or a
// session view.
func (m *Model) openCommandPalette() tea.Cmd {
	m.closePalette()
	if m.state.View == reducer.ViewSession {
		sid := m.activeSessionID()
		m.promptFocused = true
		prevDraft := m.draftOf(sid)
		m.setDraft(sid, "/")
		m.palettePrevDraft, m.palettePrevDraftSet = prevDraft, true
		return m.refreshPalette(sid)
	}
	m.palette = visibleCommands("", m.effectiveCommands(), m.availableOps)
	m.paletteKind = paletteSlash
	m.paletteQuery = ""
	m.paletteSelected = 0
	return nil
}

// refreshPalette recomputes the live slash, @ or closed-set argument combobox
// for the current prompt draft, returning any catalogue fetch command.
func (m *Model) refreshPalette(sid string) tea.Cmd {
	if !m.promptFocused || m.state.View != reducer.ViewSession || sid == "" {
		m.closePalette()
		return nil
	}
	draft := m.draftOf(sid)
	if strings.HasPrefix(draft, "/") {
		if idx := strings.IndexAny(draft, " \t"); idx >= 0 {
			if kind, ok := closedSetArgKind(strings.TrimPrefix(draft[:idx], "/")); ok {
				filter := strings.TrimLeft(draft[idx+1:], " \t")
				reuse := m.paletteKind == paletteArg && m.argBox != nil &&
					m.argBox.Kind == kind && m.argBox.SessionID == sid
				m.paletteKind = paletteArg
				if reuse {
					m.argBox.Filter = filter
				} else {
					m.argBox = m.newArgBox(kind, sid, filter)
				}
				m.paletteSelected = 0
				m.atCands = nil
				m.palette = nil
				if !reuse && m.argBox.Loading {
					return m.opCall(sid, "model.list", nil)
				}
				return nil
			}
		}
		if !strings.ContainsAny(draft, " \t\r\n") {
			q := strings.TrimPrefix(draft, "/")
			m.palette = visibleCommands(q, m.effectiveCommands(), m.availableOps)
			m.paletteKind = paletteSlash
			m.paletteSelected = clampInt(m.paletteSelected, 0, maxInt(len(m.palette)-1, 0))
			m.atCands = nil
			return nil
		}
	}
	if token, _, ok := commands.CompletionToken(draft, byteOffsetAtRune(draft, m.cursorOf(sid))); ok {
		q := strings.TrimPrefix(token, commands.ATTrigger)
		cands, err := commands.FileCandidates(m.cwdOf(sid), q, commands.MaxFileResults)
		if err == nil {
			m.atCands = cands
			m.paletteKind = paletteAt
			m.paletteSelected = clampInt(m.paletteSelected, 0, maxInt(len(m.atCands)-1, 0))
			m.palette = nil
			return nil
		}
	}
	m.closePalette()
	return nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// applyPalette completes the highlighted item. When execute is true, a slash
// command is also submitted immediately.
func (m *Model) applyPalette(sid string, execute bool) tea.Cmd {
	switch m.paletteKind {
	case paletteSlash:
		if m.paletteSelected < 0 || m.paletteSelected >= len(m.palette) {
			m.closePalette()
			// Empty slash palette: still submit so unknown /commands and
			// path-like drafts reach submitPrompt instead of being dropped.
			if execute && m.state.View == reducer.ViewSession {
				return m.submitPrompt(sid)
			}
			return nil
		}
		item := m.palette[m.paletteSelected]
		if !item.Available {
			m.setNotice("WF0829: unavailable op " + item.Spec.Action.OpID)
			m.closePalette()
			return nil
		}
		name := "/" + item.Spec.Name
		// 0846: closed-set slash commands open their picker on both Tab and
		// Enter, never leaving a bare "/model " draft for hand-typing.
		if cmd, opened := m.pickerCommand(sid, name); opened {
			prevDraft, hasPrev := m.palettePrevDraft, m.palettePrevDraftSet
			if m.state.View == reducer.ViewSession {
				m.consumeDraft(sid)
			}
			m.closePalette()
			if hasPrev {
				m.setDraft(sid, prevDraft)
				m.setCursor(sid, len([]rune(prevDraft)))
			}
			return cmd
		}
		// Commands with a required <arg> must collect the argument in the
		// composer before running rather than executing an empty argument.
		if execute && !strings.Contains(item.Spec.ArgHint, "<") {
			m.setDraft(sid, name)
			m.setCursor(sid, len([]rune(name)))
			m.closePalette()
			return m.submitPrompt(sid)
		}
		if item.Spec.ArgHint != "" {
			name += " "
		}
		m.setDraft(sid, name)
		m.setCursor(sid, len([]rune(name)))
		m.closePalette()
		return nil
	case paletteArg:
		return m.applyArgPalette(sid, execute)
	case paletteAt:
		if m.paletteSelected < 0 || m.paletteSelected >= len(m.atCands) {
			m.closePalette()
			if execute && m.state.View == reducer.ViewSession {
				return m.submitPrompt(sid)
			}
			return nil
		}
		cand := m.atCands[m.paletteSelected]
		draft := m.draftOf(sid)
		updated, newBytePos := commands.ApplyFileCompletion(draft, byteOffsetAtRune(draft, m.cursorOf(sid)), cand.Path, cand.IsDir)
		m.setDraft(sid, updated)
		m.setCursor(sid, len([]rune(updated[:newBytePos])))
		m.closePalette()
		return nil
	}
	m.closePalette()
	return nil
}

func (m *Model) consumeDraft(sid string) {
	m.drafts.Submit(sid)
	m.setDraft(sid, "")
	m.setCursor(sid, 0)
}

// submitPrompt resolves slash syntax first (0829): recognised commands always
// route to _com.wonderful/op/call or a closed local UI action, never to
// session/prompt. Unknown slash commands show a notice (0876). Path-like
// slash input and ordinary text go to session/prompt.
func (m *Model) submitPrompt(sid string) tea.Cmd {
	text := strings.TrimSpace(m.draftOf(sid))
	m.closePalette()
	if text == "" {
		return nil
	}
	if !strings.EqualFold(strings.TrimPrefix(text, "/"), "delete") {
		m.disarmDeleteSlash()
	}
	// 0877: shell mode prefixes the command so the model treats it as a shell request.
	text = m.shellSubmitText(text)
	// 0860: submitting new input dismisses stale failure ribbons; a fresh
	// failure pushes a new error via reportError/pushError.
	m.clearErrors()
	m.setNotice("")
	m.snapshotTurnErrors(sid)
	if _, ok := trimSlashHelp(text); ok {
		m.consumeDraft(sid)
		m.openHelp()
		return nil
	}
	// 0841: bare /model and /effort open interactive pickers instead of sending
	// an empty model.set / effort.set. Explicit arguments still route directly.
	if cmd, opened := m.pickerCommand(sid, text); opened {
		m.consumeDraft(sid)
		return cmd
	}
	res := commands.ResolveSlashInput(text, m.effectiveCommands(), m.availableOps)
	if res.Handled {
		m.consumeDraft(sid)
		if res.Unavailable {
			m.setNotice("WF0829: command unavailable on server (" + res.OpID + ")")
			return nil
		}
		// 0836: /followup <text> queues a follow-up even during a live turn.
		if res.UIAction == uiKindFollowUp {
			arg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "/"+res.Command))
			if arg == "" {
				m.setNotice("WF0836: /followup requires text")
				return nil
			}
			return m.queueFollowUp(sid, arg)
		}
		if res.OpID != "" {
			return m.opCall(sid, res.OpID, res.OpArgs)
		}
		if res.UIAction != "" {
			return m.executeUIActionArg(res.UIAction, sid, text)
		}
	}
	if commands.UnknownSlash(text, m.effectiveCommands()) {
		m.consumeDraft(sid)
		m.setNotice("Unknown command")
		return nil
	}
	if sid == "" {
		return m.newSession()
	}
	if m.isChildSession(sid) || !reducer.CanPromptSession(m.state.Sessions[sid]) {
		return nil // ACP forbids session/prompt on read-only child sessions
	}
	// 0836: non-slash Enter during a working parent turn steers or queues per
	// ui.follow_up_behavior (default "steer").
	if m.isWorking(sid) {
		if m.followUpBehavior == "queue" {
			m.consumeDraft(sid)
			m.restoreStash(sid)
			return m.queueFollowUp(sid, text)
		}
		return m.submitLiveSteer(sid, text)
	}
	promptText, promptBlocks := m.preparePromptWithAttachments(sid, text)
	m.consumeDraft(sid)
	m.restoreStash(sid)
	m.reduce(reducer.UserPromptMsg{SessionID: sid, Text: promptText})
	m.followTail = true
	if m.pageFlipOnSend {
		m.snapSentPromptToTop(sid)
	}
	return func() tea.Msg {
		ctx, cancel := m.promptCtx()
		defer cancel()
		err := m.tr.Call(ctx, "session/prompt", map[string]any{
			"sessionId": sid,
			"prompt":    promptBlocks,
		}, nil)
		return promptResultMsg{sessionID: sid, err: err}
	}
}

func (m *Model) snapSentPromptToTop(sid string) {
	sm := m.state.Sessions[sid]
	if sm == nil || len(sm.Entries) == 0 {
		return
	}
	width := m.transcriptWrapWidth(clampInt(m.size.Width, minWidth, maxWidth))
	starts := transcript.TurnStarts(sm, width, m.cache)
	if len(starts) == 0 {
		return
	}
	m.scrollTop = starts[len(starts)-1]
	m.followTail = false
	m.pinnedSendTop = true
}

func (m *Model) executeUIAction(action, sid string) tea.Cmd {
	switch action {
	case commands.UIKindToggleVim:
		// Bare /vim-mode keeps wf's Simple <-> Vim navigation toggle; use
		// /vim-mode all (or keys.vim = "all") for prompt Normal/Insert editing.
		if m.vimSetting == "off" {
			m.setVimSetting("nav")
		} else {
			m.setVimSetting("off")
		}
		return nil
	case commands.UIKindToggleCompact:
		m.compactMode = !m.compactMode
		m.cache = m.newTranscriptCache()
		if m.compactMode {
			m.setNotice("Compact mode: on")
		} else {
			m.setNotice("Compact mode: off")
		}
		return nil
	case commands.UIKindSetDensity, commands.UIKindSetTheme:
		return nil
	case commands.UIKindOpenSettings:
		m.openSettings("")
		return nil
	case commands.UIKindOpenDashboard:
		m.promptFocused = false
		m.setView(reducer.ViewDashboard)
		m.highlightDashboardSession()
		return nil
	case commands.UIKindOpenRewind:
		return m.openRewind(sid)
	case commands.UIKindClearView:
		m.clearErrors()
		m.setNotice("")
		m.scrollTop = 0
		m.followTail = true
		return nil
	case commands.UIKindNewSession:
		m.promptFocused = false
		return m.newSession()
	case commands.UIKindOpenResume:
		return m.openResumePicker()
	case commands.UIKindQuitUI:
		_ = m.Close()
		return tea.Quit
	case commands.UIKindForkSession:
		return m.forkSession(sid)
	case commands.UIKindDeleteSession:
		return m.confirmDeleteSession(sid)
	case uiKindCopyLast:
		return m.copyLastAssistant(sid)
	case uiKindExport:
		m.exportSession(sid, "")
		return nil
	}
	return nil
}

func (m *Model) executeUIActionArg(action, sid, raw string) tea.Cmd {
	if action == uiKindExport {
		m.exportSession(sid, raw)
		return nil
	}
	arg := slashArgText(raw)
	switch action {
	case commands.UIKindAttachImage:
		m.attachImageByPathArg(sid, arg)
		return nil
	case commands.UIKindOpenSettings:
		m.openSettings(arg)
		return nil
	case commands.UIKindToggleVim:
		switch strings.ToLower(arg) {
		case "off", "nav", "all":
			m.setVimSetting(strings.ToLower(arg))
			return nil
		case "":
			return m.executeUIAction(action, sid)
		default:
			m.setNotice("Usage: /vim-mode off|nav|all")
			return nil
		}
	case commands.UIKindSetDensity:
		levels := []string{"compact-all-grouped", "compact-shells", "compact-ungrouped", "compact-grouped", "detailed"}
		if arg == "" {
			i := slices.Index(levels, m.toolDensity)
			arg = levels[(i+1)%len(levels)]
		}
		if !slices.Contains(levels, arg) {
			m.setNotice("Usage: /density compact-all-grouped|compact-shells|compact-ungrouped|compact-grouped|detailed")
			return nil
		}
		m.toolDensity = arg
		clear(m.toolExpandedExplicit)
		m.cache = m.newTranscriptCache()
		m.setNotice("Tool density: " + arg)
		return nil
	case commands.UIKindSetTheme:
		themes := []string{"terminal", "dark", "light", "mono", "auto"}
		if arg != "" {
			arg = strings.ToLower(strings.TrimSpace(arg))
		}
		if arg == "" {
			i := slices.Index(themes, m.uiConfig.UI.Theme)
			arg = themes[(i+1)%len(themes)]
		}
		if !slices.Contains(themes, arg) && arg != "system" {
			m.setNotice("Usage: /theme terminal|dark|light|mono|auto")
			return nil
		}
		m.uiConfig.UI.Theme = arg
		m.uiConfig.UI.ThemeExplicit = true
		m.cfg.Theme = config.ResolveTheme(m.uiConfig.UI, os.Getenv)
		m.cache = m.newTranscriptCache()
		m.setNotice("Theme: " + arg)
		return nil
	}
	return m.executeUIAction(action, sid)
}

func slashArgText(raw string) string {
	s := strings.TrimSpace(raw)
	i := strings.IndexAny(s, " \t\n")
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(s[i+1:])
}
