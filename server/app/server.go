package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/server/hub"
	"github.com/crayonlu/wonderful/server/interactions"
	"github.com/crayonlu/wonderful/server/proto"
	"github.com/crayonlu/wonderful/server/roster"
	"github.com/crayonlu/wonderful/server/store"
	"github.com/crayonlu/wonderful/server/transport"
)

// Options configures the C/S application server.
type Options struct {
	SessionDir         string
	ConfigPath         string
	DefaultModel       string
	BinaryVersion      string
	Store              *store.Store
	InteractionTimeout time.Duration
	IdleTimeout        time.Duration
	DrainTimeout       time.Duration
	AutoExitWhenIdle   bool
	Capabilities       wfcore.CapabilityMask
}

type protoErrorAlias struct {
	code int
	wf   string
	msg  string
}

type clientAttachment struct {
	conn    *transport.Conn
	sub     *hub.Subscription
	cancel  context.CancelFunc
	started bool
}

// Server is the C/S application orchestrator behind a transport listener.
type Server struct {
	opts         Options
	hub          *hub.EventHub
	reg          *SessionRegistry
	roster       *roster.Tracker
	interactions *interactions.Registry

	permMu      sync.Mutex
	permBridges map[string]*wfrun.ACPPermissionBridge
	intSeq      atomic.Int64
	waitMu      sync.Mutex
	waiters     map[string]chan interactionResult

	subMu     sync.Mutex
	subagents map[string]*SubagentBinding
	subOrder  map[string][]string

	mu               sync.Mutex
	rosterClockMu    sync.Mutex
	rosterLastSig    map[string]string
	rosterLastChange map[string]int64
	clients          map[uint64]*transport.Conn
	att              map[string]map[uint64]*clientAttachment
	rosterSubs       map[uint64]*transport.Conn
	lastActive       time.Time
	draining         atomic.Bool
	activePumps      atomic.Int32
	// OnShutdown is called after a drain completes (server process exits).
	OnShutdown func()
	// ShutdownDone is closed once drain finishes and OnShutdown is about to run.
	ShutdownDone chan struct{}
	shutOnce     sync.Once
}

func New(opts Options) (*Server, error) {
	if opts.SessionDir == "" {
		return nil, RPCError(-32603, "WF7003", "server.init", "SessionDir is required")
	}
	if opts.InteractionTimeout <= 0 {
		opts.InteractionTimeout = 10 * time.Minute
	}
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = 30 * time.Second
	}
	if opts.BinaryVersion == "" {
		opts.BinaryVersion = "0.1.0"
	}
	cfgPath := resolveConfigPath(opts.ConfigPath)
	if strings.TrimSpace(opts.DefaultModel) == "" {
		opts.DefaultModel = defaultModelFromConfig(cfgPath)
	}
	r := interactions.NewRegistry()
	s := &Server{
		opts: opts, hub: hub.NewEventHub(10000, 2048),
		permBridges: map[string]*wfrun.ACPPermissionBridge{},
		waiters:     map[string]chan interactionResult{},
		subagents:   map[string]*SubagentBinding{}, subOrder: map[string][]string{},
		clients: map[uint64]*transport.Conn{}, att: map[string]map[uint64]*clientAttachment{},
		rosterSubs: map[uint64]*transport.Conn{}, lastActive: time.Now(),
		interactions: r, ShutdownDone: make(chan struct{}),
	}
	s.reg = newSessionRegistry(opts, opts.SessionDir, cfgPath, func() { s.recomputeRoster() })
	s.reg.seams = func(sessionID string) wfrun.SessionSeams { return s.seamsForSession(sessionID) }
	s.roster = roster.NewTracker()
	s.roster.OnChanged = func(ch roster.RosterChanged) {
		s.broadcastRoster(ch)
	}
	r.OnClose = func(ev interactions.ClosedEvent) {
		s.notifyAllAttached(ev.SessionID, "_com.wonderful/interaction/resolved", ev)
	}
	return s, nil
}

func (s *Server) Roster() []roster.RosterEntry { return s.roster.Snapshot() }
func (s *Server) Registry() *SessionRegistry   { return s.reg }
func (s *Server) Hub() *hub.EventHub           { return s.hub }

// HandleConnOpen registers a newly authenticated transport connection.
func (s *Server) HandleConnOpen(c *transport.Conn) {
	s.mu.Lock()
	s.clients[c.ID] = c
	s.lastActive = time.Now()
	s.mu.Unlock()
}

