package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/tui/commands"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// HandleKey applies one key. key is one of up/down/enter/esc/tab/space/
// pageup/pagedown/home/end/backspace/ctrl+c/ctrl+x; r is the printable rune.
func (a *App) HandleKey(key string, r rune) {
	if a.permission != nil {
		a.handlePermissionKey(key, r)
		return
	}
	if a.ask != nil {
		a.handleAskKey(key, r)
		return
	}
	if key == "ctrl+c" {
		a.quit = true
		return
	}
	// Plain printable keys arrive as runes; "q" quits from the dashboard.
	if a.view == "dashboard" && r == 'q' && a.draft == "" {
		a.quit = true
		return
	}
	if a.view == "dashboard" {
		a.handleDashboardKey(key, r)
		return
	}
	a.handleSessionKey(key, r)
}

func (a *App) handleDashboardKey(key string, r rune) {
	st := a.ux
	switch key {
	case "up":
		st, _ = dashboard.HandleKey(st, dashboard.KeyEvent{Kind: dashboard.KeyUp}, a.now().UnixMilli())
	case "down":
		st, _ = dashboard.HandleKey(st, dashboard.KeyEvent{Kind: dashboard.KeyDown}, a.now().UnixMilli())
	case "enter":
		if row, ok := selected(st); ok {
			a.openSession(row)
			return
		}
	case "ctrl+x":
		st, _ = dashboard.HandleKey(st, dashboard.KeyEvent{Kind: dashboard.KeyCtrlX}, a.now().UnixMilli())
	case "ctrl+g":
		st, _ = dashboard.HandleKey(st, dashboard.KeyEvent{Kind: dashboard.KeyCtrlG}, a.now().UnixMilli())
	}
	a.ux = st
}

func selected(st dashboard.UXState) (reducer.RosterRow, bool) {
	if st.SelectedIndex < 0 || st.SelectedIndex >= len(st.Rows) {
		return reducer.RosterRow{}, false
	}
	r := st.Rows[st.SelectedIndex]
	if r.Kind != dashboard.RowEntry {
		return reducer.RosterRow{}, false
	}
	return r.Entry, true
}

func (a *App) openSession(row reducer.RosterRow) {
	if a.tr == nil {
		a.err = "no server connection"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out struct {
		LastSeq uint64 `json:"lastSeq"`
	}
	_ = a.tr.Call(ctx, "session/load", map[string]any{"sessionId": row.SessionID, "cwd": row.Cwd}, &out)
	a.tr.TrackSession(row.SessionID)
	a.active = row.SessionID
	a.view = "session"
	a.draft = ""
	a.Drain()
	// Ensure the session model exists even if replay frames are still in
	// flight; the placeholder is filled by subsequent session/update events.
	if _, ok := a.ux.UiState.Sessions[row.SessionID]; !ok {
		a.reduce(reducer.ServerUpdateMsg{
			SessionID: row.SessionID, Generation: a.tr.Generation(),
			Update: json.RawMessage(`{"sessionUpdate":"session_info_update"}`),
		})
	}
}

func (a *App) handleSessionKey(key string, r rune) {
	switch key {
	case "esc":
		a.view = "dashboard"
		return
	case "up":
		if sm := a.ux.Sessions[a.active]; sm != nil {
			sm.FollowTail = false
			if sm.ViewportTop > 0 {
				sm.ViewportTop -= 3
			}
		}
	case "down":
		if sm := a.ux.Sessions[a.active]; sm != nil {
			sm.ViewportTop += 3
		}
	case "pageup":
		if sm := a.ux.Sessions[a.active]; sm != nil {
			sm.FollowTail = false
			sm.ViewportTop -= 15
			if sm.ViewportTop < 0 {
				sm.ViewportTop = 0
			}
		}
	case "pagedown":
		if sm := a.ux.Sessions[a.active]; sm != nil {
			sm.ViewportTop += 15
		}
	case "backspace":
		if rs := []rune(a.draft); len(rs) > 0 {
			a.draft = string(rs[:len(rs)-1])
		}
	case "enter":
		a.submit()
	default:
		if r != 0 {
			a.draft += string(r)
		}
	}
}

func (a *App) submit() {
	if a.tr == nil {
		a.err = "no server connection"
		return
	}
	text := strings.TrimSpace(a.draft)
	if text == "" || a.active == "" {
		return
	}
	sm := a.ux.Sessions[a.active]
	if sm == nil {
		a.err = "session is still loading"
		return
	}
	if sm.IsChild {
		a.err = "child sessions are read-only"
		return
	}
	res := commands.ResolveSlashInput(text, commands.Builtin(), nil)
	if res.Handled {
		a.draft = ""
		if res.UIAction != "" {
			a.applyUIAction(res.UIAction)
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			_ = a.tr.Call(ctx, "_com.wonderful/op/call", map[string]any{
				"sessionId": a.active, "op": res.OpID, "args": res.OpArgs,
			}, nil)
		}()
		return
	}
	a.reduce(reducer.UserPromptMsg{SessionID: a.active, Text: text})
	a.draft = ""
	sid := a.active
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := a.tr.Call(ctx, "session/prompt", map[string]any{
			"sessionId": sid, "prompt": []map[string]any{{"type": "text", "text": text}},
		}, nil); err != nil {
			a.err = err.Error()
		}
	}()
}

func (a *App) applyUIAction(kind string) {
	switch kind {
	case commands.UIKindToggleVim:
		a.cfg.VimMode = !a.cfg.VimMode
	case commands.UIKindToggleTheme:
		if a.th.Name == "dark" {
			a.th = theme.TokyoNight()
		} else {
			a.th = theme.Dark()
		}
	case commands.UIKindOpenDashboard:
		a.view = "dashboard"
	case commands.UIKindClearView:
		a.view = "dashboard"
	}
}

