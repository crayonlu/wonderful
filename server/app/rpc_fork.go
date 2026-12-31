package app

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/roster"
	"github.com/crayonlu/wonderful/server/transport"
)

func (s *Server) rpcSessionFork(c *transport.Conn, raw json.RawMessage) (any, *proto.Error) {
	const method = "_com.wonderful/session/fork"
	var p struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(raw, &p)
	if p.SessionID == "" {
		return nil, RPCError(-32602, "WF8102", method, "sessionId is required")
	}
	if s.isSubagentID(p.SessionID) {
		return nil, RPCError(proto.CodeMethodNotFound, "WF8101", method, "subagent sessions cannot be forked")
	}
	s.recomputeRoster()
	if act := s.sessionActivity(p.SessionID); act == roster.ActWorking || act == roster.ActNeedsInput {
		return nil, RPCError(-32000, "WF7105", method, "cannot fork a working or needs_input session")
	}
	id, err := s.reg.Fork(context.WithoutCancel(c.Context()), p.SessionID)
	if err != nil {
		return nil, asRPCError(err)
	}
	s.storeTouch([]string{p.SessionID, id})
	s.attachClient(c, id, false)
	s.recomputeRoster()
	return map[string]any{"sessionId": id}, nil
}
