package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/crayonlu/wonderful/server/proto"
)

// Handler processes one non-response JSON-RPC message from a connected client.
type Handler func(c *Conn, msg proto.Message)

// Server serves authenticated C/S clients over a Listener.
type Server struct {
	l       *Listener
	handler Handler
	mu      sync.Mutex
	conns   map[*Conn]struct{}
	wg      sync.WaitGroup
	closed  bool
	connSeq atomic.Uint64
	// HandshakeTimeout bounds initialize token auth; default 5s when zero.
	HandshakeTimeout time.Duration
	// OnConnOpen / OnConnClose observe authenticated client lifetimes.
	OnConnOpen  func(*Conn)
	OnConnClose func(*Conn)
}

func NewServer(l *Listener, h Handler) *Server {
	return &Server{l: l, handler: h, conns: map[*Conn]struct{}{}}
}

// Serve accepts connections until ctx is cancelled or Close is called.
func (s *Server) Serve(ctx context.Context) {
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	for {
		nc, err := s.l.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(nc net.Conn) {
			defer s.wg.Done()
			s.handleRaw(ctx, nc)
		}(nc)
	}
}

// Wait blocks for all connection goroutines to exit after Close.
func (s *Server) Wait() { s.wg.Wait() }

func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	_ = s.l.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
}

func (s *Server) handleRaw(parent context.Context, nc net.Conn) {
	ctx, cancel := context.WithCancel(parent)
	c := &Conn{
		ID: s.connSeq.Add(1), conn: nc, r: proto.NewLengthReader(nc),
		w:   proto.NewSyncWriter(proto.NewLengthWriter(nc)),
		ctx: ctx, cancel: cancel, pending: map[string]chan *proto.Message{}, token: s.l.Token,
	}
	defer func() {
		cancel()
		c.r.Close()
		_ = nc.Close()
		s.mu.Lock()
		_, existed := s.conns[c]
		delete(s.conns, c)
		s.mu.Unlock()
		if existed && s.OnConnClose != nil {
			s.OnConnClose(c)
		}
	}()

	// 1. Peer UID check (same OS user only).
	if uid, err := PeerUID(nc); err == nil && uid != uint32(os.Getuid()) {
		return
	}

	// 2. First-frame initialize with token (default 5s timeout).
	hto := s.HandshakeTimeout
	if hto <= 0 {
		hto = 5 * time.Second
	}
	hctx, hcancel := context.WithTimeout(ctx, hto)
	raw, err := c.r.ReadFrame(hctx)
	hcancel()
	if err != nil {
		return
	}
	if !c.validAuth(raw) {
		// Echo a valid string/integer id so strict clients can parse the error;
		// without one, close without writing an id-less response.
		var hdr struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(raw, &hdr)
		if len(hdr.ID) > 0 {
			_ = c.w.WriteFrame(context.Background(), map[string]any{
				"jsonrpc": "2.0", "id": hdr.ID,
				"error": map[string]any{"code": -32001, "message": "unauthorized", "data": map[string]any{"code": "WF6302", "msg": "invalid or missing token"}},
			})
		}
		return
	}
	m, err := proto.ParseMessage(raw)
	if err != nil || m.IsNotification() {
		return
	}
	res := map[string]any{
		"protocolVersion": proto.ServerProtocolVer,
		"agentCapabilities": map[string]any{
			"loadSession":         true,
			"sessionCapabilities": map[string]any{"list": map[string]any{}, "resume": map[string]any{}, "close": map[string]any{}, "delete": map[string]any{}},
			"_meta": map[string]any{
				"com.wonderful/server": map[string]any{"multiClient": true, "roster": true, "eventSeq": true},
			},
		},
		"serverInfo": map[string]any{
			"pid": os.Getpid(), "serverProtocolVersion": proto.ServerProtocolVer,
			"binaryVersion": s.l.Info.BinaryVersion,
		},
	}
	// Mark this client as supporting subagents if it advertised clientCapabilities.subagents.
	var params struct {
		ClientCapabilities map[string]any `json:"clientCapabilities"`
	}
	_ = json.Unmarshal(m.Params, &params)
	c.subagents = params.ClientCapabilities != nil && params.ClientCapabilities["subagents"] != nil
	if err := c.Respond(m.ID, res, nil); err != nil {
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.conns[c] = struct{}{}
	s.mu.Unlock()
	if s.OnConnOpen != nil {
		s.OnConnOpen(c)
	}

	for {
		raw, err := c.r.ReadFrame(ctx)
		if err != nil {
			return
		}
		msg, err := proto.ParseMessage(raw)
		if err != nil {
			// Malformed frame envelope: if we can salvage an id, reply invalid request.
			continue
		}
		if msg.IsResponse {
			c.deliverResponse(msg)
			continue
		}
		if s.handler != nil {
			s.handler(c, msg)
		}
	}
}

func (c *Conn) validAuth(raw json.RawMessage) bool {
	var obj struct {
		Method string `json:"method"`
		Params struct {
			Meta map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj.Method != "initialize" {
		return false
	}
	tok, _ := obj.Params.Meta["com.wonderful/auth"].(string)
	return tok != "" && tok == c.tokenValue()
}

// Conn is one authenticated client connection (or a client-side connection to
// a server via Dial).
type Conn struct {
	ID     uint64
	conn   net.Conn
	r      *proto.LengthReader
	w      *proto.SyncWriter
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	pending map[string]chan *proto.Message
	reqSeq  int64

	subagents bool
	token     string
	onNotify  func(*Conn, proto.Message)
}

func (c *Conn) tokenValue() string { return c.token }

func (c *Conn) SubagentsSupported() bool { return c.subagents }

// Context returns the connection's lifetime context. Session work should use
// context.WithoutCancel(c.Context()) so a client disconnect never cancels turns.
func (c *Conn) Context() context.Context { return c.ctx }

func (c *Conn) Close() {
	c.cancel()
	c.r.Close()
	_ = c.conn.Close()
}

// WriteJSON writes one raw JSON value frame (serialized).
func (c *Conn) WriteJSON(ctx context.Context, v any) error { return c.w.WriteFrame(ctx, v) }

// Notify sends a JSON-RPC notification (no id, never replied to).
func (c *Conn) Notify(method string, params any) error {
	return c.w.WriteFrame(c.ctx, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// Respond writes a JSON-RPC response.
func (c *Conn) Respond(id json.RawMessage, result any, errObj *proto.Error) error {
	if len(id) == 0 {
		return nil // never respond to notifications
	}
	m := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id)}
	if errObj != nil {
		m["error"] = errObj
	} else {
		m["result"] = result
	}
	return c.w.WriteFrame(c.ctx, m)
}

// Request sends a server->client reverse request (e.g. session/request_permission)
// and waits for its matching response.
func (c *Conn) Request(ctx context.Context, method string, params any) (json.RawMessage, *proto.Error, error) {
	c.mu.Lock()
	c.reqSeq++
	idJSON, _ := json.Marshal(fmt.Sprintf("srv-%d", c.reqSeq))
	key := string(idJSON)
	ch := make(chan *proto.Message, 1)
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()
	req := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(idJSON), "method": method}
	if params != nil {
		req["params"] = params
	}
	if err := c.w.WriteFrame(c.ctx, req); err != nil {
		return nil, nil, err
	}
	select {
	case m := <-ch:
		return m.Result, m.Error, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, nil, c.ctx.Err()
	}
}

func (c *Conn) deliverResponse(m proto.Message) {
	key := string(m.ID)
	c.mu.Lock()
	ch, ok := c.pending[key]
	delete(c.pending, key)
	c.mu.Unlock()
	if ok {
		mc := m
		ch <- &mc
	}
}

// Dial connects to a wf.server.v1 socket and performs token initialize.
func Dial(ctx context.Context, socketPath, token string, clientCapabilities map[string]any) (*Conn, error) {
	d := net.Dialer{Timeout: 3 * time.Second}
	nc, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, err
	}
	// The connection outlives the dial call: callers commonly pass a
	// short-lived timeout context to Dial and cancel it on return. Only
	// Close() ends the connection's own context.
	cctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &Conn{
		conn: nc, r: proto.NewLengthReader(nc),
		w:   proto.NewSyncWriter(proto.NewLengthWriter(nc)),
		ctx: cctx, cancel: cancel, pending: map[string]chan *proto.Message{},
		token: token,
	}
	if err := c.doHandshake(ctx, clientCapabilities); err != nil {
		c.Close()
		return nil, err
	}
	go c.readClientLoop()
	return c, nil
}

func (c *Conn) doHandshake(ctx context.Context, caps map[string]any) error {
	if caps == nil {
		caps = map[string]any{}
	}
	params := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": caps,
		"_meta":              map[string]any{"com.wonderful/auth": c.token},
	}
	idJSON, _ := json.Marshal("init-1")
	err := c.w.WriteFrame(ctx, map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(idJSON), "method": "initialize", "params": params})
	if err != nil {
		return err
	}
	raw, err := c.r.ReadFrame(ctx)
	if err != nil {
		return err
	}
	m, err := proto.ParseMessage(raw)
	if err != nil {
		return fmt.Errorf("raw=%s: %w", string(raw), err)
	}
	if m.Error != nil {
		return errors.New(m.Error.Message)
	}
	if string(m.ID) != `"init-1"` {
		return errors.New("unexpected initialize response id")
	}
	return nil
}

