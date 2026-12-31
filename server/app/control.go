package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/transport"
)

// handleOpCall bridges _com.wonderful/op/call to core.control's Dispatch with
// a per-session ControlCtx (issue 0817). Slash strings never go to the model.
func (s *Server) handleOpCall(c *transport.Conn, raw json.RawMessage) (any, *proto.Error) {
	var p struct {
		SessionID string          `json:"sessionId"`
		Op        string          `json:"op"`
		Args      json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Op == "" {
		return nil, RPCError(-32602, "WF8102", "_com.wonderful/op/call", "op is required")
	}
	if p.Args == nil {
		p.Args = json.RawMessage(`{}`)
	}
	cfgPath := resolveConfigPath(s.opts.ConfigPath)
	cx := &wfcontrol.ControlCtx{
		Surface:    wfcontrol.SurfaceSDK,
		ConfigPath: cfgPath,
		Caps:       s.defaultControlCaps(),
		Conv:       wfdurable.RootConversationID,
	}
	// 0846: model.list must expose the real config/env catalogue plus the
	// session's current model; never leave cx.Models unset.
	cx.Models = func() []string {
		sessionModel := ""
		if st, err := wfcontrol.StoredStateIfSession(cx); err == nil {
			sessionModel = st.Model
		}
		path := cx.ConfigPath
		if path == "" {
			path = cfgPath
		}
		return wfprovider.AvailableModels(path, s.opts.DefaultModel, sessionModel, os.Getenv)
	}
	var sessToClose *wfdurable.Session
	if p.SessionID != "" {
		if drv, ok := s.reg.Driver(p.SessionID); ok {
			drv.BindControlSeams(cx)
		} else {
			// Open detached durable session for read-only ops like session.get.
			mgr, err := wfdurable.OpenManager(s.reg.sessionDir)
			if err == nil {
				if ds, err := mgr.OpenDetached(p.SessionID); err == nil {
					cx.Session = ds
					cx.Conv = wfdurable.RootConversationID
					sessToClose = ds
				}
				_ = mgr // mgr kept alive for call duration via closure below
			}
		}
	}
	ctx := context.WithoutCancel(context.Background())
	out, err := wfcontrol.Dispatch(ctx, p.Op, p.Args, cx)
	if sessToClose != nil {
		_ = sessToClose.Close()
	}
	if err != nil {
		return nil, controlErrorToRPC(err)
	}
	s.syncRosterAfterOp(p.SessionID, p.Op, p.Args)
	return map[string]any{"ok": true, "result": out}, nil
}

// syncRosterAfterOp keeps the live roster in step with mutating control ops so
// other attached clients see model/title changes without waiting for a later
// unrelated recompute.
func (s *Server) syncRosterAfterOp(sessionID, op string, args json.RawMessage) {
	if sessionID == "" {
		return
	}
	switch op {
	case "model.set":
		var a struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(args, &a)
		if a.Model != "" {
			s.reg.SetModel(sessionID, a.Model)
		}
		s.recomputeRoster()
	case "session.rename":
		var a struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(args, &a)
		if a.Title != "" {
			s.reg.SetTitle(sessionID, a.Title)
			if s.opts.Store != nil {
				_ = s.opts.Store.SetTitleOverride(sessionID, a.Title)
			}
		}
		s.recomputeRoster()
	}
}

func (s *Server) defaultControlCaps() wfcore.CapabilityMask {
	caps := wfcore.CapFSWrite | wfcore.CapProcSpawn | wfcore.CapNetEgress
	if s.opts.Capabilities != 0 {
		// Explicit configured mask narrows the default set (never grants secrets
		// implicitly unless explicitly listed).
		caps = s.opts.Capabilities
	}
	return caps
}

func controlErrorToRPC(err error) *proto.Error {
	code := string(wfcore.CodeOf(err))
	if code == "" {
		code = "WF8103"
	}
	return &proto.Error{Code: proto.CodeServerBase, Message: err.Error(),
		Data: proto.ErrorData{Code: code, Op: "op/call", Msg: err.Error()}}
}

// SlashToOp deterministically maps TUI slash input to a core.control op call.
// ok=false means the input is NOT a slash command and may be sent as a prompt.
// Slash text is NEVER sent to the model verbatim (0817 / 0829 contract).
func SlashToOp(line string) (op string, args json.RawMessage, ok bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "/") {
		return "", nil, false
	}
	parts := strings.Fields(trimmed[1:])
	if len(parts) == 0 {
		return "", nil, false
	}
	switch parts[0] {
	case "compact":
		a := map[string]any{}
		if len(parts) > 1 {
			a["hint"] = strings.Join(parts[1:], " ")
		}
		b, _ := json.Marshal(a)
		return "context.compact", b, true
	case "status", "context":
		return "context.status", json.RawMessage(`{}`), true
	case "rename", "title":
		b, _ := json.Marshal(map[string]any{"title": strings.Join(parts[1:], " ")})
		return "session.rename", b, true
	case "model":
		if len(parts) > 1 {
			b, _ := json.Marshal(map[string]any{"model": parts[1]})
			return "model.set", b, true
		}
		return "model.list", json.RawMessage(`{}`), true
	case "mcp":
		return "mcp.list", json.RawMessage(`{}`), true
	case "hooks":
		return "hooks.list", json.RawMessage(`{}`), true
	case "doctor":
		return "doctor.run", json.RawMessage(`{}`), true
	case "usage":
		return "usage.get", json.RawMessage(`{}`), true
	case "skills":
		return "skill.list", json.RawMessage(`{}`), true
	case "help", "ops":
		return "op.list", json.RawMessage(`{}`), true
	}
	// Unknown slash command is still never forwarded to the model: route it to
	// a rejected control op so the caller gets an explicit WF8101 error.
	return parts[0], json.RawMessage(`{}`), true
}
