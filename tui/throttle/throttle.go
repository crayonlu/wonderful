// Package throttle coalesces high-frequency stream deltas into bounded UI
// updates (issue 0832): text is never dropped, only batched.
package throttle

import (
	"strings"
	"time"
)

// Throttle accumulates text and releases it at most once per interval.
type Throttle struct {
	interval  time.Duration
	pending   strings.Builder
	lastFlush time.Time
	flushes   int
	started   bool
}

// New returns a throttle with the given minimum flush interval.
func New(interval time.Duration) *Throttle {
	if interval <= 0 {
		interval = 16 * time.Millisecond
	}
	return &Throttle{interval: interval}
}

// Add appends one delta; it never drops bytes.
func (t *Throttle) Add(s string) { t.pending.WriteString(s) }

// Pending returns the currently buffered (unflushed) text.
func (t *Throttle) Pending() string { return t.pending.String() }

// Due reports whether a flush is allowed at now.
func (t *Throttle) Due(now time.Time) bool {
	if t.pending.Len() == 0 {
		return false
	}
	if !t.started {
		return true
	}
	return now.Sub(t.lastFlush) >= t.interval
}

// Flush releases all buffered text (call only when Due).
func (t *Throttle) Flush(now time.Time) string {
	if t.pending.Len() == 0 {
		return ""
	}
	out := t.pending.String()
	t.pending.Reset()
	t.lastFlush = now
	t.started = true
	t.flushes++
	return out
}

// Flushes returns how many times text was released.
func (t *Throttle) Flushes() int { return t.flushes }
