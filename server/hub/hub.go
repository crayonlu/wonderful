// Package hub implements per-session multi-client event fan-out, replay
// isolation and sequence catch-up (issue 0810). Publishers never block on a
// slow subscriber.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// EventEnvelope is the sequenced per-session wire event.
type EventEnvelope struct {
	SessionID  string          `json:"sessionId"`
	Seq        uint64          `json:"seq"`    // per-subscription delivery sequence (strictly monotonic)
	HubSeq     uint64          `json:"hubSeq"` // hub-global sequence used by since_seq
	Generation uint64          `json:"generation,omitempty"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	TSMS       int64           `json:"tsMs"`
	Replay     bool            `json:"replay,omitempty"`
}

// LagNotice tells a slow subscriber where it lost continuity.
type LagNotice struct {
	LastSeq      uint64 `json:"lastSeq"`
	DroppedCount uint64 `json:"droppedCount"`
}

// ErrLagged is returned by Recv once a slow subscriber has fallen behind and
// been disconnected; the caller should reconnect with CatchUp/SinceSeq.
var ErrLagged = errors.New("event hub: subscriber lagged behind and was disconnected")

// LaggedError wraps ErrLagged with the resume position.
type LaggedError struct{ Info LagNotice }

func (e *LaggedError) Error() string { return ErrLagged.Error() }
func (e *LaggedError) Unwrap() error { return ErrLagged }

// EventHub fans out events for any number of sessions.
type EventHub struct {
	mu        sync.Mutex
	seq       map[string]uint64
	ring      map[string][]EventEnvelope
	subs      map[string]map[uint64]*Subscription
	nextSubID uint64
	maxRing   int
	maxQueue  int
}

func NewEventHub(maxRing, maxQueue int) *EventHub {
	if maxRing <= 0 {
		maxRing = 10000
	}
	if maxQueue <= 0 {
		maxQueue = 2048
	}
	return &EventHub{
		seq: map[string]uint64{}, ring: map[string][]EventEnvelope{},
		subs:    map[string]map[uint64]*Subscription{},
		maxRing: maxRing, maxQueue: maxQueue,
	}
}

// Subscription is a single client's independent delivery queue.
type Subscription struct {
	hub       *EventHub
	SessionID string
	ClientID  uint64
	id        uint64

	q          []EventEnvelope
	replayQ    []EventEnvelope
	capture    []EventEnvelope
	capturing  bool
	closed     bool
	lagged     *LaggedError
	maxQueue   int
	head       int
	deliverSeq uint64
	notify     chan struct{}
}

// Subscribe creates an independent queue for (sessionID, clientID). Each
// subscriber receives its own copy of every event.
func (h *EventHub) Subscribe(sessionID string, clientID uint64) *Subscription {
	return h.subscribe(sessionID, clientID, false)
}

// SubscribeCapture creates a subscription that buffers live events from the
// instant it is created (used before session/load replay so no live event can
// overtake replay history).
func (h *EventHub) SubscribeCapture(sessionID string, clientID uint64) *Subscription {
	return h.subscribe(sessionID, clientID, true)
}

func (h *EventHub) subscribe(sessionID string, clientID uint64, capture bool) *Subscription {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextSubID++
	s := &Subscription{
		hub: h, SessionID: sessionID, ClientID: clientID, id: h.nextSubID,
		maxQueue: h.maxQueue, notify: make(chan struct{}, 1), capturing: capture,
	}
	if h.subs[sessionID] == nil {
		h.subs[sessionID] = map[uint64]*Subscription{}
	}
	h.subs[sessionID][s.id] = s
	return s
}

// Unsubscribe removes and closes the subscription (idempotent).
func (s *Subscription) Unsubscribe() {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	delete(h.subs[s.SessionID], s.id)
	s.signal()
}

func (s *Subscription) signal() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// PublishAgent publishes a wfcore.AgentEvent for sessionID (non-blocking).
func (h *EventHub) PublishAgent(sessionID string, ev wfcore.AgentEvent) {
	payload, err := wfcore.MarshalAgentEvent(ev)
	if err != nil {
		return
	}
	var meta struct {
		Type       string `json:"type"`
		Generation uint64 `json:"generation"`
	}
	_ = json.Unmarshal(payload, &meta)
	h.Publish(sessionID, meta.Type, meta.Generation, payload, false)
}

// Publish assigns a new session seq and fans out to all subscribers.
func (h *EventHub) Publish(sessionID, evType string, generation uint64, payload json.RawMessage, replay bool) EventEnvelope {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.publishLocked(sessionID, evType, generation, payload, replay)
}

func (h *EventHub) publishLocked(sessionID, evType string, generation uint64, payload json.RawMessage, replay bool) EventEnvelope {
	h.seq[sessionID]++
	env := EventEnvelope{
		SessionID: sessionID, Seq: h.seq[sessionID], Generation: generation,
		Type: evType, Payload: append(json.RawMessage(nil), payload...),
		TSMS: time.Now().UnixMilli(), Replay: replay,
	}
	h.ring[sessionID] = append(h.ring[sessionID], env)
	if len(h.ring[sessionID]) > h.maxRing {
		drop := len(h.ring[sessionID]) - h.maxRing
		h.ring[sessionID] = append([]EventEnvelope(nil), h.ring[sessionID][drop:]...)
	}
	for _, s := range h.subs[sessionID] {
		h.enqueueLocked(s, env)
	}
	return env
}

// maxCoalesceBytes bounds how much a single queued frame may grow by merging.
// Beyond this a slow subscriber is evicted rather than forcing O(n^2) string
// copies on the engine's Publish path.
const maxCoalesceBytes = 32 * 1024

func (h *EventHub) enqueueLocked(s *Subscription, env EventEnvelope) {
	if s.closed {
		return
	}
	if s.capturing {
		s.capture = append(s.capture, env)
		return
	}
	if s.lenLocked() >= s.maxQueue {
		// Coalesce adjacent text_delta for the same generation into the tail,
		// bounded so publisher work per event stays O(1).
		if env.Type == "text_delta" && s.lenLocked() > 0 {
			last := &s.q[len(s.q)-1]
			if last.Type == "text_delta" && last.Generation == env.Generation &&
				len(last.Payload)+len(env.Payload) <= maxCoalesceBytes {
				if merged, ok := mergeTextPayload(last.Payload, env.Payload); ok {
					last.Payload = merged
					return
				}
			}
		}
		// Cannot coalesce: evict slow subscriber explicitly (lagged).
		s.lagged = &LaggedError{Info: LagNotice{LastSeq: s.lastQueuedSeq(), DroppedCount: 1}}
		s.closed = true
		s.signal()
		return
	}
	s.deliverSeq++
	env.Seq = s.deliverSeq
	s.q = append(s.q, env)
	s.signal()
}

func (s *Subscription) lenLocked() int { return len(s.q) - s.head }

func (s *Subscription) lastQueuedSeq() uint64 {
	if len(s.q) > 0 {
		return s.q[len(s.q)-1].Seq
	}
	return s.deliverSeq
}

func mergeTextPayload(a, b json.RawMessage) (json.RawMessage, bool) {
	var ma, mb map[string]any
	if json.Unmarshal(a, &ma) != nil || json.Unmarshal(b, &mb) != nil {
		return nil, false
	}
	ta, oka := ma["text"].(string)
	tb, okb := mb["text"].(string)
	if !oka || !okb {
		return nil, false
	}
	ma["text"] = ta + tb
	out, err := json.Marshal(ma)
	return out, err == nil
}

// Recv blocks until an event is available or ctx is done. When the subscriber
// was disconnected for lagging, Recv returns *LaggedError after any queued
// frames (or immediately if the caller does not drain) — use errors.As.
func (s *Subscription) Recv(ctx context.Context) (EventEnvelope, error) {
	for {
		s.hub.mu.Lock()
		if len(s.replayQ) > 0 {
			env := s.replayQ[0]
			s.replayQ = s.replayQ[1:]
			s.hub.mu.Unlock()
			return env, nil
		}
		if s.head < len(s.q) {
			env := s.q[s.head]
			s.head++
			if s.head == len(s.q) {
				s.q = s.q[:0]
				s.head = 0
			}
			s.hub.mu.Unlock()
			return env, nil
		}
		if s.closed {
			lg := s.lagged
			s.hub.mu.Unlock()
			if lg != nil {
				return EventEnvelope{}, lg
			}
			return EventEnvelope{}, io.EOF
		}
		s.hub.mu.Unlock()
		select {
		case <-ctx.Done():
			return EventEnvelope{}, ctx.Err()
		case <-s.notify:
		}
	}
}

// Len returns the number of queued ready frames for tests/diagnostics.
func (s *Subscription) Len() int {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.lenLocked()
}

// SinceSeq returns buffered live events with Seq > sinceSeq. complete=false
// means the requested starting point fell out of the ring buffer: the caller
// must request a full reload instead of fabricating missing events.
func (h *EventHub) SinceSeq(sessionID string, sinceSeq uint64) (out []EventEnvelope, complete bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.ring[sessionID]
	if len(r) > 0 && sinceSeq+1 < r[0].Seq {
		return nil, false
	}
	for _, e := range r {
		if e.Seq > sinceSeq {
			out = append(out, e)
		}
	}
	return out, true
}

// LastSeq returns the newest seq assigned to a session.
func (h *EventHub) LastSeq(sessionID string) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq[sessionID]
}

// CatchUp captures live events into a per-subscription buffer, runs replay
// (which emits history only to this subscriber), then releases the barrier so
// captured live events follow in order. Other subscribers never see replay.
func (h *EventHub) CatchUp(ctx context.Context, sub *Subscription, sinceSeq uint64,
	replay func(emit func(payload json.RawMessage)) error) (uint64, error) {
	h.mu.Lock()
	if sub.closed {
		h.mu.Unlock()
		return 0, io.EOF
	}
	sub.capturing = true
	h.mu.Unlock()

	var replayItems []EventEnvelope
	emit := func(payload json.RawMessage) {
		h.mu.Lock()
		replayItems = append(replayItems, EventEnvelope{
			SessionID: sub.SessionID, Type: "session/update",
			Payload: append(json.RawMessage(nil), payload...), TSMS: time.Now().UnixMilli(), Replay: true,
		})
		h.mu.Unlock()
	}
	if replay == nil {
		items, _ := h.SinceSeq(sub.SessionID, sinceSeq)
		for _, e := range items {
			emit(e.Payload)
		}
	} else {
		if err := replay(emit); err != nil {
			h.mu.Lock()
			sub.capturing = false
			sub.capture = nil
			h.mu.Unlock()
			return 0, err
		}
	}

	h.mu.Lock()
	for _, env := range replayItems {
		sub.deliverSeq++
		env.Seq = sub.deliverSeq
		sub.replayQ = append(sub.replayQ, env)
	}
	last := h.releaseCaptureLocked(sub)
	h.mu.Unlock()
	_ = ctx
	return last, nil
}

// ReleaseCapture ends live capture and flushes captured events into the
// subscription's ready queue in strict FIFO order (barrier).
func (h *EventHub) ReleaseCapture(sub *Subscription) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.releaseCaptureLocked(sub)
}

func (h *EventHub) releaseCaptureLocked(sub *Subscription) uint64 {
	sub.capturing = false
	for _, env := range sub.capture {
		sub.deliverSeq++
		env.Seq = sub.deliverSeq
		sub.q = append(sub.q, env)
	}
	sub.capture = nil
	sub.signal()
	return sub.lastQueuedSeq()
}
