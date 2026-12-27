package reducer

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// Reduce applies one Msg and returns a new state plus effects. It never
// mutates st: untouched sessions are shared read-only, the touched session is
// cloned together with its entry slice before any field is changed.
func Reduce(st *UiState, msg Msg) (*UiState, []Effect) {
	next := cloneState(st)
	if msg == nil {
		return next, nil
	}
	switch m := msg.(type) {
	case ServerUpdateMsg:
		applyServerUpdate(next, m)
	case UserPromptMsg:
		sm := ensureSession(next, m.SessionID)
		if m.Text != "" {
			sm.NextEntry++
			sm.Entries = append(sm.Entries, Entry{
				ID: fmt.Sprintf("user-%d", sm.NextEntry), Kind: EntryUser, Text: m.Text,
			})
		}
		sm.Draft = ""
	case SelectSessionMsg:
		next.ActiveSessionID = m.SessionID
		next.View = ViewSession
		if m.SessionID != "" {
			ensureSession(next, m.SessionID)
		}
	case DraftMsg:
		sm := ensureSession(next, m.SessionID)
		sm.Draft = m.Text
	case ConnectionMsg:
		next.Conn = ConnState{State: m.State, Generation: m.Generation}
	case RosterChangedMsg:
		for _, r := range m.Upserts {
			if r.SessionID == "" {
				continue
			}
			next.Roster[r.SessionID] = r
		}
		for _, id := range m.Removed {
			delete(next.Roster, id)
		}
	case InteractionRequestedMsg:
		if m.Interaction.ID != "" {
			next.Interactions[m.Interaction.ID] = m.Interaction
		}
	case InteractionResolvedMsg:
		delete(next.Interactions, m.InteractionID)
	case ViewportMsg:
		sm := ensureSession(next, m.SessionID)
		sm.ViewportTop = m.Top
		sm.FollowTail = m.FollowTail
	}
	return next, nil
}

func cloneState(st *UiState) *UiState {
	if st == nil {
		return NewState()
	}
	n := *st
	n.Sessions = make(map[string]*SessionModel, len(st.Sessions))
	for k, v := range st.Sessions {
		n.Sessions[k] = v
	}
	n.Roster = maps.Clone(st.Roster)
	if n.Roster == nil {
		n.Roster = map[string]RosterRow{}
	}
	n.Interactions = maps.Clone(st.Interactions)
	if n.Interactions == nil {
		n.Interactions = map[string]Interaction{}
	}
	return &n
}

// ensureSession returns a writable clone of the session model stored in next.
func ensureSession(next *UiState, sid string) *SessionModel {
	if sm, ok := next.Sessions[sid]; ok && sm != nil {
		c := *sm
		c.Entries = append([]Entry(nil), sm.Entries...)
		next.Sessions[sid] = &c
		return &c
	}
	c := &SessionModel{SessionID: sid, FollowTail: true}
	next.Sessions[sid] = c
	return c
}

func applyServerUpdate(next *UiState, m ServerUpdateMsg) {
	sm := ensureSession(next, m.SessionID)
	if m.Generation > 0 {
		if sm.LastGeneration > m.Generation {
			return // stale generation delta
		}
		if m.Generation > sm.LastGeneration {
			sm.LastGeneration = m.Generation
		}
	}
	if m.Seq > 0 {
		if m.Seq <= sm.LastSeq {
			return // duplicate or out-of-order event
		}
		sm.LastSeq = m.Seq
	}
	var head struct {
		SessionUpdate string `json:"sessionUpdate"`
	}
	_ = json.Unmarshal(m.Update, &head)
	if head.SessionUpdate == "subagent_update" {
		applySubagentUpdate(next, sm, m.Update, m.Seq)
		return
	}
	applyUpdate(sm, m.Update, m.Seq)
}

