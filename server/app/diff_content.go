package app

import (
	"encoding/json"
	"path/filepath"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// DiffContent is one ACP diff content item (tool-calls protocol):
// {"type":"diff","path":"...","oldText": "...", "newText":"..."}.
// OldText is nil (JSON null) for a newly created file.
type DiffContent struct {
	Type    string  `json:"type"`
	Path    string  `json:"path"`
	OldText *string `json:"oldText"`
	NewText string  `json:"newText"`
}

// ToolEventToDiffContent maps write/edit tool arguments to ACP diff content
// items (issue 0825 AC-1). ok is false for other tools or unusable args.
func ToolEventToDiffContent(toolName string, args json.RawMessage, cwd string) ([]DiffContent, bool) {
	switch toolName {
	case "write":
		var a struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if json.Unmarshal(args, &a) != nil || a.Path == "" {
			return nil, false
		}
		return []DiffContent{{
			Type: "diff", Path: absToolPath(a.Path, cwd), OldText: nil, NewText: a.Content,
		}}, true
	case "edit":
		var a struct {
			Path     string  `json:"path"`
			OldText  *string `json:"oldText"`
			NewText  *string `json:"newText"`
			OldSnake *string `json:"old_string"`
			NewSnake *string `json:"new_string"`
			Edits    []struct {
				OldText  string `json:"oldText"`
				NewText  string `json:"newText"`
				OldSnake string `json:"old_string"`
				NewSnake string `json:"new_string"`
			} `json:"edits"`
		}
		if json.Unmarshal(args, &a) != nil || a.Path == "" {
			return nil, false
		}
		abs := absToolPath(a.Path, cwd)
		var out []DiffContent
		old := firstStringPtr(a.OldText, a.OldSnake)
		nw := firstStringPtr(a.NewText, a.NewSnake)
		if old != nil || nw != nil {
			o := ""
			if old != nil {
				o = *old
			}
			n := ""
			if nw != nil {
				n = *nw
			}
			out = append(out, DiffContent{Type: "diff", Path: abs, OldText: &o, NewText: n})
		}
		for _, e := range a.Edits {
			o := e.OldText
			if o == "" {
				o = e.OldSnake
			}
			n := e.NewText
			if n == "" {
				n = e.NewSnake
			}
			oo := o
			out = append(out, DiffContent{Type: "diff", Path: abs, OldText: &oo, NewText: n})
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

func firstStringPtr(a, b *string) *string {
	if a != nil {
		return a
	}
	return b
}

func absToolPath(p, cwd string) string {
	if filepath.IsAbs(p) || cwd == "" {
		return p
	}
	return filepath.Join(cwd, p)
}

// publishDiffContent emits a tool_content envelope for write/edit tool starts
// so clients receive ACP diff content for the tool call (issue 0825).
func (s *Server) publishDiffContent(sessionID string, ev wfcore.AgentEvent) {
	ts, ok := ev.(wfcore.ToolStarted)
	if !ok || (ts.Name != "write" && ts.Name != "edit") {
		return
	}
	args := s.toolCallArgs(sessionID, string(ts.ID))
	if len(args) == 0 {
		return
	}
	cwd := s.reg.cwdForSession(sessionID)
	blocks, ok := ToolEventToDiffContent(ts.Name, args, cwd)
	if !ok || len(blocks) == 0 {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"schema": "wf.event.v1", "type": "tool_content", "generation": uint64(ts.Gen),
		"tool_id": string(ts.ID), "content": blocks,
	})
	if err != nil {
		return
	}
	s.hub.Publish(sessionID, "tool_content", uint64(ts.Gen), payload, false)
}

// toolCallArgs finds the recorded arguments of one tool call in the durable
// session log.
func (s *Server) toolCallArgs(sessionID, toolCallID string) json.RawMessage {
	drv, ok := s.reg.Driver(sessionID)
	if !ok || drv == nil {
		return nil
	}
	sess := controlSessionOf(drv)
	if sess == nil {
		return nil
	}
	entries := sess.Entries(wfdurable.RootConversationID)
	for i := len(entries) - 1; i >= 0; i-- {
		for j := len(entries[i].Model) - 1; j >= 0; j-- {
			if tc, ok := entries[i].Model[j].(message.ItemToolCall); ok && string(tc.ID) == toolCallID {
				return json.RawMessage(tc.Arguments)
			}
		}
	}
	return nil
}
