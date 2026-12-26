package wfplan

import (
	"strings"
	"sync"
)

// DefaultTodoGateNudges caps how many times the gate pushes the model back into
// work for one user turn (grok's TodoGate is capped per prompt for the same
// reason: a model that cannot make progress must be allowed to stop).
const DefaultTodoGateNudges = 3

// TodoGate nudges a model that tries to end a turn with plain text while the
// todo list still has unfinished work (issue 0205 TodoGate tail). It is pure:
// Evaluate decides from (pending items, nudges so far) and the caller owns the
// counter, so the decision is replayable.
type TodoGate struct{}

// Evaluate returns the reminder text and true when the turn should continue.
func (TodoGate) Evaluate(pending []string, nudgesUsed, maxNudges int) (string, bool) {
	if maxNudges <= 0 || len(pending) == 0 || nudgesUsed >= maxNudges {
		return "", false
	}
	shown := pending
	if len(shown) > 8 {
		shown = shown[:8]
	}
	return "<system-reminder>You still have unfinished todo items: " + strings.Join(shown, "; ") +
		". Keep working on them, or update the todo list if they are done or no longer needed.</system-reminder>", true
}

// PendingTitles extracts the text of todos that are not done.
func PendingTitles(items []TodoItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it.Status != TodoDone {
			out = append(out, it.Content)
		}
	}
	return out
}

// Nudger adapts a TodoService to the engine's TodoGate seam, tracking nudges per
// run. One Nudger is created per run so the counter is never shared across runs.
type Nudger struct {
	Svc *TodoService
	Max int

	mu   sync.Mutex
	used int
	gate TodoGate
}

// NewNudger builds a per-run nudger; max <= 0 disables nudging.
func NewNudger(svc *TodoService, max int) *Nudger {
	if max <= 0 {
		max = DefaultTodoGateNudges
	}
	return &Nudger{Svc: svc, Max: max}
}

// Nudge returns a reminder when unfinished todos remain and the cap is not hit.
func (n *Nudger) Nudge() (string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Svc == nil {
		return "", false
	}
	pending := PendingTitles(n.Svc.Items())
	msg, ok := n.gate.Evaluate(pending, n.used, n.Max)
	if ok {
		n.used++
	}
	return msg, ok
}
