package dashboard

import (
	"sort"

	"github.com/crayonlu/wonderful/tui/reducer"
)

// FocusZone is which dashboard region owns keyboard focus.
type FocusZone int

const (
	ZoneActions FocusZone = iota
	ZoneList
	ZoneDispatch
)

// KeyKind enumerates the abstract keys the dashboard handles.
type KeyKind int

const (
	KeyChar KeyKind = iota
	KeyUp
	KeyDown
	KeyEnter
	KeyEsc
	KeyCtrlX
	KeyCtrlT
	KeyCtrlR
	KeyCtrlG
	KeyCtrlBackslash // Ctrl+\
	KeyNextSession   // ]
	KeyPrevSession   // [
	KeyPageUp
	KeyPageDown
)

// KeyEvent is one abstract key press.
type KeyEvent struct {
	Kind KeyKind
	Char rune
}

// Effect is an intent produced by HandleKey for the caller to perform.
type Effect interface{ isEffect() }

// SendSessionCancel cancels the running turn (never deletes the session).
type SendSessionCancel struct{ SessionID string }

func (SendSessionCancel) isEffect() {}

// SendSessionDelete deletes a session (only after the 2s double-confirm).
type SendSessionDelete struct{ SessionID string }

func (SendSessionDelete) isEffect() {}

// SendPrompt sends a reply to the selected session.
type SendPrompt struct{ SessionID, Text string }

func (SendPrompt) isEffect() {}

// SendSetTitle renames a session.
type SendSetTitle struct{ SessionID, Title string }

func (SendSetTitle) isEffect() {}

// SendPin toggles a session's pinned state.
type SendPin struct {
	SessionID string
	Pinned    bool
}

func (SendPin) isEffect() {}

// QuitUI disconnects and exits the TUI client.
type QuitUI struct{}

func (QuitUI) isEffect() {}

// UXState is the dashboard-level interaction state (issue 0823) plus the
// reducer state it derives rows from.
type UXState struct {
	reducer.UiState
	FocusZone          FocusZone
	PeekOpen           bool
	PreviewEnabled     bool
	SearchActive       bool
	Filter             string
	Grouping           Grouping
	CollapsedGroups    map[string]bool
	ExpandedMore       map[string]bool
	DeleteArmedID      string
	DeleteArmedUntilMS int64
	Draft              string
	Rows               []Row
	SelectedIndex      int // index into Rows; -1 = no row selected (actions)
	DetailIndex        int // position among Visible when View == ViewSession
	Visible            []string
}

// NewUXState returns an empty dashboard interaction state.
func NewUXState() UXState {
	return UXState{UiState: *reducer.NewState(), SelectedIndex: -1}
}

func rosterSlice(m map[string]reducer.RosterRow) []reducer.RosterRow {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]reducer.RosterRow, 0, len(ids))
	for _, id := range ids {
		out = append(out, m[id])
	}
	return out
}

func optionsFrom(st UXState) DashboardViewOptions {
	return DashboardViewOptions{
		Grouping:        st.Grouping,
		Filter:          st.Filter,
		SearchActive:    st.SearchActive,
		CollapsedGroups: st.CollapsedGroups,
		ExpandedMore:    st.ExpandedMore,
		PreviewEnabled:  st.PreviewEnabled,
		SelectedIndex:   st.SelectedIndex,
	}
}

func visibleIDs(rows []Row) []string {
	var out []string
	for _, r := range rows {
		if r.Kind == RowEntry {
			out = append(out, r.SessionID)
		}
	}
	return out
}

// refreshRows rebuilds derived rows from the current roster and options.
func refreshRows(st UXState, nowMS int64) UXState {
	st.Rows = BuildDashboardRows(rosterSlice(st.UiState.Roster), optionsFrom(st), nowMS)
	st.Visible = visibleIDs(st.Rows)
	if st.SelectedIndex >= len(st.Rows) {
		st.SelectedIndex = -1
	}
	if st.SelectedIndex < -1 {
		st.SelectedIndex = -1
	}
	return st
}

func selectedRow(st UXState) (Row, bool) {
	if st.SelectedIndex < 0 || st.SelectedIndex >= len(st.Rows) {
		return Row{}, false
	}
	r := st.Rows[st.SelectedIndex]
	if r.Kind != RowEntry {
		return Row{}, false
	}
	return r, true
}

