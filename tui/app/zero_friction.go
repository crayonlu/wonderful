package app

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// missingModelHint is the actionable setup instruction shown when the server
// rejects session/new or session/prompt because no model is configured (0840).
const missingModelHint = "No model configured — export OPENAI_API_KEY / ANTHROPIC_API_KEY or run: wf init"

func isMissingModelError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "wf2001") || strings.Contains(s, "no model selected")
}

// reportError shows a helpful setup hint for missing-model errors and falls back
// to the normal error ribbon for everything else.
func (m *Model) reportError(err error) {
	if err == nil {
		return
	}
	if isMissingModelError(err) {
		m.setNotice(missingModelHint)
		m.pushError(errors.New(missingModelHint))
		return
	}
	m.pushError(err)
}

// launchIntent applies the Config launch flags once the first sync succeeds.
func (m *Model) launchIntent() tea.Cmd {
	if m.cfg.ResumeSession != "" {
		sid := m.cfg.ResumeSession
		m.tr.TrackSession(sid)
		m.SelectSession(sid)
		return m.syncSession(sid)
	}
	if m.cfg.StartNew || m.cfg.InitialPrompt != "" {
		m.pendingPrompt = m.cfg.InitialPrompt
		return m.newSession()
	}
	return nil
}

// submitPendingPrompt submits the prompt queued by an empty-dashboard draft or
// by the --new / [prompt...] launch flags as soon as sessionCreatedMsg arrives.
func (m *Model) submitPendingPrompt(sid string) tea.Cmd {
	prompt := strings.TrimSpace(m.pendingPrompt)
	if prompt == "" || sid == "" {
		return nil
	}
	m.pendingPrompt = ""
	m.setDraft(sid, prompt)
	return m.submitPrompt(sid)
}
