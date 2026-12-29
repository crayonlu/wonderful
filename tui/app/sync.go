package app

import (
	"context"
	"encoding/json"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// syncOnReady calls session/list, subscribes to roster/changed, discovers the
// server op/skill catalogues and (on the first connection) loads transcripts.
func (m *Model) syncOnReady(gen uint64) tea.Cmd {
	if m.tr == nil || m.tr.Generation() != gen {
		return nil
	}
	// The initial sync replays every tracked session via session/load; clear
	// cached entries first so replay is the single source of truth (0858).
	if gen == 1 || !m.synced {
		ids := make([]string, 0, len(m.state.Sessions))
		for sid := range m.state.Sessions {
			ids = append(ids, sid)
		}
		for _, sid := range ids {
			m.reduce(reducer.ClearSessionEntriesMsg{SessionID: sid})
		}
	}
	return func() tea.Msg {
		if m.tr == nil || m.tr.Generation() != gen {
			return nil
		}
		ctx, cancel := callCtx()
		defer cancel()
		var list struct {
			Sessions []struct {
				SessionID string `json:"sessionId"`
			} `json:"sessions"`
		}
		if err := m.tr.Call(ctx, "session/list", nil, &list); err != nil {
			return syncDoneMsg{gen: gen, err: err}
		}
		var roster struct {
			Entries []reducer.RosterRow `json:"entries"`
		}
		if err := m.tr.Call(ctx, "_com.wonderful/roster/subscribe", nil, &roster); err != nil {
			return syncDoneMsg{gen: gen, err: err}
		}
		ids := make([]string, 0, len(list.Sessions))
		for _, s := range list.Sessions {
			if s.SessionID != "" {
				ids = append(ids, s.SessionID)
			}
		}
		ops, skills := m.discoverCatalogues(ctx)
		if gen == 1 || !m.synced {
			for _, sid := range ids {
				m.tr.TrackSession(sid)
				_ = m.tr.Call(ctx, "session/load", map[string]any{"sessionId": sid}, nil)
			}
		}
		return syncDoneMsg{gen: gen, sessions: ids, entries: roster.Entries, ops: ops, skills: skills}
	}
}

func (m *Model) discoverCatalogues(ctx context.Context) (map[string]bool, []skillSpec) {
	var ops map[string]bool
	var out struct {
		OK     bool `json:"ok"`
		Result []struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if err := m.tr.Call(ctx, "_com.wonderful/op/call",
		map[string]any{"op": "op.list", "args": json.RawMessage(`{}`)}, &out); err == nil && out.OK {
		ops = make(map[string]bool, len(out.Result))
		for _, op := range out.Result {
			if op.ID != "" {
				ops[op.ID] = true
			}
		}
	}
	var skills []skillSpec
	if m.cfg.EnableSkillDiscovery {
		var sres struct {
			OK     bool            `json:"ok"`
			Result json.RawMessage `json:"result"`
		}
		if err := m.tr.Call(ctx, "_com.wonderful/op/call",
			map[string]any{"op": "skill.list", "args": json.RawMessage(`{}`)}, &sres); err == nil && sres.OK {
			skills = parseSkills(sres.Result)
		}
	}
	return ops, skills
}

func parseSkills(raw json.RawMessage) []skillSpec {
	var list []skillSpec
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var wrapped struct {
		Skills []skillSpec `json:"skills"`
	}
	if json.Unmarshal(raw, &wrapped) == nil {
		return wrapped.Skills
	}
	return nil
}