// ClientCount returns how many authenticated clients are connected right now.
func (s *Server) ClientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

// ActivePumpCount returns how many live client event pump goroutines are running.
func (s *Server) ActivePumpCount() int { return int(s.activePumps.Load()) }

// HandleConnClose removes client subscriptions without cancelling its session
// turns (client disconnect never kills background work).
func (s *Server) HandleConnClose(c *transport.Conn) {
	s.mu.Lock()
	delete(s.clients, c.ID)
	delete(s.rosterSubs, c.ID)
	var toStop []*clientAttachment
	for sid, byClient := range s.att {
		if ca, ok := byClient[c.ID]; ok {
			delete(byClient, c.ID)
			toStop = append(toStop, ca)
			if len(byClient) == 0 {
				delete(s.att, sid)
			}
		}
	}
	s.mu.Unlock()
	for _, ca := range toStop {
		if ca.cancel != nil {
			ca.cancel()
		}
		ca.sub.Unsubscribe()
	}
}

// Handle dispatches an authenticated JSON-RPC message from one client.
func (s *Server) Handle(c *transport.Conn, m proto.Message) {
	if m.IsNotification() {
		if m.Method == "session/cancel" {
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			_ = s.CancelSession(p.SessionID)
		}
		return // notifications never receive responses
	}
	if s.draining.Load() && m.Method == "session/prompt" {
		_ = c.Respond(m.ID, nil, RPCError(-32000, "WF8103", m.Method, "server_draining: server is upgrading"))
		return
	}
	switch m.Method {
	case "session/prompt":
		go s.handlePrompt(c, m)
	default:
		res, errObj := s.dispatch(c, m)
		_ = c.Respond(m.ID, res, errObj)
	}
}

func (s *Server) dispatch(c *transport.Conn, m proto.Message) (any, *proto.Error) {
	switch m.Method {
	case "_com.wonderful/session/image":
		return s.rpcSessionImage(m.Params)
	case "session/new":
		return s.rpcSessionNew(c, m.Params)
	case "session/load":
		return s.rpcSessionLoad(c, m.Params, true)
	case "session/resume":
		return s.rpcSessionLoad(c, m.Params, false)
	case "session/close":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.SessionID == "" {
			return nil, RPCError(-32602, "WF8102", m.Method, "sessionId is required")
		}
		if s.isSubagentID(p.SessionID) {
			return nil, RPCError(proto.CodeMethodNotFound, "WF8101", m.Method, "subagent sessions cannot be closed via session/close")
		}
		_ = s.reg.Close(context.Background(), p.SessionID)
		s.recomputeRoster()
		return map[string]any{}, nil
	case "session/delete":
		var p struct {
			SessionID string `json:"sessionId"`
			Confirm   bool   `json:"confirm"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if s.isSubagentID(p.SessionID) {
			return nil, RPCError(proto.CodeMethodNotFound, "WF8101", m.Method, "subagent sessions cannot be deleted via session/delete")
		}
		err := s.reg.Delete(context.Background(), p.SessionID, p.Confirm, func(id string) bool {
			act := s.sessionActivity(id)
			return act == roster.ActWorking || act == roster.ActNeedsInput
		})
		if err != nil {
			return nil, asRPCError(err)
		}
		s.recomputeRoster()
		return map[string]any{}, nil
	case "session/set_title":
		var p struct {
			SessionID string `json:"sessionId"`
			Title     string `json:"title"`
		}
		_ = json.Unmarshal(m.Params, &p)
		s.reg.SetTitle(p.SessionID, p.Title)
		if s.opts.Store != nil {
			s.storeTouch([]string{p.SessionID})
			_ = s.opts.Store.SetTitleOverride(p.SessionID, p.Title)
		}
		s.recomputeRoster()
		return map[string]any{}, nil
	case "session/list":
		return s.sessionListResult(), nil
	case "_com.wonderful/roster/list":
		return map[string]any{"entries": s.roster.Snapshot()}, nil
	case "_com.wonderful/roster/subscribe":
		s.mu.Lock()
		s.rosterSubs[c.ID] = c
		s.mu.Unlock()
		s.sendOpenInteractions(c, "")
		s.backfillAllSubagents(c)
		return map[string]any{"entries": s.roster.Snapshot()}, nil
	case "_com.wonderful/session/since_seq":
		var p struct {
			SessionID string `json:"sessionId"`
			SinceSeq  uint64 `json:"sinceSeq"`
		}
		_ = json.Unmarshal(m.Params, &p)
		evs, complete := s.hub.SinceSeq(p.SessionID, p.SinceSeq)
		out := []map[string]any{}
		for _, e := range evs {
			if upd := sessionUpdateFromEnvelope(e); upd != nil {
				s.enrichProjectedSessionUpdate(c.Context(), p.SessionID, upd, false)
				out = append(out, upd)
			}
		}
		return map[string]any{"updates": out, "requiresReload": !complete, "lastSeq": s.hub.LastSeq(p.SessionID)}, nil
	case "_com.wonderful/session/steer", "_com.wonderful/session/follow_up":
		return s.rpcSteer(m.Method, m.Params)
	case "_com.wonderful/session/fork":
		return s.rpcSessionFork(c, m.Params)
	case "_com.wonderful/interaction/resolve":
		return s.rpcResolveInteraction(m.Params)
	case "_com.wonderful/op/call":
		return s.handleOpCall(c, m.Params)
	case "_com.wonderful/rewind/list", "_com.wonderful/rewind/preview",
		"_com.wonderful/rewind/to", "_com.wonderful/rewind/undo":
		return s.rpcRewind(m.Method, m.Params)
	case "_com.wonderful/workspace/pin", "_com.wonderful/workspace/title", "_com.wonderful/workspace/grouping",
		"_com.wonderful/workspace/archive",
		"_com.wonderful/dashboard/pin": // legacy alias kept for older clients (0844)
		return s.handleWorkspaceOp(m.Method, m.Params)
	case "_com.wonderful/server/info":
		return s.serverInfo(), nil
	case "_com.wonderful/server/drain":
		go s.StartDrain(context.Background(), s.opts.DrainTimeout)
		return map[string]any{"ok": true, "draining": true}, nil
	case "_com.wonderful/server/relaunch":
		var p struct {
			ToVersion string `json:"toVersion"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if err := s.Relaunch(p.ToVersion); err != nil {
			return nil, asRPCError(err)
		}
		return map[string]any{"ok": true, "draining": true}, nil
	case "session/cancel":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.SessionID == "" {
			return nil, RPCError(-32602, "WF8102", m.Method, "sessionId is required")
		}
		if err := s.CancelSession(p.SessionID); err != nil {
			return nil, asRPCError(err)
		}
		return map[string]any{}, nil
	}
	return nil, &proto.Error{Code: proto.CodeMethodNotFound, Message: "method not found: " + m.Method}
}

func (s *Server) attachedClients(sessionID string) []*transport.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []*transport.Conn{}
	for _, a := range s.att[sessionID] {
		out = append(out, a.conn)
	}
	return out
}