// HandleKey is the pure dashboard key reducer: it never mutates its input and
// returns the next state plus effects to execute.
func HandleKey(st UXState, key KeyEvent, nowMS int64) (UXState, []Effect) {
	st = refreshRows(st, nowMS)

	// Any key other than Ctrl+X cancels an armed deletion window.
	wasDeleteArmed := st.DeleteArmedID != ""
	if key.Kind != KeyCtrlX {
		st.DeleteArmedID = ""
		st.DeleteArmedUntilMS = 0
	}
	if wasDeleteArmed && key.Kind == KeyEsc {
		return st, nil
	}

	if key.Kind == KeyEsc {
		return handleEsc(st, nowMS)
	}

	if key.Kind == KeyCtrlBackslash {
		if st.View == reducer.ViewSession {
			st.View = reducer.ViewDashboard
			return st, nil
		}
		return st, []Effect{QuitUI{}}
	}

	if key.Kind == KeyCtrlG {
		if st.Grouping == GroupByState {
			st.Grouping = GroupByDir
		} else {
			st.Grouping = GroupByState
		}
		st = refreshRows(st, nowMS)
		return st, nil
	}

	if st.View == reducer.ViewSession {
		return handleDetailKey(st, key, nowMS)
	}

	switch key.Kind {
	case KeyUp:
		st = navigate(st, -1)
	case KeyDown:
		st = navigate(st, +1)
	case KeyEnter:
		if r, ok := selectedRow(st); ok {
			st.SearchActive = false
			st.View = reducer.ViewSession
			st.ActiveSessionID = r.SessionID
			for i, id := range st.Visible {
				if id == r.SessionID {
					st.DetailIndex = i
					break
				}
			}
		}
	case KeyCtrlX:
		return handleCtrlX(st, nowMS)
	}
	return st, nil
}

func handleEsc(st UXState, nowMS int64) (UXState, []Effect) {
	// Open interaction modals own Esc completely (0824 layer handles them
	// before this function); the dashboard ladder never runs under a modal.
	if len(st.Interactions) > 0 {
		return st, nil
	}
	if st.SearchActive {
		st.SearchActive = false
		return st, nil
	}
	if st.PeekOpen {
		st.PeekOpen = false
		return st, nil
	}
	if st.Filter != "" {
		targetSID := st.ActiveSessionID
		if r, ok := selectedRow(st); ok {
			targetSID = r.SessionID
		}
		st.Filter = ""
		st = refreshRows(st, nowMS)
		st.SelectedIndex = -1
		if targetSID != "" {
			for i, r := range st.Rows {
				if r.Kind == RowEntry && r.SessionID == targetSID {
					st.SelectedIndex = i
					break
				}
			}
		}
		return st, nil
	}
	if st.FocusZone == ZoneDispatch {
		st.FocusZone = ZoneActions
		return st, nil
	}
	if st.View == reducer.ViewSession {
		st.View = reducer.ViewDashboard
		return st, nil
	}
	if st.SelectedIndex >= 0 {
		st.SelectedIndex = -1
		return st, nil
	}
	return st, []Effect{QuitUI{}}
}

func navigate(st UXState, dir int) UXState {
	var positions []int
	for i, r := range st.Rows {
		if r.Kind == RowEntry {
			positions = append(positions, i)
		}
	}
	if len(positions) == 0 {
		st.SelectedIndex = -1
		return st
	}
	cur := -1
	for k, p := range positions {
		if p == st.SelectedIndex {
			cur = k
			break
		}
	}
	var nk int
	if cur < 0 {
		if dir > 0 {
			nk = 0
		} else {
			nk = len(positions) - 1
		}
	} else {
		nk = (cur + dir + len(positions)) % len(positions)
	}
	st.SelectedIndex = positions[nk]
	if st.PreviewEnabled {
		st.PeekOpen = true
	}
	return st
}

func handleCtrlX(st UXState, nowMS int64) (UXState, []Effect) {
	r, ok := selectedRow(st)
	if !ok {
		return st, nil
	}
	sid := r.SessionID
	activity := ""
	if row, ok := st.UiState.Roster[sid]; ok {
		activity = row.Activity
	}
	switch activity {
	case "working":
		// Cancel the running turn; never delete a working session.
		return st, []Effect{SendSessionCancel{SessionID: sid}}
	case "needs_input":
		return st, nil
	}
	if st.DeleteArmedID == sid && st.DeleteArmedUntilMS > 0 && nowMS <= st.DeleteArmedUntilMS {
		st.DeleteArmedID = ""
		st.DeleteArmedUntilMS = 0
		return st, []Effect{SendSessionDelete{SessionID: sid}}
	}
	st.DeleteArmedID = sid
	st.DeleteArmedUntilMS = nowMS + 2000
	return st, nil
}

func handleDetailKey(st UXState, key KeyEvent, nowMS int64) (UXState, []Effect) {
	switch key.Kind {
	case KeyNextSession:
		cycleDetail(&st, +1)
	case KeyPrevSession:
		cycleDetail(&st, -1)
	}
	return st, nil
}

func cycleDetail(st *UXState, dir int) {
	if len(st.Visible) == 0 {
		return
	}
	idx := st.DetailIndex
	if idx < 0 || idx >= len(st.Visible) {
		idx = 0
	}
	idx = (idx + dir + len(st.Visible)) % len(st.Visible)
	st.DetailIndex = idx
	st.ActiveSessionID = st.Visible[idx]
	for i, r := range st.Rows {
		if r.Kind == RowEntry && r.SessionID == st.ActiveSessionID {
			st.SelectedIndex = i
			break
		}
	}
}
