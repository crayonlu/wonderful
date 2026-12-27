package app

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/server/transport"
)

// handleSubagentEvent maps wfsubagent lifecycle events into ACP
// subagent_update announcements and publishes them through the parent's hub
// stream (so fan-out and late-attach replay share one ordered log).
func (s *Server) handleSubagentEvent(parentSessionID string, ev wfrun.SubagentEventView) {
	if ev.ID == "" {
		return
	}
	s.subMu.Lock()
	b, ok := s.subagents[ev.ID]
	if !ok {
		b = &SubagentBinding{ChildSessionID: ev.ID, ParentSessionID: parentSessionID}
		s.subagents[ev.ID] = b
		s.subOrder[parentSessionID] = append(s.subOrder[parentSessionID], ev.ID)
	}
	if ev.Name != "" {
		b.Title = ev.Name
	}
	if ev.Kind != "" {
		b.Description = ev.Kind
	}
	switch ev.Type {
	case "start":
		b.State = "running"
		b.StopReason = ""
	case "stop":
		b.State, b.StopReason = mapStopReason(ev.StopReason)
	}
	snap := *b
	s.subMu.Unlock()

	upd := ToSubagentUpdate(snap)
	s.hub.Publish(parentSessionID, "subagent_update", 0, marshalJSON(upd), false)
}

func mapStopReason(reason string) (state, stopReason string) {
	switch reason {
	case "completed":
		return "idle", "end_turn"
	case "aborted":
		return "idle", "cancelled"
	case "error", "max_tokens":
		return "idle", "error"
	default:
		return "unknown", "" // omit state per ACP patch semantics
	}
}

// MapStopReason exposes the ACP stopReason->state mapping (0815 AC-2).
func MapStopReason(reason string) (state, stopReason string) { return mapStopReason(reason) }

// SubagentIDs returns the child session ids spawned by a parent, in spawn order.
func (s *Server) SubagentIDs(parentSessionID string) []string {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	return append([]string(nil), s.subOrder[parentSessionID]...)
}

// InvokeTool runs a registered tool on a loaded session through the wfrun seam.
func (s *Server) InvokeTool(ctx context.Context, drv wfrun.TurnDriver, name string, args json.RawMessage) error {
	inv, ok := drv.(wfrun.ToolInvoker)
	if !ok {
		return RPCError(-32000, "WF8103", "tool.invoke", "session runtime does not expose the tool seam")
	}
	_, err := inv.InvokeTool(ctx, name, args)
	return err
}

func (s *Server) isSubagentID(id string) bool {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	_, ok := s.subagents[id]
	return ok
}

func (s *Server) markSubagentCancelled(childID string) {
	s.subMu.Lock()
	b, ok := s.subagents[childID]
	if !ok {
		s.subMu.Unlock()
		return
	}
	b.State = "idle"
	b.StopReason = "cancelled"
	snap := *b
	s.subMu.Unlock()
	s.hub.Publish(snap.ParentSessionID, "subagent_update", 0, marshalJSON(ToSubagentUpdate(snap)), false)
}

// backfillSubagentsForParent synchronously sends subagent announcements to ONE
// client before its pump starts delivering child/live events (0815 AC-3).
func (s *Server) backfillSubagentsForParent(c *transport.Conn, parentID string) {
	if !c.SubagentsSupported() {
		return
	}
	s.subMu.Lock()
	ids := append([]string(nil), s.subOrder[parentID]...)
	var binds []SubagentBinding
	for _, id := range ids {
		if b, ok := s.subagents[id]; ok {
			binds = append(binds, *b)
		}
	}
	s.subMu.Unlock()
	for _, b := range binds {
		upd := ToSubagentUpdate(b)
		_ = c.Notify("session/update", map[string]any{"sessionId": parentID, "update": upd})
	}
}

func (s *Server) backfillAllSubagents(c *transport.Conn) {
	if !c.SubagentsSupported() {
		return
	}
	s.subMu.Lock()
	parents := make([]string, 0, len(s.subOrder))
	for p := range s.subOrder {
		parents = append(parents, p)
	}
	s.subMu.Unlock()
	for _, p := range parents {
		s.backfillSubagentsForParent(c, p)
	}
}

// SubagentBindingOf returns the current binding for a child session.
func (s *Server) SubagentBindingOf(childID string) (SubagentBinding, bool) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	b, ok := s.subagents[childID]
	if !ok {
		return SubagentBinding{}, false
	}
	return *b, true
}

// PublishSubagentChildEvent publishes a child stream item on the parent's hub
// stream; only clients with subagents capability receive it (envelope type
// subagent_child_event carries childSessionId).
func (s *Server) PublishSubagentChildEvent(parentID, childID string, payload any) {
	wrapper := map[string]any{"childSessionId": childID, "payload": payload}
	s.hub.Publish(parentID, "subagent_child_event", 0, marshalJSON(wrapper), false)
}
