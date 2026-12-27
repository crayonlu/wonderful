package client_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/client"
)

// ---- minimal length-prefixed framing for the fake server side ----

func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// ---- fake wf.server.v1 peer + server ----

type peer struct {
	t          *testing.T
	name       string
	conn       net.Conn
	br         *bufio.Reader
	wmu        sync.Mutex
	reqs       chan map[string]json.RawMessage
	initParams struct {
		ClientCapabilities map[string]any `json:"clientCapabilities"`
		Meta               map[string]any `json:"_meta"`
	}
}

func (p *peer) send(v any) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	return writeFrame(p.conn, v)
}

func (p *peer) notify(method string, params any) error {
	return p.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (p *peer) result(id json.RawMessage, result any) error {
	return p.send(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "result": result})
}

// next blocks until the peer reads one client request.
func (p *peer) next(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	select {
	case m := <-p.reqs:
		return m
	case <-time.After(5 * time.Second):
		t.Fatalf("peer %s: timed out waiting for a request", p.name)
		return nil
	}
}

type fakeServer struct {
	t      *testing.T
	token  string
	mu     sync.Mutex
	dials  int
	accept chan *peer
}

func newFakeServer(t *testing.T, token string) *fakeServer {
	return &fakeServer{t: t, token: token, accept: make(chan *peer, 8)}
}

func (s *fakeServer) acceptedToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

// dial is a client.Config.Dial implementation backed by net.Pipe. Each dial
// produces one server-side peer that performs the token handshake.
func (s *fakeServer) dial(_ context.Context, _ string) (net.Conn, error) {
	c, sc := net.Pipe()
	s.mu.Lock()
	s.dials++
	n := s.dials
	s.mu.Unlock()
	go s.serve(sc, n)
	return c, nil
}

func (s *fakeServer) serve(conn net.Conn, n int) {
	br := bufio.NewReader(conn)
	raw, err := readFrame(br)
	if err != nil {
		_ = conn.Close()
		return
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		_ = conn.Close()
		return
	}
	var method string
	_ = json.Unmarshal(m["method"], &method)
	p := &peer{t: s.t, name: fmt.Sprintf("conn%d", n), conn: conn, br: br,
		reqs: make(chan map[string]json.RawMessage, 128)}
	_ = json.Unmarshal(m["params"], &p.initParams)
	tok, _ := p.initParams.Meta["com.wonderful/auth"].(string)
	if method != "initialize" || tok != s.acceptedToken() {
		_ = p.send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{
			"code": -32001, "message": "unauthorized",
			"data": map[string]any{"code": "WF6302", "msg": "invalid or missing token"},
		}})
		_ = conn.Close()
		return
	}
	_ = p.result(m["id"], map[string]any{
		"protocolVersion": 1,
		"serverInfo":      map[string]any{"pid": 42, "binaryVersion": "test"},
	})
	s.accept <- p
	for {
		raw, err := readFrame(br)
		if err != nil {
			return
		}
		var req map[string]json.RawMessage
		if json.Unmarshal(raw, &req) != nil {
			continue
		}
		select {
		case p.reqs <- req:
		case <-time.After(5 * time.Second):
			return
		}
	}
}

func acceptPeer(t *testing.T, srv *fakeServer, timeout time.Duration) *peer {
	t.Helper()
	select {
	case p := <-srv.accept:
		return p
	case <-time.After(timeout):
		t.Fatal("fake server accepted no connection")
		return nil
	}
}

func waitReadyStatus(t *testing.T, tr *client.Transport, wantGen uint64, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-tr.Status():
			if ev.State == client.ConnReady && ev.Generation >= wantGen {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for ConnReady generation %d", wantGen)
		}
	}
}

// TestTransportMatchesOutOfOrderResponses: 20 concurrent calls whose responses
// arrive in reverse order must each be matched to the right caller by id.
func TestTransportMatchesOutOfOrderResponses(t *testing.T) {
	srv := newFakeServer(t, "tok")
	tr := client.New(client.Config{
		SocketPath: "unused", Token: "tok", Dial: srv.dial,
		Reconnect: client.ReconnectPolicy{Base: time.Millisecond, Max: 5 * time.Millisecond, Jitter: 0.01},
	})
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	p := acceptPeer(t, srv, 2*time.Second)

	const n = 20
	type reqInfo struct {
		id  json.RawMessage
		num int
	}
	results := make([]int, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var res struct {
				N int `json:"n"`
			}
			errs[i] = tr.Call(ctx, "echo", map[string]any{"n": i}, &res)
			results[i] = res.N
		}(i)
	}
	reqs := make([]reqInfo, 0, n)
	for i := 0; i < n; i++ {
		m := p.next(t)
		var num struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(m["params"], &num)
		reqs = append(reqs, reqInfo{id: m["id"], num: num.N})
	}
	for i := n - 1; i >= 0; i-- {
		if err := p.result(reqs[i].id, map[string]any{"n": reqs[i].num}); err != nil {
			t.Fatalf("respond: %v", err)
		}
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("call %d: %v", i, errs[i])
		}
		if results[i] != i {
			t.Fatalf("call %d got result %d (responses cross-talked)", i, results[i])
		}
	}
}

