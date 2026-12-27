package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrewind"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/roster"
)

// RewindPoint is one checkpoint exposed to clients (issue 0827).
type RewindPoint struct {
	EntryID        uint64 `json:"entryId"`
	CreatedAt      string `json:"createdAt"`
	FileSnapshots  int    `json:"numFileSnapshots"`
	PromptPreview  string `json:"promptPreview"`
	HasFileChanges bool   `json:"hasFileChanges"`
}

type rewindHandle struct {
	store *wfrewind.Store
	drv   wfrun.TurnDriver
	sess  *wfdurable.Session
}

type rewindParams struct {
	SessionID     string `json:"sessionId"`
	TargetEntryID uint64 `json:"targetEntryId"`
	Scope         string `json:"scope"`
	Force         bool   `json:"force"`
}

func (s *Server) rewindHandle(sessionID string) (*rewindHandle, *proto.Error) {
	if sessionID == "" {
		return nil, RPCError(-32602, "WF8102", "rewind", "sessionId is required")
	}
	drv, ok := s.reg.Driver(sessionID)
	if !ok || drv == nil {
		return nil, RPCError(-32602, "WF8102", "rewind", "session is not loaded")
	}
	rs, ok := drv.(interface{ RewindStore() *wfrewind.Store })
	if !ok {
		return nil, RPCError(-32000, "WF8103", "rewind", "session runtime has no rewind store")
	}
	st := rs.RewindStore()
	if st == nil {
		return nil, RPCError(-32000, "WF8103", "rewind", "rewind.shadowgit is not enabled")
	}
	return &rewindHandle{store: st, drv: drv, sess: controlSessionOf(drv)}, nil
}

// rpcRewind serves _com.wonderful/rewind/* (issue 0827).
func (s *Server) rpcRewind(method string, raw json.RawMessage) (any, *proto.Error) {
	var p rewindParams
	_ = json.Unmarshal(raw, &p)
	h, perr := s.rewindHandle(p.SessionID)
	if perr != nil {
		return nil, perr
	}
	switch method {
	case "_com.wonderful/rewind/list":
		return s.rewindList(h), nil
	case "_com.wonderful/rewind/preview":
		files, err := h.store.DiffFiles(context.Background(), p.TargetEntryID)
		if err != nil {
			return nil, RPCError(-32000, string(wfcore.CodeOf(err)), method, err.Error())
		}
		return map[string]any{
			"targetEntryId": p.TargetEntryID,
			"files":         files,
			"promptPreview": promptPreview(h.sess, p.TargetEntryID),
		}, nil
	case "_com.wonderful/rewind/to":
		// Hard safety invariant: never rewind a session that is working or
		// waiting for human input.
		if act := s.sessionActivity(p.SessionID); act == roster.ActWorking || act == roster.ActNeedsInput {
			return nil, RPCError(-32000, "WF7205", method,
				"session_busy: cancel the running turn before rewinding")
		}
		return s.rewindTo(h, p, method)
	case "_com.wonderful/rewind/undo":
		if err := h.store.UndoRestore(context.Background()); err != nil {
			return nil, RPCError(-32000, string(wfcore.CodeOf(err)), method, err.Error())
		}
		return map[string]any{"success": true, "canUndo": h.store.CanUndo()}, nil
	}
	return nil, &proto.Error{Code: proto.CodeMethodNotFound, Message: "method not found: " + method}
}

func (s *Server) rewindList(h *rewindHandle) map[string]any {
	cps := h.store.Checkpoints()
	points := make([]RewindPoint, 0, len(cps))
	for _, cp := range cps {
		files, err := h.store.DiffFiles(context.Background(), cp.UserEntryID)
		if err != nil {
			files = nil
		}
		points = append(points, RewindPoint{
			EntryID:        cp.UserEntryID,
			CreatedAt:      cp.TS.UTC().Format(time.RFC3339),
			FileSnapshots:  len(files),
			PromptPreview:  promptPreview(h.sess, cp.UserEntryID),
			HasFileChanges: len(files) > 0,
		})
	}
	return map[string]any{"points": points, "canUndo": h.store.CanUndo()}
}

func (s *Server) rewindTo(h *rewindHandle, p rewindParams, method string) (any, *proto.Error) {
	scope := wfrewind.ScopeBoth
	switch p.Scope {
	case "", "both":
		scope = wfrewind.ScopeBoth
	case "files":
		scope = wfrewind.ScopeFiles
	case "conversation":
		scope = wfrewind.ScopeConversation
	default:
		return nil, RPCError(-32602, "WF8102", method, "unknown scope "+p.Scope)
	}
	files, _ := h.store.DiffFiles(context.Background(), p.TargetEntryID)
	disclosures, err := h.store.Restore(context.Background(), wfrewind.RestoreRequest{
		To: p.TargetEntryID, Scope: scope, Force: p.Force,
	})
	if err != nil {
		if wfcore.CodeOf(err) == wfcore.WF7203 && !p.Force {
			// Worktree conflict: report it without mutating anything.
			return map[string]any{
				"success": false, "conflicts": files, "revertedFiles": []string{},
				"cleanFiles": []string{}, "canUndo": h.store.CanUndo(),
				"error": err.Error(),
			}, nil
		}
		return nil, RPCError(-32000, string(wfcore.CodeOf(err)), method, err.Error())
	}
	if scope == wfrewind.ScopeConversation || scope == wfrewind.ScopeBoth {
		if rr, ok := h.drv.(interface{ ReloadFromDurable(context.Context) error }); ok {
			_ = rr.ReloadFromDurable(context.Background())
		}
	}
	lines := make([]string, 0, len(disclosures))
	for _, d := range disclosures {
		lines = append(lines, d.Line)
	}
	return map[string]any{
		"success": true, "revertedFiles": files, "cleanFiles": []string{}, "conflicts": []string{},
		"disclosures": lines, "canUndo": h.store.CanUndo(),
		"promptText": promptPreview(h.sess, p.TargetEntryID),
	}, nil
}

// promptPreview extracts the user prompt recorded at one durable entry.
func promptPreview(sess *wfdurable.Session, entryID uint64) string {
	if sess == nil {
		return ""
	}
	for _, e := range sess.Entries(wfdurable.RootConversationID) {
		if uint64(e.ID) != entryID {
			continue
		}
		for _, m := range e.Model {
			u, ok := m.(message.ItemUser)
			if !ok {
				continue
			}
			for _, c := range u.Content {
				if c.Text != "" {
					return oneLinePreview(c.Text, 120)
				}
			}
		}
	}
	return ""
}

func oneLinePreview(s string, max int) string {
	out := make([]rune, 0, max)
	for _, r := range s {
		if r == '\n' || r == '\r' {
			r = ' '
		}
		out = append(out, r)
		if len(out) >= max {
			break
		}
	}
	return string(out)
}
