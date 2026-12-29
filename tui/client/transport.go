package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"sync"
	"time"
)

type wireMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

type outbound struct {
	connID uint64
	frame  []byte
}

type callResult struct {
	result json.RawMessage
	rpcErr *Error
	err    error
}

// errConnMoved is internal: the awaited connection changed before the request
// was registered; Call retries on the new connection.
var errConnMoved = errors.New("tui client: connection changed")

// Transport is the wf.server.v1 protocol client (issue 0819).
type Transport struct {
	cfg Config

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	inCh     chan Inbound
	statusCh chan StatusEvent

	mu          sync.Mutex
	conn        net.Conn
	connID      uint64
	generation  uint64
	ready       bool
	closed      bool
	pending     map[string]chan callResult
	nextID      int64
	outCh       chan outbound
	stopCh      chan struct{}
	connChanged chan struct{} // closed & replaced on every state change
	lastSeq     map[string]uint64
	tracked     map[string]bool
	lagged      uint64
	serverInfo  ServerInfo

	writeQueue int
	closeOnce  sync.Once
}

// New starts a Transport and its background connect/reconnect loop.
func New(cfg Config) *Transport {
	if cfg.InboundBuffer <= 0 {
		cfg.InboundBuffer = 256
	}
	if cfg.WriteQueue <= 0 {
		cfg.WriteQueue = 256
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &Transport{
		cfg: cfg, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		inCh:        make(chan Inbound, cfg.InboundBuffer),
		statusCh:    make(chan StatusEvent, 32),
		pending:     map[string]chan callResult{},
		lastSeq:     map[string]uint64{},
		tracked:     map[string]bool{},
		connChanged: make(chan struct{}),
		writeQueue:  cfg.WriteQueue,
	}
	go t.run()
	return t
}

// Inbound returns the channel of server notifications / requests.
func (t *Transport) Inbound() <-chan Inbound { return t.inCh }

// Status returns the connection state transition channel.
func (t *Transport) Status() <-chan StatusEvent { return t.statusCh }

// Generation returns the current connection generation (increments per
// successful connect).
func (t *Transport) Generation() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// Lagged returns how many inbound notifications were dropped because the
// bounded queue was full.
func (t *Transport) Lagged() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lagged
}

// ServerInfo returns the initialize result recorded at handshake.
func (t *Transport) ServerInfo() ServerInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.serverInfo
}

// TrackSession remembers a session for resume/since_seq recovery after a
// reconnect. lastSeq is tracked automatically from session/update _meta.
func (t *Transport) TrackSession(sessionID string) {
	t.mu.Lock()
	t.tracked[sessionID] = true
	t.mu.Unlock()
}

// UntrackSession stops re-subscribing a closed session after reconnect.
func (t *Transport) UntrackSession(sessionID string) {
	t.mu.Lock()
	delete(t.tracked, sessionID)
	t.mu.Unlock()
}

// LastSeq returns the highest seq seen for a session.
func (t *Transport) LastSeq(sessionID string) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastSeq[sessionID]
}

// WaitReady blocks until the connection is ready and returns its generation.
func (t *Transport) WaitReady(ctx context.Context) (uint64, error) {
	for {
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return 0, ErrClosed
		}
		if t.ready {
			g := t.generation
			t.mu.Unlock()
			return g, nil
		}
		ch := t.connChanged
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-t.done:
			return 0, ErrClosed
		case <-ch:
		}
	}
}

// Close tears down the transport: pending calls fail with ErrClosed and the
// Inbound channel is closed.
func (t *Transport) Close() error {
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.ready = false
		conn := t.conn
		t.conn = nil
		pend := t.pending
		t.pending = map[string]chan callResult{}
		stop := t.stopCh
		if stop != nil {
			close(stop)
			t.stopCh = nil
		}
		close(t.inCh)
		t.broadcastLocked()
		t.mu.Unlock()

		t.cancel()
		close(t.done)
		if conn != nil {
			_ = conn.Close()
		}
		for _, ch := range pend {
			select {
			case ch <- callResult{err: ErrClosed}:
			default:
			}
		}
		t.publishStatus(StatusEvent{State: ConnClosed, Generation: t.Generation()})
	})
	return nil
}

// Called must hold t.mu.
func (t *Transport) broadcastLocked() {
	close(t.connChanged)
	t.connChanged = make(chan struct{})
}

func (t *Transport) publishStatus(ev StatusEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed && ev.State != ConnClosed {
		return
	}
	select {
	case t.statusCh <- ev:
	default:
		// Keep the newest transitions: drop the oldest queued event.
		select {
		case <-t.statusCh:
		default:
		}
		select {
		case t.statusCh <- ev:
		default:
		}
	}
}

// ---------------------------------------------------------------------------
// outbound API
// ---------------------------------------------------------------------------

func (t *Transport) waitConn(ctx context.Context) (uint64, chan outbound, error) {
	for {
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return 0, nil, ErrClosed
		}
		if t.conn != nil && t.outCh != nil {
			gen, out := t.connID, t.outCh
			t.mu.Unlock()
			return gen, out, nil
		}
		ch := t.connChanged
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-t.done:
			return 0, nil, ErrClosed
		case <-ch:
		}
	}
}