// TestTransportDisconnectFailsPendingAndReconnects: a disconnect fails every
// pending call promptly with ErrDisconnected, auto-reconnect bumps generation,
// and new calls work on the new connection.
func TestTransportDisconnectFailsPendingAndReconnects(t *testing.T) {
	srv := newFakeServer(t, "tok")
	tr := client.New(client.Config{
		SocketPath: "unused", Token: "tok", Dial: srv.dial,
		Reconnect: client.ReconnectPolicy{Base: time.Millisecond, Max: 5 * time.Millisecond, Jitter: 0.01},
	})
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	gen1, err := tr.WaitReady(ctx)
	if err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	if gen1 != 1 {
		t.Fatalf("first generation = %d, want 1", gen1)
	}
	p1 := acceptPeer(t, srv, 2*time.Second)

	callDone := make(chan error, 1)
	go func() {
		var res json.RawMessage
		callDone <- tr.Call(context.Background(), "slow", map[string]any{}, &res)
	}()
	_ = p1.next(t) // request received, never answered

	_ = p1.conn.Close()
	select {
	case err := <-callDone:
		if !errors.Is(err, client.ErrDisconnected) {
			t.Fatalf("pending call error = %v, want ErrDisconnected", err)
		}
	case <-time.After(time.Second):
		t.Fatal("pending call did not fail within 1s of disconnect")
	}

	waitReadyStatus(t, tr, 2, 5*time.Second)
	p2 := acceptPeer(t, srv, 2*time.Second)

	resCh := make(chan error, 1)
	var out struct {
		OK bool `json:"ok"`
	}
	go func() { resCh <- tr.Call(ctx, "ping", map[string]any{}, &out) }()
	m := p2.next(t)
	if err := p2.result(m["id"], map[string]any{"ok": true}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	if err := <-resCh; err != nil {
		t.Fatalf("call after reconnect: %v", err)
	}
	if !out.OK {
		t.Fatal("call after reconnect decoded the wrong result")
	}
}

// TestTransportCallContextTimeout: a call whose ctx expires returns promptly,
// its late response is discarded, and later calls are unaffected.
func TestTransportCallContextTimeout(t *testing.T) {
	srv := newFakeServer(t, "tok")
	tr := client.New(client.Config{
		SocketPath: "unused", Token: "tok", Dial: srv.dial,
		Reconnect: client.ReconnectPolicy{Base: time.Millisecond, Max: 5 * time.Millisecond, Jitter: 0.01},
	})
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	p := acceptPeer(t, srv, 2*time.Second)

	shortCtx, shortCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer shortCancel()
	start := time.Now()
	var out1 map[string]any
	err := tr.Call(shortCtx, "slow", map[string]any{}, &out1)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("call error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("Call took %v after a 50ms timeout", elapsed)
	}
	m1 := p.next(t)

	// Late success response for the expired request must be dropped.
	if err := p.result(m1["id"], map[string]any{"late": true}); err != nil {
		t.Fatalf("late respond: %v", err)
	}

	resCh := make(chan error, 1)
	var out2 struct {
		N int `json:"n"`
	}
	go func() { resCh <- tr.Call(ctx, "next", map[string]any{}, &out2) }()
	m2 := p.next(t)
	if string(m2["id"]) == string(m1["id"]) {
		t.Fatalf("request id reused after timeout: %s", m2["id"])
	}
	if err := p.result(m2["id"], map[string]any{"n": 7}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	if err := <-resCh; err != nil {
		t.Fatalf("second call: %v", err)
	}
	if out2.N != 7 {
		t.Fatalf("second call decoded %+v, want n=7", out2)
	}
}

// TestTransportIgnoresStaleConnectionFrames: a frame read from the old
// connection just as it dies (paused in BeforeDeliver) must never reach
// Inbound after reconnect establishes generation 2.
func TestTransportIgnoresStaleConnectionFrames(t *testing.T) {
	srv := newFakeServer(t, "tok")
	hookEntered := make(chan struct{}, 1)
	releaseHook := make(chan struct{})
	var hookOnce sync.Once
	var hookArmed atomic.Bool
	tr := client.New(client.Config{
		SocketPath: "unused", Token: "tok", Dial: srv.dial,
		Reconnect: client.ReconnectPolicy{Base: time.Millisecond, Max: 5 * time.Millisecond, Jitter: 0.01},
		BeforeDeliver: func(gen uint64) {
			if hookArmed.Load() {
				hookOnce.Do(func() {
					hookEntered <- struct{}{}
					<-releaseHook
				})
			}
		},
	})
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	p1 := acceptPeer(t, srv, 2*time.Second)

	// A normal frame before the fault is delivered.
	if err := p1.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "first"}},
	}); err != nil {
		t.Fatalf("notify: %v", err)
	}
	select {
	case in := <-tr.Inbound():
		if in.Method != "session/update" || !strings.Contains(string(in.Params), "first") {
			t.Fatalf("first inbound = %+v", in)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no first inbound")
	}

	// Arm the hook so the next frame read on conn1 pauses before delivery.
	hookArmed.Store(true)
	go func() {
		_ = p1.notify("session/update", map[string]any{
			"sessionId": "s1",
			"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "stale"}},
		})
	}()
	select {
	case <-hookEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("BeforeDeliver hook never ran")
	}

	// Kill conn1 and make the transport notice via a write failure.
	_ = p1.conn.Close()
	go func() { _ = tr.Notify(context.Background(), "session/cancel", map[string]any{"sessionId": "s1"}) }()
	waitReadyStatus(t, tr, 2, 5*time.Second)
	p2 := acceptPeer(t, srv, 2*time.Second)

	// Let the stale frame finish its paused delivery path.
	close(releaseHook)
	time.Sleep(100 * time.Millisecond)
	select {
	case in := <-tr.Inbound():
		t.Fatalf("stale frame from the old connection leaked into Inbound: %+v", in)
	default:
	}

	// Frames on the new connection still flow.
	if err := p2.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "fresh"}},
	}); err != nil {
		t.Fatalf("notify conn2: %v", err)
	}
	select {
	case in := <-tr.Inbound():
		if in.Method != "session/update" || !strings.Contains(string(in.Params), "fresh") {
			t.Fatalf("unexpected inbound after reconnect: %+v", in)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no inbound after reconnect")
	}
}