func (s *Server) notifyAllAttached(sessionID, method string, params any) {
	s.mu.Lock()
	conns := make([]*transport.Conn, 0, len(s.att[sessionID]))
	for _, a := range s.att[sessionID] {
		conns = append(conns, a.conn)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Notify(method, params)
	}
}

func (s *Server) broadcastRoster(ch roster.RosterChanged) {
	s.mu.Lock()
	conns := make([]*transport.Conn, 0, len(s.rosterSubs))
	for _, c := range s.rosterSubs {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	payload := map[string]any{"upserted": ch.Upserted, "removed": ch.Removed}
	for _, c := range conns {
		_ = c.Notify("_com.wonderful/roster/changed", payload)
	}
}

func (s *Server) sendOpenInteractions(c *transport.Conn, sessionID string) {
	for _, in := range s.interactions.OpenForSession(sessionID) {
		_ = c.Notify("_com.wonderful/interaction/requested", map[string]any{
			"sessionId": in.SessionID, "interaction": in,
		})
		if in.Kind != "plan" {
			continue
		}
		var p struct {
			PlanFile string `json:"planFile"`
			PlanText string `json:"planText"`
			Source   string `json:"source"`
		}
		_ = json.Unmarshal(in.Payload, &p)
		_ = c.Notify("_com.wonderful/session/plan_review", map[string]any{
			"sessionId": in.SessionID, "interactionId": in.ID,
			"planFile": p.PlanFile, "planText": p.PlanText, "source": p.Source,
		})
	}
}

func (s *Server) storeTouch(ids []string) {
	if s.opts.Store == nil || len(ids) == 0 {
		return
	}
	_, _ = s.opts.Store.RecordActivity(ids, time.Now().UnixMilli())
}

func asRPCError(err error) *proto.Error {
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe
	}
	return RPCError(-32603, "WF9001", "server", err.Error())
}
