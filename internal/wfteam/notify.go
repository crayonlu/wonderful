package wfteam

// NoticeKind values for board lifecycle facts surfaced to hooks.
const (
	NoticeCreated   = "task_created"
	NoticeCompleted = "task_completed"
	NoticeIdle      = "teammate_idle"
)

// Notice is one board lifecycle fact. The host wires Board.SetObserver to the
// hooks engine so TaskCreated / TaskCompleted / TeammateIdle fire from real
// board mutations (BF-0601-EVENTS).
type Notice struct {
	Kind   string
	Task   Task
	Member string
}

// Observer receives notices after the board lock is released.
type Observer func(Notice)

// SetObserver installs (or clears) the lifecycle observer.
func (b *Board) SetObserver(o Observer) {
	b.mu.Lock()
	b.obs = o
	b.mu.Unlock()
}

// updateNoticesLocked derives the notices of a committed mutation. Caller
// holds b.mu.
func (b *Board) updateNoticesLocked(caller string, prev Task, res Result, act Action) []Notice {
	out := []Notice{}
	if act.Kind == Complete {
		out = append(out, Notice{Kind: NoticeCompleted, Task: res.Task})
	}
	// TeammateIdle: a non-lead member who acted on, owned, or now owns the task
	// has no in-progress task left on the board. "root" is the lead, not a
	// teammate.
	seen := map[string]bool{}
	for _, m := range []string{caller, prev.Owner, res.Task.Owner} {
		if m == "" || m == "root" || seen[m] {
			continue
		}
		seen[m] = true
		if !b.hasInProgressLocked(m) {
			out = append(out, Notice{Kind: NoticeIdle, Member: m})
		}
	}
	return out
}

func (b *Board) hasInProgressLocked(member string) bool {
	for _, t := range b.tasks {
		if t.Status == InProgress && t.Owner == member {
			return true
		}
	}
	return false
}

// NoticesForUpdate computes the update notices against the receiver's current
// state; the durable writer calls it after a commit replaced the board.
func (b *Board) NoticesForUpdate(caller string, prev Task, res Result, act Action) []Notice {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.updateNoticesLocked(caller, prev, res, act)
}

// fire hands notices to the installed observer. The durable writer uses it
// after a commit, because its replay boards carry no observer of their own.
func (b *Board) fire(notices []Notice) {
	b.mu.Lock()
	obs := b.obs
	b.mu.Unlock()
	if obs == nil {
		return
	}
	for _, n := range notices {
		obs(n)
	}
}
