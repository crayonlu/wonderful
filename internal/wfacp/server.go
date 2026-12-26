package wfacp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// JSON-RPC 2.0 error codes.
const (
	CodeParse    = -32700
	CodeInvalid  = -32600
	CodeMethod   = -32601
	CodeParams   = -32602
	CodeInternal = -32603
)

// Prompter runs one prompt on a session, emitting AgentEvents. It returns the
// exit kind and an error (an error surfaces as a -32603 response).
type Prompter func(ctx context.Context, sessionID string, text string, emit func(wfcore.AgentEvent)) (wfcore.ExitKind, error)

// SessionUpdater is what a prompt emits: either a session/update notification
// or (on the SDK surface) a typed message. ACP uses MapEvent.

type sessionState struct {
	// Prompts run in arrival order: the reader loop issues a ticket before
	// spawning the goroutine, and each goroutine serves only when its ticket is
	// current. A plain mutex let a later prompt win the race (ACP requires
	// per-session prompts to be serialized in the order they arrive).
	mu      sync.Mutex
	cond    *sync.Cond
	issued  int64
	serving int64

	mu2    sync.Mutex // guards gen/cancelFn
	gen    int64
	cancel context.CancelFunc
	closed bool
}

func newSessionState() *sessionState {
	st := &sessionState{}
	st.cond = sync.NewCond(&st.mu)
	return st
}

// ticket claims the next position in this session's prompt order.
func (s *sessionState) ticket() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.issued
	s.issued++
	return t
}

// wait blocks until this ticket is being served.
func (s *sessionState) wait(t int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.serving != t {
		s.cond.Wait()
	}
}

// done releases the next ticket.
func (s *sessionState) done() {
	s.mu.Lock()
	s.serving++
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *sessionState) nextGen() int64 {
	s.mu2.Lock()
	defer s.mu2.Unlock()
	s.gen++
	return s.gen
}

func (s *sessionState) isCurrent(g int64) bool {
	s.mu2.Lock()
	defer s.mu2.Unlock()
	return s.gen == g && !s.closed
}

func (s *sessionState) setCancel(cancel context.CancelFunc) {
	s.mu2.Lock()
	s.cancel = cancel
	s.mu2.Unlock()
}

func (s *sessionState) doCancel() {
	s.mu2.Lock()
	s.gen++
	cancel := s.cancel
	s.mu2.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Server is an ACP v1 stdio server. Prompts run in goroutines so a cancel
// notification is handled while a prompt is running; per-session mutexes
// serialize prompts on the same session.
type Server struct {
	prompter Prompter
	out      io.Writer
	mu       sync.Mutex // serializes writes to out
	enc      *json.Encoder

	sessions    map[string]*sessionState
	nextSession atomic.Int64

	// approvals maps a pending approval ticket to the resolver that delivers
	// the client's session/approval_resolve answer (BF-0501-FRONTEND).
	apMu      sync.Mutex
	approvals map[uint64]func(bool)
}

// RequestApproval asks the client to approve one action: it writes a
// session/approval notification and keeps resolve until session/approval_resolve
// answers the ticket. Safe to call from the prompt goroutine.
func (s *Server) RequestApproval(sessionID string, ticket uint64, kind, target string, resolve func(bool)) {
	s.apMu.Lock()
	if s.approvals == nil {
		s.approvals = map[uint64]func(bool){}
	}
	s.approvals[ticket] = resolve
	s.apMu.Unlock()
	s.writeLine(map[string]any{
		"jsonrpc": "2.0", "method": "session/approval",
		"params": map[string]any{"sessionId": sessionID, "ticket": ticket, "kind": kind, "target": target},
	})
}

// ResolveApproval delivers a client's answer for ticket. It reports whether
// the ticket was still open.
func (s *Server) ResolveApproval(ticket uint64, allow bool) bool {
	s.apMu.Lock()
	f, ok := s.approvals[ticket]
	if ok {
		delete(s.approvals, ticket)
	}
	s.apMu.Unlock()
	if !ok {
		return false
	}
	f(allow)
	return true
}

// New builds a server with the given prompter.
func New(p Prompter) *Server {
	return &Server{prompter: p, sessions: map[string]*sessionState{}}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// SupportedMethods lists the ACP methods this server implements.
func SupportedMethods() []string {
	return []string{"session/new", "session/prompt", "session/cancel", "session/close", "session/approval_resolve"}
}

// Serve reads JSON-RPC lines until EOF.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out = out
	s.enc = json.NewEncoder(out)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var wg sync.WaitGroup
	defer wg.Wait()

	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			s.replyError(nil, CodeParse, "parse error")
			continue
		}
		isNotification := len(req.ID) == 0 || string(req.ID) == "null"
		switch req.Method {
		case "session/cancel":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(req.Params, &p)
			s.mu.Lock()
			st := s.sessions[p.SessionID]
			s.mu.Unlock()
			if st != nil {
				st.doCancel()
			}
			continue
		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(req.Params, &p)
			s.mu.Lock()
			st := s.sessions[p.SessionID]
			s.mu.Unlock()
			ticket := int64(0)
			if st != nil {
				ticket = st.ticket()
			}
			wg.Add(1)
			go func(st *sessionState, ticket int64) {
				defer wg.Done()
				s.handlePrompt(ctx, req, st, ticket)
			}(st, ticket)
		default:
			res, code, msg := s.handleSync(req)
			if isNotification {
				continue
			}
			if code != 0 {
				s.replyError(req.ID, code, msg)
			} else {
				s.replyResult(req.ID, res)
			}
		}
	}
	wg.Wait()
	return sc.Err()
}