// TestTUIClientHandshakeToLocalServer: token and client capabilities are sent
// in initialize, and the negotiated server info is kept.
func TestTUIClientHandshakeToLocalServer(t *testing.T) {
	srv := newFakeServer(t, "secret")
	tr := client.New(client.Config{
		SocketPath:         "unused",
		Token:              "secret",
		Dial:               srv.dial,
		ClientCapabilities: map[string]any{"subagents": map[string]any{}},
	})
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	p := acceptPeer(t, srv, 2*time.Second)
	if got := p.initParams.Meta["com.wonderful/auth"]; got != "secret" {
		t.Fatalf("initialize _meta auth = %v, want secret", got)
	}
	if p.initParams.ClientCapabilities["subagents"] == nil {
		t.Fatalf("initialize clientCapabilities missing subagents: %+v", p.initParams.ClientCapabilities)
	}
	info := tr.ServerInfo()
	if info.BinaryVersion != "test" || info.ProtocolVersion != 1 || info.PID != 42 {
		t.Fatalf("ServerInfo = %+v", info)
	}
}

// TestTransportBadTokenFailsHandshake: a rejected initialize surfaces the WF
// error and does not report Ready.
func TestTransportBadTokenFailsHandshake(t *testing.T) {
	srv := newFakeServer(t, "secret")
	tr := client.New(client.Config{
		SocketPath: "unused", Token: "wrong", Dial: srv.dial,
		Reconnect: client.ReconnectPolicy{Base: time.Millisecond, Max: 2 * time.Millisecond, Jitter: 0.01, MaxAttempts: 1},
	})
	defer tr.Close()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-tr.Status():
			if ev.State == client.ConnReady {
				t.Fatal("transport became Ready with a wrong token")
			}
			if ev.State == client.ConnClosed {
				if ev.Err == nil || !strings.Contains(ev.Err.Error(), "unauthorized") {
					t.Fatalf("closed status err = %v, want unauthorized", ev.Err)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for closed status")
		}
	}
}

// TestTransportTokenFuncReloadsOnReconnect: TokenFunc is evaluated on every
// handshake so a restarted server that rotated its token is accepted.
func TestTransportTokenFuncReloadsOnReconnect(t *testing.T) {
	srv := newFakeServer(t, "tok-1")
	var attempts atomic.Int32
	tr := client.New(client.Config{
		SocketPath: "unused",
		TokenFunc: func() string {
			if attempts.Add(1) == 1 {
				return "tok-1"
			}
			return "tok-2"
		},
		Dial:      srv.dial,
		Reconnect: client.ReconnectPolicy{Base: time.Millisecond, Max: 5 * time.Millisecond, Jitter: 0.01},
	})
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := tr.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	p1 := acceptPeer(t, srv, 2*time.Second)
	_ = p1.conn.Close()
	srv.mu.Lock()
	srv.token = "tok-2"
	srv.mu.Unlock()
	waitReadyStatus(t, tr, 2, 5*time.Second)
	p2 := acceptPeer(t, srv, 2*time.Second)
	if got := p2.initParams.Meta["com.wonderful/auth"]; got != "tok-2" {
		t.Fatalf("reconnect initialize auth = %v, want tok-2", got)
	}
}
