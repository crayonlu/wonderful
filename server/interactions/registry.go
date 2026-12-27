// Package interactions implements the server-wide shared interaction registry
// with first-answer-wins CAS semantics and cancellation broadcasts (0814).
package interactions

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/crayonlu/wonderful/server/proto"
)

// Interaction is one blocking approval / ask_user / plan decision.
type Interaction struct {
	ID         string          `json:"interactionId"`
	SessionID  string          `json:"sessionId"`
	Kind       string          `json:"kind"` // permission | ask | plan
	ToolCallID string          `json:"toolCallId,omitempty"`
	State      string          `json:"state"` // open | resolved | cancelled
	Payload    json.RawMessage `json:"payload"`
}

// ResolveResult reports whether this call's answer won.
type ResolveResult struct {
	Accepted      bool   `json:"accepted"`
	AlreadyClosed bool   `json:"alreadyClosed"`
	Reason        string `json:"reason,omitempty"`
}

// ClosedEvent is emitted once per resolved or cancelled interaction for
// broadcasting _com.wonderful/interaction/resolved.
type ClosedEvent struct {
	SessionID     string `json:"sessionId"`
	InteractionID string `json:"interactionId"`
	ToolCallID    string `json:"toolCallId,omitempty"`
	Outcome       string `json:"outcome"` // resolved | cancelled
}

// InteractionRegistry is the thread-safe contract.
type InteractionRegistry interface {
	Open(in Interaction) Interaction
	Resolve(sessionID, id string, answer func() error) (ResolveResult, error)
	CancelSession(sessionID string) []Interaction
	OpenForSession(sessionID string) []Interaction
}

type regEntry struct {
	in    Interaction
	claim string // internal: "open" | "executing" | "resolved" | "cancelled"
}

type Registry struct {
	mu      sync.Mutex
	items   map[string]*regEntry // key = sessionID + "\x00" + id
	seq     map[string]int
	OnClose func(ClosedEvent)
}

func NewRegistry() *Registry {
	return &Registry{items: map[string]*regEntry{}, seq: map[string]int{}}
}

func keyOf(sessionID, id string) string { return sessionID + "\x00" + id }

// Open registers an open interaction. Existing IDs are returned unchanged.
func (r *Registry) Open(in Interaction) Interaction {
	r.mu.Lock()
	defer r.mu.Unlock()
	if in.Kind == "" {
		in.Kind = "permission"
	}
	in.State = "open"
	k := keyOf(in.SessionID, in.ID)
	if ex, ok := r.items[k]; ok {
		if ex.claim == "open" || ex.claim == "executing" {
			return ex.in
		}
	}
	if in.ID == "" {
		r.seq[in.SessionID]++
		in.ID = in.SessionID + "-int-" + itoa(r.seq[in.SessionID])
	}
	cp := in
	r.items[keyOf(in.SessionID, in.ID)] = &regEntry{in: cp, claim: "open"}
	return in
}

// Resolve atomically claims (sessionID, id) and runs answer outside the lock.
// Concurrent or late resolvers never run answer again.
func (r *Registry) Resolve(sessionID, id string, answer func() error) (ResolveResult, error) {
	r.mu.Lock()
	e, ok := r.items[keyOf(sessionID, id)]
	if !ok {
		r.mu.Unlock()
		return ResolveResult{}, &proto.Error{Code: proto.CodeInvalidParams, Message: "unknown interactionId", Data: proto.ErrorData{Code: "WF8102", Op: "interaction.resolve", Msg: "unknown interactionId"}}
	}
	if e.in.SessionID != sessionID {
		r.mu.Unlock()
		return ResolveResult{}, &proto.Error{Code: proto.CodeInvalidParams, Message: "session mismatch", Data: proto.ErrorData{Code: "WF8102", Op: "interaction.resolve", Msg: "sessionId does not match interaction"}}
	}
	if e.claim != "open" {
		state := e.claim
		if state == "executing" {
			state = "resolved"
		}
		r.mu.Unlock()
		return ResolveResult{Accepted: false, AlreadyClosed: true, Reason: "already " + state}, nil
	}
	// Claim under lock; answer runs after unlock (never re-entrant deadlock).
	e.claim = "executing"
	e.in.State = "resolved"
	in := e.in
	onClose := r.OnClose
	r.mu.Unlock()

	var err error
	if answer != nil {
		err = answer()
	}
	r.mu.Lock()
	if err != nil {
		e.claim = "cancelled"
		e.in.State = "cancelled"
	} else {
		e.claim = "resolved"
	}
	r.mu.Unlock()

	if onClose != nil {
		outcome := "resolved"
		if err != nil {
			outcome = "cancelled"
		}
		onClose(ClosedEvent{SessionID: in.SessionID, InteractionID: in.ID, ToolCallID: in.ToolCallID, Outcome: outcome})
	}
	if err != nil {
		return ResolveResult{Accepted: false, AlreadyClosed: true, Reason: err.Error()}, err
	}
	return ResolveResult{Accepted: true}, nil
}

// CancelSession cancels every open interaction of one session and broadcasts
// closure for each cancelled item. Other sessions are untouched.
func (r *Registry) CancelSession(sessionID string) []Interaction {
	r.mu.Lock()
	var out []Interaction
	var onClose func(ClosedEvent)
	if r.OnClose != nil {
		onClose = r.OnClose
	}
	for _, e := range r.items {
		if e.in.SessionID == sessionID && e.claim == "open" {
			e.claim = "cancelled"
			e.in.State = "cancelled"
			out = append(out, e.in)
		}
	}
	r.mu.Unlock()
	for _, in := range out {
		if onClose != nil {
			onClose(ClosedEvent{SessionID: in.SessionID, InteractionID: in.ID, ToolCallID: in.ToolCallID, Outcome: "cancelled"})
		}
	}
	return out
}

// OpenForSession returns only currently open interactions (not executing ones).
func (r *Registry) OpenForSession(sessionID string) []Interaction {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Interaction{}
	for _, e := range r.items {
		if e.claim == "open" && (sessionID == "" || e.in.SessionID == sessionID) {
			out = append(out, e.in)
		}
	}
	return out
}

var ErrInvalidKind = errors.New("interaction kind must be permission, ask or plan")

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