// applySubagentUpdate applies one ACP subagent_update to the receiving (parent)
// session and creates the read-only child transcript (issue 0830).
func applySubagentUpdate(next *UiState, parent *SessionModel, upd json.RawMessage, seq uint64) {
	var u struct {
		SessionID    string          `json:"sessionId"`
		Title        *string         `json:"title"`
		Description  *string         `json:"description"`
		State        json.RawMessage `json:"state"`
		Capabilities *struct {
			Cancel bool `json:"cancel"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(upd, &u) != nil || u.SessionID == "" {
		return
	}
	child := u.SessionID
	if parent.Subagents == nil {
		parent.Subagents = map[string]SubagentView{}
	}
	v, ok := parent.Subagents[child]
	if !ok {
		v = SubagentView{ID: child, ParentID: parent.SessionID}
		parent.SubagentIDs = append(parent.SubagentIDs, child)
	}
	if u.Title != nil {
		v.Title = *u.Title
	}
	if u.Description != nil {
		v.Description = *u.Description
	}
	if u.Capabilities != nil {
		v.HasCancelCap = u.Capabilities.Cancel
	}
	// ACP patch semantics: an omitted state keeps the previous value, a JSON
	// null means "unconfirmed" (unknown), and an object replaces both state and
	// stopReason (so an absent stopReason clears the old one).
	if len(u.State) > 0 {
		if string(u.State) == "null" {
			v.State = "unknown"
			v.StopReason = ""
		} else {
			var st struct {
				State      string `json:"state"`
				StopReason string `json:"stopReason"`
			}
			if json.Unmarshal(u.State, &st) == nil {
				if st.State != "" {
					v.State = st.State
				}
				v.StopReason = st.StopReason
			}
		}
	}
	parent.Subagents[child] = v

	cm := ensureSession(next, child)
	if cm.ParentSessionID == "" {
		cm.ParentSessionID = parent.SessionID
	}
	cm.IsChild = true
}

// CanPromptSession reports whether the detail view may send a prompt for this
// session. Child subagent sessions are read-only observers (ACP rule).
func CanPromptSession(sm *SessionModel) bool { return sm != nil && !sm.IsChild }

func applyUpdate(sm *SessionModel, upd json.RawMessage, seq uint64) {
	var u struct {
		SessionUpdate string          `json:"sessionUpdate"`
		Content       json.RawMessage `json:"content"`
		ToolCallID    string          `json:"toolCallId"`
		Title         *string         `json:"title"`
		Kind          *string         `json:"kind"`
		Status        *string         `json:"status"`
		RawInput      json.RawMessage `json:"rawInput"`
		Entries       json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(upd, &u) != nil {
		return
	}
	switch u.SessionUpdate {
	case "agent_message_chunk":
		appendText(sm, EntryAssistantText, textFromContent(u.Content), seq)
	case "agent_thought_chunk":
		appendText(sm, EntryThinking, textFromContent(u.Content), seq)
	case "user_message_chunk":
		appendText(sm, EntryUser, textFromContent(u.Content), seq)
	case "tool_call", "tool_call_update":
		mergeToolCall(sm, u.ToolCallID, u.SessionUpdate, u.Title, u.Kind, u.Status, u.RawInput, u.Content, seq)
	case "plan":
		applyPlan(sm, u.Entries, seq)
	}
}

func textFromContent(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var one struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &one) == nil && one.Text != "" {
		return one.Text
	}
	var arr []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &arr) == nil {
		var b strings.Builder
		for _, it := range arr {
			if it.Type == "text" || it.Type == "" {
				b.WriteString(it.Text)
			}
		}
		return b.String()
	}
	return ""
}

func appendText(sm *SessionModel, kind EntryKind, text string, seq uint64) {
	if text == "" {
		return
	}
	if n := len(sm.Entries); n > 0 && sm.Entries[n-1].Kind == kind {
		sm.Entries[n-1].Text += text
		sm.Entries[n-1].UpdatedSeq = seq
		return
	}
	sm.NextEntry++
	sm.Entries = append(sm.Entries, Entry{
		ID: fmt.Sprintf("%s-%d", kind, sm.NextEntry), Kind: kind, Text: text, UpdatedSeq: seq,
	})
}

// findToolCall returns the entry index whose ToolCallID matches, or -1.
func findToolCall(sm *SessionModel, toolCallID string) int {
	for i := range sm.Entries {
		if sm.Entries[i].Kind == EntryToolCall && sm.Entries[i].ToolCallID == toolCallID {
			return i
		}
	}
	return -1
}

func mergeToolCall(sm *SessionModel, toolCallID, kind string, title, toolKind, status *string,
	rawInput, content json.RawMessage, seq uint64) {
	if toolCallID == "" {
		return
	}
	idx := findToolCall(sm, toolCallID)
	if idx < 0 {
		sm.NextEntry++
		sm.Entries = append(sm.Entries, Entry{
			ID: fmt.Sprintf("tool-%d", sm.NextEntry), Kind: EntryToolCall, ToolCallID: toolCallID,
			ToolStatus: "pending", UpdatedSeq: seq,
		})
		idx = len(sm.Entries) - 1
	}
	e := &sm.Entries[idx]
	if title != nil {
		e.Title = *title
	}
	if toolKind != nil {
		e.ToolKind = *toolKind
	}
	if status != nil {
		e.ToolStatus = *status
	}
	if len(rawInput) > 0 && string(rawInput) != "null" {
		e.RawInput = string(rawInput)
	}
	if len(content) > 0 && string(content) != "null" {
		items, diffs, text := parseToolContent(content)
		e.Content = items
		e.Diffs = diffs
		e.RawOutput = text
	}
	e.UpdatedSeq = seq
}

func parseToolContent(raw json.RawMessage) ([]ContentItem, []DiffItem, string) {
	var elements []json.RawMessage
	if json.Unmarshal(raw, &elements) != nil {
		elements = []json.RawMessage{raw}
	}
	var items []ContentItem
	var diffs []DiffItem
	var text strings.Builder
	for _, el := range elements {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(el, &head)
		switch head.Type {
		case "diff":
			var d struct {
				Path    string `json:"path"`
				OldText string `json:"oldText"`
				NewText string `json:"newText"`
			}
			_ = json.Unmarshal(el, &d)
			diffs = append(diffs, DiffItem{Path: d.Path, OldText: d.OldText, NewText: d.NewText})
			items = append(items, ContentItem{Type: "diff", Path: d.Path, OldText: d.OldText, NewText: d.NewText})
		case "terminal":
			var t struct {
				TerminalID string `json:"terminalId"`
			}
			_ = json.Unmarshal(el, &t)
			items = append(items, ContentItem{Type: "terminal", TerminalID: t.TerminalID})
		case "content":
			var w struct {
				Content struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			_ = json.Unmarshal(el, &w)
			if w.Content.Type == "text" || w.Content.Text != "" {
				items = append(items, ContentItem{Type: "content", Text: w.Content.Text})
				text.WriteString(w.Content.Text)
			}
		case "text", "":
			var t struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(el, &t)
			if t.Text != "" {
				items = append(items, ContentItem{Type: "content", Text: t.Text})
				text.WriteString(t.Text)
			}
		}
	}
	return items, diffs, text.String()
}

func applyPlan(sm *SessionModel, entries json.RawMessage, seq uint64) {
	var items []struct {
		Content  string `json:"content"`
		Status   string `json:"status"`
		Priority string `json:"priority"`
	}
	_ = json.Unmarshal(entries, &items)
	var b strings.Builder
	for i, it := range items {
		if i > 0 {
			b.WriteByte('\n')
		}
		mark := "[ ]"
		switch it.Status {
		case "completed":
			mark = "[x]"
		case "in_progress":
			mark = "[~]"
		}
		b.WriteString(mark + " " + it.Content)
	}
	text := b.String()
	for i := len(sm.Entries) - 1; i >= 0; i-- {
		if sm.Entries[i].Kind == EntryPlan {
			sm.Entries[i].Text = text
			sm.Entries[i].UpdatedSeq = seq
			return
		}
	}
	sm.NextEntry++
	sm.Entries = append(sm.Entries, Entry{
		ID: fmt.Sprintf("plan-%d", sm.NextEntry), Kind: EntryPlan, Text: text, UpdatedSeq: seq,
	})
}
