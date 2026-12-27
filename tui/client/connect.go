package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

// ---------------------------------------------------------------------------
// connect / reconnect loop
// ---------------------------------------------------------------------------

func (t *Transport) run() {
	policy := t.cfg.Reconnect.withDefaults()
	attempt := 0
	for {
		if t.isClosed() {
			return
		}
		if attempt == 0 {
			t.publishStatus(StatusEvent{State: ConnConnecting, Generation: t.Generation()})
		}
		conn, err := t.dialOnce()
		var br *bufio.Reader
		if err == nil {
			br = bufio.NewReaderSize(conn, 64*1024)
			err = t.handshake(conn, br)
			if err != nil {
				_ = conn.Close()
			}
		}
		if err != nil {
			attempt++
			t.publishStatus(StatusEvent{State: ConnReconnecting, Attempt: attempt, Err: err, Generation: t.Generation()})
			if attempt == 3 && t.cfg.ConnectOrSpawn != nil {
				if sock, tok, serr := t.cfg.ConnectOrSpawn(t.ctx); serr == nil {
					t.mu.Lock()
					if sock != "" {
						t.cfg.SocketPath = sock
					}
					if tok != "" {
						t.cfg.Token = tok
					}
					t.mu.Unlock()
				}
			}
			if policy.MaxAttempts > 0 && attempt >= policy.MaxAttempts {
				t.publishStatus(StatusEvent{State: ConnClosed, Attempt: attempt, Err: err, Generation: t.Generation()})
				return
			}
			if !t.sleep(backoffDelay(policy, attempt)) {
				return
			}
			continue
		}
		attempt = 0
		gen, stop, readErr, writeErr := t.installConn(conn, br)
		t.resumeSessions(gen)
		t.markReady(gen)
		t.serveConn(gen, conn, stop, readErr, writeErr)
		// loop: serveConn teardown already published Reconnecting
	}
}

func (t *Transport) isClosed() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *Transport) dialOnce() (net.Conn, error) {
	t.mu.Lock()
	dial := t.cfg.Dial
	sock := t.cfg.SocketPath
	t.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.ctx, 5*time.Second)
	defer cancel()
	if dial != nil {
		return dial(ctx, sock)
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", sock)
}

func (t *Transport) handshake(conn net.Conn, br *bufio.Reader) error {
	t.mu.Lock()
	token := t.cfg.Token
	if t.cfg.TokenFunc != nil {
		if dynamic := t.cfg.TokenFunc(); dynamic != "" {
			token = dynamic
		}
	}
	caps := t.cfg.ClientCapabilities
	hto := t.cfg.HandshakeTimeout
	t.mu.Unlock()
	if hto <= 0 {
		hto = 10 * time.Second
	}
	if caps == nil {
		caps = map[string]any{}
	}
	params := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": caps,
		"_meta":              map[string]any{"com.wonderful/auth": token},
	}
	frame, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(`"init-1"`),
		"method": "initialize", "params": params,
	})
	_ = conn.SetDeadline(time.Now().Add(hto))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	if err := writeFrame(conn, frame); err != nil {
		return err
	}
	raw, err := readFrame(br)
	if err != nil {
		return err
	}
	var m wireMsg
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("initialize response: %w", err)
	}
	if m.Error != nil {
		return m.Error
	}
	var res struct {
		ProtocolVersion int `json:"protocolVersion"`
		ServerInfo      struct {
			PID           int    `json:"pid"`
			BinaryVersion string `json:"binaryVersion"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(m.Result, &res); err != nil {
		return fmt.Errorf("initialize result: %w", err)
	}
	t.mu.Lock()
	t.serverInfo = ServerInfo{ProtocolVersion: res.ProtocolVersion, PID: res.ServerInfo.PID, BinaryVersion: res.ServerInfo.BinaryVersion}
	t.mu.Unlock()
	return nil
}

func (t *Transport) installConn(conn net.Conn, br *bufio.Reader) (uint64, chan struct{}, chan error, chan error) {
	stop := make(chan struct{})
	readErr := make(chan error, 1)
	writeErr := make(chan error, 1)
	t.mu.Lock()
	t.connID++
	t.generation = t.connID
	t.conn = conn
	t.ready = false
	t.outCh = make(chan outbound, t.writeQueue)
	t.stopCh = stop
	out := t.outCh
	gen := t.connID
	t.broadcastLocked()
	t.mu.Unlock()
	go t.readLoop(gen, br, readErr)
	go t.writeLoop(gen, conn, out, stop, writeErr)
	return gen, stop, readErr, writeErr
}

func (t *Transport) serveConn(gen uint64, conn net.Conn, stop chan struct{}, readErr, writeErr chan error) {
	var cause error
	select {
	case <-t.done:
		_ = conn.Close()
		return
	case cause = <-readErr:
	case cause = <-writeErr:
	}
	_ = conn.Close()
	t.mu.Lock()
	if t.stopCh == stop {
		close(stop)
		t.stopCh = nil
	}
	t.mu.Unlock()
	t.failConn(gen, cause)
}

func (t *Transport) failConn(gen uint64, cause error) {
	t.mu.Lock()
	if t.connID != gen {
		t.mu.Unlock()
		return
	}
	t.conn = nil
	t.ready = false
	pend := t.pending
	t.pending = map[string]chan callResult{}
	t.broadcastLocked()
	t.mu.Unlock()

	for _, ch := range pend {
		select {
		case ch <- callResult{err: ErrDisconnected}:
		default:
		}
	}
	t.publishStatus(StatusEvent{State: ConnReconnecting, Generation: gen, Attempt: 1, Err: cause})
}

func (t *Transport) markReady(gen uint64) {
	t.mu.Lock()
	if t.connID == gen && !t.closed {
		t.ready = true
		t.broadcastLocked()
	}
	t.mu.Unlock()
	t.publishStatus(StatusEvent{State: ConnReady, Generation: gen})
}

func backoffDelay(p ReconnectPolicy, attempt int) time.Duration {
	d := p.Base
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= p.Max {
			d = p.Max
			break
		}
	}
	if d > p.Max {
		d = p.Max
	}
	if p.Jitter > 0 {
		f := float64(time.Now().UnixNano()%1000)/1000.0*2 - 1
		d = time.Duration(float64(d) * (1 + p.Jitter*f))
	}
	if d < 0 {
		d = 0
	}
	return d
}

func (t *Transport) sleep(d time.Duration) bool {
	if d <= 0 {
		select {
		case <-t.done:
			return false
		default:
			return true
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-t.done:
		return false
	case <-timer.C:
		return true
	}
}