func (a *App) handlePermissionKey(key string, r rune) {
	m := *a.permission
	var ans *prompt.PermissionAnswer
	switch key {
	case "up":
		m, ans = prompt.HandlePermissionKey(m, prompt.Key{Kind: prompt.KeyUp})
	case "down":
		m, ans = prompt.HandlePermissionKey(m, prompt.Key{Kind: prompt.KeyDown})
	case "enter":
		m, ans = prompt.HandlePermissionKey(m, prompt.Key{Kind: prompt.KeyEnter})
	case "esc":
		m, ans = prompt.HandlePermissionKey(m, prompt.Key{Kind: prompt.KeyEsc})
	default:
		if r != 0 {
			m, ans = prompt.HandlePermissionKey(m, prompt.Key{Kind: prompt.KeyChar, Char: r})
		}
	}
	a.permission = &m
	if ans == nil {
		return
	}
	reqID := a.permReqID
	a.permission = nil
	a.permReqID = nil
	if len(reqID) > 0 {
		payload := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
		if ans.Outcome == "selected" {
			payload = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": ans.OptionID}}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.tr.Respond(ctx, reqID, payload)
	}
}

func (a *App) handleAskKey(key string, r rune) {
	m := *a.ask
	var sub *prompt.AskSubmission
	switch key {
	case "up":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyUp})
	case "down":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyDown})
	case "space":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeySpace})
	case "enter":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEnter})
	case "tab":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyTab})
	case "esc":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyEsc})
	case "backspace":
		m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyBackspace})
	default:
		if r != 0 {
			m, sub = prompt.HandleAskKey(m, prompt.Key{Kind: prompt.KeyChar, Char: r})
		}
	}
	a.ask = &m
	if sub == nil {
		return
	}
	id := a.askID
	a.ask = nil
	a.askID = ""
	payload := map[string]any{"sessionId": a.active, "interactionId": id, "outcome": "cancelled"}
	if !sub.Cancelled {
		payload["outcome"] = "answered"
		payload["answers"] = sub.Answers
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.tr.Call(ctx, "_com.wonderful/interaction/resolve", payload, nil)
	}()
}

// SessionIsChild reports whether a session is a read-only child subagent
// (exposed for hosts/tests).
func (a *App) SessionIsChild(id string) bool {
	sm := a.ux.Sessions[id]
	return sm != nil && sm.IsChild
}

// Frame renders the current screen.
func (a *App) Frame() string {
	if a.permission != nil {
		return prompt.RenderPermissionModal(*a.permission, a.width, a.height, a.th)
	}
	if a.ask != nil {
		return renderAsk(*a.ask, a.width, a.height)
	}
	if a.view == "session" && a.active != "" {
		sm := a.ux.Sessions[a.active]
		if sm == nil {
			sm = &reducer.SessionModel{SessionID: a.active, FollowTail: true}
		}
		info := "idle"
		if row, ok := a.ux.UiState.Roster[a.active]; ok {
			info = row.Activity
		}
		if a.err != "" {
			info = "error: " + a.err
		}
		return transcript.RenderDetail(transcript.DetailModel{
			Title: a.active, Info: info + " · esc dashboard · enter send", Transcript: sm,
			Draft: a.draft, FollowTail: sm.FollowTail, Top: sm.ViewportTop, Cache: a.cache,
		}, a.width, a.height, a.th)
	}
	opts := dashboard.DashboardViewOptions{
		SelectedIndex: a.ux.SelectedIndex, PreviewEnabled: true,
		CollapsedGroups: a.ux.CollapsedGroups, ExpandedMore: a.ux.ExpandedMore,
		Filter: a.ux.Filter, SearchActive: a.ux.SearchActive,
	}
	roster := make([]reducer.RosterRow, 0, len(a.ux.UiState.Roster))
	for _, r := range a.ux.UiState.Roster {
		roster = append(roster, r)
	}
	rows := dashboard.BuildDashboardRows(roster, opts, a.now().UnixMilli())
	counts := map[string]int{}
	for _, r := range roster {
		counts[r.Activity]++
	}
	header := "wonderful · dashboard"
	if a.tr == nil {
		header = "wonderful · no server" + func() string {
			if a.err != "" {
				return ": " + a.err
			}
			return ""
		}()
	}
	return dashboard.RenderDashboard(dashboard.DashboardModel{
		Title: "wonderful", HeaderLeft: header, Options: opts, Rows: rows,
		Counts: counts, Dispatch: a.draft,
	}, a.width, a.height, a.th, a.now().UnixMilli())
}

func renderAsk(m prompt.AskModalModel, width, height int) string {
	var b strings.Builder
	b.WriteString(textutil.Truncate(fmt.Sprintf("question %d/%d", m.Page+1, len(m.Questions)), width) + "\n")
	if m.Page < len(m.Questions) {
		q := m.Questions[m.Page]
		b.WriteString(textutil.Truncate(q.Question, width) + "\n")
		for i, opt := range q.Options {
			mark := "  "
			if i == m.Highlight {
				mark = "▸ "
			}
			checked := " "
			if i < len(m.Checked[m.Page]) && m.Checked[m.Page][i] {
				checked = "x"
			}
			b.WriteString(textutil.Truncate(fmt.Sprintf("%s[%s] %s", mark, checked, opt.Label), width) + "\n")
		}
		if q.AllowCustom {
			mark := "  "
			if m.Highlight == len(q.Options) {
				mark = "▸ "
			}
			b.WriteString(textutil.Truncate(mark+"[ ] custom: "+m.Custom[m.Page], width) + "\n")
		}
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	for len(lines) > height {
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
