package wfapproval

import (
	"context"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Broker is the interactive answer channel. One ticket owns one oneshot slot;
// a frontend (JSON-RPC, stdin) resolves it. Closing a slot makes the waiter
// fail with WF6003 rather than hang.
type Broker struct {
	mu      sync.Mutex
	next    uint64
	pending map[uint64]chan wfcore.Answer
}

// NewBroker returns an empty broker.
func NewBroker() *Broker {
	return &Broker{pending: map[uint64]chan wfcore.Answer{}}
}

// Open reserves the next ticket and its answer slot.
func (b *Broker) Open() (uint64, chan wfcore.Answer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	ch := make(chan wfcore.Answer, 1)
	b.pending[b.next] = ch
	return b.next, ch
}

// Resolve delivers an answer to a pending ticket. It reports whether the ticket
// was still open.
func (b *Broker) Resolve(ticket uint64, answer wfcore.Answer) bool {
	b.mu.Lock()
	ch, ok := b.pending[ticket]
	if ok {
		delete(b.pending, ticket)
	}
	b.mu.Unlock()
	if !ok {
		return false
	}
	ch <- answer
	return true
}

// Close drops a ticket without answering, so the waiter fails closed.
func (b *Broker) Close(ticket uint64) {
	b.mu.Lock()
	ch, ok := b.pending[ticket]
	if ok {
		delete(b.pending, ticket)
	}
	b.mu.Unlock()
	if ok {
		close(ch)
	}
}

// wait blocks until the ticket is answered, the context ends, or the slot is
// closed. The third return is false when the slot closed without an answer.
func (b *Broker) wait(ctx context.Context, ticket uint64, ch chan wfcore.Answer) (wfcore.Answer, bool, bool) {
	select {
	case ans, ok := <-ch:
		return ans, ok, true
	case <-ctx.Done():
		b.Close(ticket)
		return "", false, false
	}
}
