// Package reducer implements the pure TUI state reducer and transcript model
// (issue 0820): every server event or user intent becomes a Msg, and
// Reduce(st, msg) returns a fresh UiState without mutating its input.
package reducer

import "encoding/json"

// ViewKind selects the top-level UI view.
type ViewKind string

const (
	ViewDashboard ViewKind = "dashboard"
	ViewSession   ViewKind = "session"
)

// EntryKind is the closed set of transcript entry kinds.
type EntryKind string

const (
	EntryUser          EntryKind = "user"
	EntryAssistantText EntryKind = "assistant_text"
	EntryThinking      EntryKind = "thinking"
	EntryToolCall      EntryKind = "tool_call"
	EntryPlan          EntryKind = "plan"
	EntrySubagentRef   EntryKind = "subagent_ref"
	EntryCompaction    EntryKind = "compaction"
	EntryNotice        EntryKind = "notice"
	EntryError         EntryKind = "error"
)

// DiffItem is one file diff embedded in a tool_call content array.
type DiffItem struct {
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// ContentItem is one parsed ACP tool_call content array element.
type ContentItem struct {
	Type       string `json:"type"` // content | diff | terminal
	Text       string `json:"text,omitempty"`
	Path       string `json:"path,omitempty"`
	OldText    string `json:"oldText,omitempty"`
	NewText    string `json:"newText,omitempty"`
	TerminalID string `json:"terminalId,omitempty"`
}

// SubagentInfo is the client-side projection of one child subagent.
type SubagentInfo struct {
	ChildSessionID string `json:"childSessionId"`
	Title          string `json:"title,omitempty"`
	Description    string `json:"description,omitempty"`
	State          string `json:"state"` // running | requires_action | idle | unknown
	StopReason     string `json:"stopReason,omitempty"`
}

// SubagentView is the ACP subagent_update projection kept on the parent session
// (issue 0830).
type SubagentView struct {
	ID           string `json:"id"`
	ParentID     string `json:"parentId,omitempty"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
	State        string `json:"state,omitempty"` // running | requires_action | idle | unknown
	StopReason   string `json:"stopReason,omitempty"`
	HasCancelCap bool   `json:"hasCancelCap,omitempty"`
}

// Entry is one row in a session transcript.
type Entry struct {
	ID         string         `json:"id"`
	Kind       EntryKind      `json:"kind"`
	ToolCallID string         `json:"toolCallId,omitempty"`
	Title      string         `json:"title,omitempty"`
	ToolKind   string         `json:"toolKind,omitempty"`
	ToolStatus string         `json:"toolStatus,omitempty"` // pending | in_progress | completed | failed
	Text       string         `json:"text,omitempty"`
	RawInput   string         `json:"rawInput,omitempty"`
	RawOutput  string         `json:"rawOutput,omitempty"`
	Diffs      []DiffItem     `json:"diffs,omitempty"`
	Content    []ContentItem  `json:"content,omitempty"`
	Children   []SubagentInfo `json:"children,omitempty"`
	Expanded   bool           `json:"expanded,omitempty"`
	UpdatedSeq uint64         `json:"updatedSeq,omitempty"`
}

// SessionModel is the independent transcript/draft state of one session.
type SessionModel struct {
	SessionID      string  `json:"sessionId"`
	Entries        []Entry `json:"entries"`
	Draft          string  `json:"draft,omitempty"`
	Cursor         int     `json:"cursor,omitempty"`
	ViewportTop    int     `json:"viewportTop,omitempty"`
	FollowTail     bool    `json:"followTail"`
	LastSeq        uint64  `json:"lastSeq,omitempty"`
	LastGeneration uint64  `json:"lastGeneration,omitempty"`
	NextEntry      int     `json:"nextEntry,omitempty"`
	// Child subagent sessions are read-only: they never accept a prompt.
	IsChild         bool                    `json:"isChild,omitempty"`
	ParentSessionID string                  `json:"parentSessionId,omitempty"`
	Subagents       map[string]SubagentView `json:"subagents,omitempty"`
	SubagentIDs     []string                `json:"subagentIds,omitempty"`
}

// RosterRow mirrors one server roster entry.
type RosterRow struct {
	SessionID        string `json:"sessionId"`
	Title            string `json:"title,omitempty"`
	Cwd              string `json:"cwd,omitempty"`
	IsWorktree       bool   `json:"isWorktree,omitempty"`
	ModelID          string `json:"modelId,omitempty"`
	Activity         string `json:"activity,omitempty"`
	LastTurnSummary  string `json:"lastTurnSummary,omitempty"`
	Resident         bool   `json:"resident,omitempty"`
	LastChangeUnixMS int64  `json:"lastChangeUnixMs,omitempty"`
	Pinned           bool   `json:"pinned,omitempty"`
	Origin           string `json:"origin,omitempty"`
	ParentSessionID  string `json:"parentSessionId,omitempty"`
	IsSubagent       bool   `json:"isSubagent,omitempty"`
	ContextPercent   int    `json:"contextPercent,omitempty"`
	GitBranch        string `json:"gitBranch,omitempty"`
	Archived         bool   `json:"archived,omitempty"`
}

// ConnState is the reducer-visible connection status.
type ConnState struct {
	State      string `json:"state"`
	Generation uint64 `json:"generation,omitempty"`
}

// Interaction is one pending approval / ask / plan modal.
type Interaction struct {
	ID         string          `json:"interactionId"`
	SessionID  string          `json:"sessionId"`
	Kind       string          `json:"kind"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	Payload    json.RawMessage `json:"payload,omitempty"`
}

// UiState is the whole pure UI state.
type UiState struct {
	View            ViewKind                 `json:"view"`
	ActiveSessionID string                   `json:"activeSessionId,omitempty"`
	Conn            ConnState                `json:"conn"`
	Roster          map[string]RosterRow     `json:"roster"`
	Sessions        map[string]*SessionModel `json:"sessions"`
	Interactions    map[string]Interaction   `json:"interactions,omitempty"`
}

// NewState returns an empty, ready-to-reduce state.
func NewState() *UiState {
	return &UiState{
		View:         ViewDashboard,
		Conn:         ConnState{State: "connecting"},
		Roster:       map[string]RosterRow{},
		Sessions:     map[string]*SessionModel{},
		Interactions: map[string]Interaction{},
	}
}

// ---------------------------------------------------------------------------
// Messages (the closed input vocabulary of Reduce)
// ---------------------------------------------------------------------------

// Msg is an input to Reduce.
type Msg interface{ msgKind() string }

// ServerUpdateMsg carries one ACP session/update notification.
type ServerUpdateMsg struct {
	SessionID  string
	Update     json.RawMessage
	Seq        uint64
	Generation uint64
	IsReplay   bool
	NowMs      int64
}

func (ServerUpdateMsg) msgKind() string { return "server_update" }

// UserPromptMsg records a prompt the user submitted locally.
type UserPromptMsg struct {
	SessionID string
	Text      string
	NowMs     int64
}

func (UserPromptMsg) msgKind() string { return "user_prompt" }

// AppendEntryMsg appends a local transcript entry (notice, compaction, error)
// without mutating the previous state (issue 0837).
type AppendEntryMsg struct {
	SessionID string
	Kind      EntryKind
	Text      string
}

func (AppendEntryMsg) msgKind() string { return "append_entry" }

// SelectSessionMsg switches the active session without discarding buffers.
type SelectSessionMsg struct{ SessionID string }

func (SelectSessionMsg) msgKind() string { return "select_session" }

// DraftMsg updates one session's input draft.
type DraftMsg struct {
	SessionID string
	Text      string
}

func (DraftMsg) msgKind() string { return "draft" }

// ConnectionMsg reflects a transport status transition.
type ConnectionMsg struct {
	State      string
	Generation uint64
}

func (ConnectionMsg) msgKind() string { return "connection" }

// RosterChangedMsg applies a roster delta.
type RosterChangedMsg struct {
	Upserts []RosterRow
	Removed []string
}

func (RosterChangedMsg) msgKind() string { return "roster_changed" }

// InteractionRequestedMsg opens a modal.
type InteractionRequestedMsg struct{ Interaction Interaction }

func (InteractionRequestedMsg) msgKind() string { return "interaction_requested" }

// InteractionResolvedMsg dismisses a modal (unknown ids are a no-op).
type InteractionResolvedMsg struct{ InteractionID string }

func (InteractionResolvedMsg) msgKind() string { return "interaction_resolved" }

// ViewportMsg records scroll/follow state for one session.
type ViewportMsg struct {
	SessionID  string
	Top        int
	FollowTail bool
}

func (ViewportMsg) msgKind() string { return "viewport" }

// SetAllExpandedMsg sets Expanded on every tool_call and thinking entry of one
// session (issue 0842). Reduce clones the session's entry slice before writing.
type SetAllExpandedMsg struct {
	SessionID string
	Expanded  bool
}

func (SetAllExpandedMsg) msgKind() string { return "set_all_expanded" }

// SetThinkingExpandedMsg sets Expanded on every thinking entry of one session
// without touching tool cards (issue 0867).
type SetThinkingExpandedMsg struct {
	SessionID string
	Expanded  bool
}

func (SetThinkingExpandedMsg) msgKind() string { return "set_thinking_expanded" }

// ClearSessionEntriesMsg drops cached transcript entries before a reload after
// a successful rewind (0844).
type ClearSessionEntriesMsg struct{ SessionID string }

func (ClearSessionEntriesMsg) msgKind() string { return "clear_session_entries" }

// Effect is an intent the caller may perform after Reduce.
type Effect interface{ isEffect() }

// EffectCall asks the caller to issue one protocol call.
type EffectCall struct {
	Method string
	Params map[string]any
}

func (EffectCall) isEffect() {}