// ServeSync handles one request without reading a stream (tests / SDK reuse).
func (s *Server) ServeSync(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, int, string) {
	return s.handleSync(rpcRequest{Method: method, Params: params})
}

func (s *Server) handleSync(req rpcRequest) (json.RawMessage, int, string) {
	switch req.Method {
	case "initialize":
		return rawJSON(map[string]any{
			"protocolVersion": ProtocolVersion,
			"agentCapabilities": map[string]any{
				"promptCapabilities": map[string]any{"text": true},
				"loadSession":        false,
				"mcpCapabilities":    map[string]any{},
			},
			"authMethods": []any{},
			"x_wf": map[string]any{
				"sessionMethods": SupportedMethods(),
			},
		}), 0, ""
	case "session/new":
		s.mu.Lock()
		id := fmt.Sprintf("sess-%d", s.nextSession.Add(1))
		s.sessions[id] = newSessionState()
		s.mu.Unlock()
		return rawJSON(map[string]any{"sessionId": id}), 0, ""
	case "session/close":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.mu.Lock()
		st, ok := s.sessions[p.SessionID]
		delete(s.sessions, p.SessionID)
		s.mu.Unlock()
		if !ok {
			return nil, CodeParams, "unknown sessionId"
		}
		st.doCancel()
		st.mu2.Lock()
		st.closed = true
		st.mu2.Unlock()
		return rawJSON(map[string]any{}), 0, ""
	case "session/approval_resolve":
		var p struct {
			Ticket uint64 `json:"ticket"`
			Allow  bool   `json:"allow"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if !s.ResolveApproval(p.Ticket, p.Allow) {
			return nil, CodeParams, "unknown or already resolved approval ticket"
		}
		return rawJSON(map[string]any{"ok": true}), 0, ""
	case "session/prompt":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.mu.Lock()
		st := s.sessions[p.SessionID]
		s.mu.Unlock()
		ticket := int64(0)
		if st != nil {
			ticket = st.ticket()
		}
		return s.runPrompt(context.Background(), req.Params, st, ticket)
	default:
		return nil, CodeMethod, "method not found: " + req.Method
	}
}

func (s *Server) handlePrompt(ctx context.Context, req rpcRequest, st *sessionState, ticket int64) {
	res, code, msg := s.runPrompt(ctx, req.Params, st, ticket)
	if code != 0 {
		s.replyError(req.ID, code, msg)
		return
	}
	s.replyResult(req.ID, res)
}

func (s *Server) runPrompt(ctx context.Context, params json.RawMessage, st *sessionState, ticket int64) (json.RawMessage, int, string) {
	var p struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, CodeParams, "invalid session/prompt params"
	}
	if st == nil {
		return nil, CodeInternal, "unknown sessionId: " + p.SessionID
	}
	if s.prompter == nil {
		return nil, CodeInternal, "no prompter configured"
	}

	text := ""
	for _, part := range p.Prompt {
		text += part.Text
	}

	// Serve prompts on the same session in arrival order.
	st.wait(ticket)
	defer st.done()
	g := st.nextGen()
	runCtx, cancel := context.WithCancel(ctx)
	st.setCancel(cancel)
	defer cancel()

	writeMu := &sync.Mutex{}
	emit := func(ev wfcore.AgentEvent) {
		upd, ok := MapEvent(ev)
		if !ok {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		// Re-check under the write lock so a concurrent cancel cannot race a
		// notification onto the wire.
		if !st.isCurrent(g) {
			return
		}
		s.notifySessionUpdate(p.SessionID, upd)
	}
	stop, err := s.prompter(runCtx, p.SessionID, text, emit)
	if err != nil && !errors.Is(err, context.Canceled) {
		return nil, CodeInternal, err.Error()
	}
	if runCtx.Err() != nil || st.cancelledGen(g) {
		return rawJSON(map[string]any{"stopReason": "cancelled"}), 0, ""
	}
	return rawJSON(map[string]any{"stopReason": MapStopReason(stop)}), 0, ""
}

func (s *sessionState) cancelledGen(g int64) bool {
	s.mu2.Lock()
	defer s.mu2.Unlock()
	return s.gen != g
}

func (s *Server) writeLine(v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.enc.Encode(v)
}

func (s *Server) replyResult(id json.RawMessage, res json.RawMessage) {
	s.writeLine(map[string]any{"jsonrpc": "2.0", "id": id, "result": res})
}

func (s *Server) replyError(id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	s.writeLine(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{Code: code, Message: msg}})
}

func (s *Server) notifySessionUpdate(sessionID string, upd SessionUpdate) {
	s.writeLine(map[string]any{
		"jsonrpc": "2.0", "method": "session/update",
		"params": map[string]any{"sessionId": sessionID, "update": upd},
	})
}
