package reducer

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"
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
	case AppendEntryMsg:
		sm := ensureSession(next, m.SessionID)
		appendEntry(sm, m.Kind, m.Text, 0)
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
	case SetAllExpandedMsg:
		old := next.Sessions[m.SessionID]
		if old == nil {
			break
		}
		sm := ensureSession(next, m.SessionID)
		for i := range sm.Entries {
			switch sm.Entries[i].Kind {
			case EntryToolCall, EntryThinking:
				sm.Entries[i].Expanded = m.Expanded
			}
		}
	case SetThinkingExpandedMsg:
		old := next.Sessions[m.SessionID]
		if old == nil {
			break
		}
		sm := ensureSession(next, m.SessionID)
		for i := range sm.Entries {
			if sm.Entries[i].Kind == EntryThinking {
				sm.Entries[i].Expanded = m.Expanded
			}
		}
	case ClearSessionEntriesMsg:
		if old := next.Sessions[m.SessionID]; old != nil {
			c := *old
			c.Entries = nil
			c.LastSeq = 0
			next.Sessions[m.SessionID] = &c
		}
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
		Summary       string          `json:"summary"`
		Message       string          `json:"message"`
		Text          string          `json:"text"`
		Code          string          `json:"code"`
		Append        bool            `json:"append"`
		Meta          map[string]any  `json:"_meta"`
	}
	if json.Unmarshal(upd, &u) != nil {
		return
	}
	appendOutput := u.Append
	if u.Meta != nil {
		if v, ok := u.Meta["com.wonderful/append"].(bool); ok && v {
			appendOutput = true
		}
		if v, ok := u.Meta["append"].(bool); ok && v {
			appendOutput = true
		}
	}
	switch u.SessionUpdate {
	case "agent_message_chunk":
		appendText(sm, EntryAssistantText, textFromContent(u.Content), seq)
	case "agent_thought_chunk":
		appendText(sm, EntryThinking, textFromContent(u.Content), seq)
	case "user_message_chunk":
		text := textFromContent(u.Content)
		if strings.HasPrefix(text, "[image:") {
			// Keep the attachment placeholder on its own visible line when
			// merging into a locally echoed or replayed user prompt.
			if n := len(sm.Entries); n > 0 && sm.Entries[n-1].Kind == EntryUser &&
				sm.Entries[n-1].Text != "" && !strings.HasSuffix(sm.Entries[n-1].Text, "\n") {
				text = "\n" + text
			}
		}
		appendText(sm, EntryUser, text, seq)
	case "tool_call", "tool_call_update":
		mergeToolCall(sm, u.ToolCallID, u.SessionUpdate, u.Title, u.Kind, u.Status, u.RawInput, u.Content, appendOutput, seq)
	case "plan":
		applyPlan(sm, u.Entries, seq)
	case "compaction":
		text := firstNonEmpty(u.Summary, u.Message, textFromContent(u.Content))
		appendEntry(sm, EntryCompaction, text, seq)
	case "error":
		text := firstNonEmpty(u.Message, u.Text, textFromContent(u.Content))
		if u.Code != "" {
			if text != "" {
				text = u.Code + ": " + text
			} else {
				text = u.Code
			}
		}
		appendEntry(sm, EntryError, text, seq)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// appendEntry adds a distinct transcript entry (never merges with its predecessor).
func appendEntry(sm *SessionModel, kind EntryKind, text string, seq uint64) {
	if text == "" || (kind != EntryNotice && kind != EntryCompaction && kind != EntryError) {
		return
	}
	sm.NextEntry++
	sm.Entries = append(sm.Entries, Entry{
		ID: fmt.Sprintf("%s-%d", kind, sm.NextEntry), Kind: kind, Text: text, UpdatedSeq: seq,
	})
}

// maxToolOutput caps the retained text of one tool card at 256 KiB (issue 0834).
const maxToolOutput = 256 << 10

// boundedTail preserves the tail of a long stream, aligned to a UTF-8 rune start.
func boundedTail(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	const marker = "…"
	tail := s[len(s)-(limit-len(marker)):]
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return marker + tail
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
	rawInput, content json.RawMessage, appendOutput bool, seq uint64) {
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
		if appendOutput {
			e.Content = append(e.Content, items...)
			if len(e.Content) > maxContentItems {
				e.Content = append([]ContentItem(nil), e.Content[len(e.Content)-maxContentItems:]...)
			}
			e.Diffs = append(e.Diffs, diffs...)
			e.RawOutput = boundedTail(e.RawOutput+text, maxToolOutput)
		} else {
			e.Content = items
			e.Diffs = diffs
			e.RawOutput = boundedTail(text, maxToolOutput)
		}
	}
	e.UpdatedSeq = seq
}

// maxContentItems bounds the number of parsed content items kept per tool card.
const maxContentItems = 512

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