// Call sends a request and decodes the result into result when non-nil.
func (t *Transport) Call(ctx context.Context, method string, params any, result any) error {
	for {
		gen, out, err := t.waitConn(ctx)
		if err != nil {
			return err
		}
		err = t.callOnConn(ctx, gen, out, method, params, result)
		if errors.Is(err, errConnMoved) {
			continue
		}
		return err
	}
}

// callOnConn is also used by the resume path before Ready is published.
func (t *Transport) callOnConn(ctx context.Context, gen uint64, out chan outbound, method string, params any, result any) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return ErrClosed
	}
	if t.connID != gen || t.conn == nil || t.outCh != out {
		t.mu.Unlock()
		return errConnMoved
	}
	t.nextID++
	idJSON, _ := json.Marshal(t.nextID)
	key := string(idJSON)
	ch := make(chan callResult, 1)
	t.pending[key] = ch
	t.mu.Unlock()

	frame, err := buildRequestFrame(idJSON, method, params)
	if err != nil {
		t.dropPending(key)
		return err
	}
	select {
	case out <- outbound{connID: gen, frame: frame}:
	case <-ctx.Done():
		t.dropPending(key)
		return ctx.Err()
	case <-t.done:
		t.dropPending(key)
		return ErrClosed
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if r.rpcErr != nil {
			return r.rpcErr
		}
		if result != nil && len(r.result) > 0 {
			return json.Unmarshal(r.result, result)
		}
		return nil
	case <-ctx.Done():
		t.dropPending(key)
		return ctx.Err()
	}
}

func buildRequestFrame(idJSON json.RawMessage, method string, params any) ([]byte, error) {
	req := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(idJSON), "method": method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		req["params"] = json.RawMessage(raw)
	}
	return json.Marshal(req)
}

func (t *Transport) dropPending(key string) {
	t.mu.Lock()
	delete(t.pending, key)
	t.mu.Unlock()
}

// Notify sends a JSON-RPC notification (no response expected).
func (t *Transport) Notify(ctx context.Context, method string, params any) error {
	gen, out, err := t.waitConn(ctx)
	if err != nil {
		return err
	}
	frame, err := buildRequestFrame(nil, method, params)
	if err != nil {
		return err
	}
	// Notifications must not carry an id field at all.
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(frame, &obj)
	delete(obj, "id")
	frame, _ = json.Marshal(obj)
	return t.enqueue(ctx, gen, out, frame)
}

// Respond answers a server->client request (InboundRequest) by its id.
func (t *Transport) Respond(ctx context.Context, id json.RawMessage, result any) error {
	gen, out, err := t.waitConn(ctx)
	if err != nil {
		return err
	}
	frame, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result,
	})
	if err != nil {
		return err
	}
	return t.enqueue(ctx, gen, out, frame)
}

func (t *Transport) enqueue(ctx context.Context, gen uint64, out chan outbound, frame []byte) error {
	select {
	case out <- outbound{connID: gen, frame: frame}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		return ErrClosed
	}
}

// ---------------------------------------------------------------------------
// reconnect recovery
// ---------------------------------------------------------------------------

// resumeSessions re-subscribes tracked sessions after a reconnect: resume,
// then since_seq from the last seen seq (falling back to a full load when the
// server reports a gap or replay is unavailable).
func (t *Transport) resumeSessions(gen uint64) {
	t.mu.Lock()
	ids := make([]string, 0, len(t.tracked))
	for id := range t.tracked {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := t.outCh
	t.mu.Unlock()
	for _, sid := range ids {
		ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
		_ = t.callOnConn(ctx, gen, out, "session/resume", map[string]any{"sessionId": sid}, nil)
		seq := t.LastSeq(sid)
		var res struct {
			Updates        []json.RawMessage `json:"updates"`
			RequiresReload bool              `json:"requiresReload"`
		}
		err := t.callOnConn(ctx, gen, out, "_com.wonderful/session/since_seq",
			map[string]any{"sessionId": sid, "sinceSeq": seq}, &res)
		cancel()
		if err != nil || res.RequiresReload {
			// A full session/load replays history with Seq==0 updates; tell the
			// UI to drop its cached transcript before those frames arrive (0858).
			params, _ := json.Marshal(map[string]any{"sessionId": sid})
			select {
			case t.inCh <- Inbound{Kind: InboundSessionReload, Method: "session/load", Params: params}:
			default:
				t.mu.Lock()
				t.lagged++
				t.mu.Unlock()
			}
			lctx, lcancel := context.WithTimeout(t.ctx, 10*time.Second)
			_ = t.callOnConn(lctx, gen, out, "session/load", map[string]any{"sessionId": sid}, nil)
			lcancel()
			continue
		}
		for _, u := range res.Updates {
			t.noteSeq(u)
			// Deliver after Ready is published? The caller waits for Ready
			// before using Inbound, so enqueue directly (bypassing the Ready
			// gate that would drop it).
			select {
			case t.inCh <- Inbound{Kind: InboundNotification, Method: "session/update", Params: u}:
			default:
				t.mu.Lock()
				t.lagged++
				t.mu.Unlock()
			}
		}
	}
}
