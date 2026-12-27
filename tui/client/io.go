package client

import (
	"bufio"
	"encoding/json"
	"net"
)

// ---------------------------------------------------------------------------
// read / write loops
// ---------------------------------------------------------------------------

func (t *Transport) readLoop(gen uint64, br *bufio.Reader, errCh chan<- error) {
	for {
		raw, err := readFrame(br)
		if err != nil {
			errCh <- err
			return
		}
		t.handleFrame(gen, raw)
	}
}

func (t *Transport) writeLoop(gen uint64, conn net.Conn, out <-chan outbound, stop <-chan struct{}, errCh chan<- error) {
	for {
		select {
		case <-t.done:
			return
		case <-stop:
			return
		case item := <-out:
			if err := writeFrame(conn, item.frame); err != nil {
				errCh <- err
				return
			}
		}
	}
}

func (t *Transport) handleFrame(gen uint64, raw []byte) {
	var m wireMsg
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	if m.Method == "" && len(m.ID) > 0 {
		key := string(m.ID)
		t.mu.Lock()
		ch, ok := t.pending[key]
		if ok {
			delete(t.pending, key)
		}
		t.mu.Unlock()
		if ok {
			ch <- callResult{result: m.Result, rpcErr: m.Error}
			return
		}
		if m.Error != nil {
			t.deliver(gen, Inbound{Kind: InboundResponseErr, ID: m.ID, Err: m.Error})
		}
		return
	}
	if m.Method == "" {
		return
	}
	if m.Method == "session/update" {
		t.noteSeq(m.Params)
	}
	if t.cfg.BeforeDeliver != nil {
		t.cfg.BeforeDeliver(gen)
	}
	kind := InboundNotification
	if len(m.ID) > 0 {
		kind = InboundRequest
	}
	t.deliver(gen, Inbound{Kind: kind, Method: m.Method, Params: m.Params, ID: m.ID})
}

func (t *Transport) deliver(gen uint64, msg Inbound) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.connID != gen || !t.ready {
		return
	}
	select {
	case t.inCh <- msg:
	default:
		t.lagged++
		select {
		case t.inCh <- Inbound{Kind: InboundLagged}:
		default:
		}
	}
}

func (t *Transport) noteSeq(params json.RawMessage) {
	var p struct {
		SessionID string         `json:"sessionId"`
		Meta      map[string]any `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil || p.SessionID == "" {
		return
	}
	seq := uint64FromMeta(p.Meta, "com.wonderful/seq")
	if seq == 0 {
		return
	}
	t.mu.Lock()
	if seq > t.lastSeq[p.SessionID] {
		t.lastSeq[p.SessionID] = seq
	}
	t.mu.Unlock()
}

func uint64FromMeta(meta map[string]any, key string) uint64 {
	if meta == nil {
		return 0
	}
	switch v := meta[key].(type) {
	case float64:
		if v > 0 {
			return uint64(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n > 0 {
			return uint64(n)
		}
	}
	return 0
}