func (c *Conn) readClientLoop() {
	for {
		raw, err := c.r.ReadFrame(c.ctx)
		if err != nil {
			c.Close()
			return
		}
		m, err := proto.ParseMessage(raw)
		if err != nil {
			continue
		}
		if m.IsResponse {
			c.deliverResponse(m)
			continue
		}
		c.mu.Lock()
		fn := c.onNotify
		c.mu.Unlock()
		if fn != nil {
			fn(c, m)
		}
	}
}

// OnNotification registers a handler for incoming notifications/requests from
// the remote end (used by client-mode Dial).
func (c *Conn) OnNotification(fn func(*Conn, proto.Message)) {
	c.mu.Lock()
	c.onNotify = fn
	c.mu.Unlock()
}

// Call sends a client->server request and awaits its response. Safe for
// concurrent use: ids and pending slots are allocated under one lock.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, *proto.Error, error) {
	c.mu.Lock()
	c.reqSeq++
	idJSON, _ := json.Marshal(fmt.Sprintf("c-%d", c.reqSeq))
	key := string(idJSON)
	ch := make(chan *proto.Message, 1)
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()
	req := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(idJSON), "method": method}
	if params != nil {
		req["params"] = params
	}
	if err := c.w.WriteFrame(c.ctx, req); err != nil {
		return nil, nil, err
	}
	select {
	case m := <-ch:
		return m.Result, m.Error, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, nil, c.ctx.Err()
	}
}

// CancelPending answers all pending reverse requests as cancelled on teardown.
func (c *Conn) CancelPending() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, ch := range c.pending {
		delete(c.pending, k)
		ch <- &proto.Message{Error: &proto.Error{Code: proto.CodeInternalError, Message: "connection closed"}}
	}
}
