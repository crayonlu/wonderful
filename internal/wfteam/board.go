// Package wfteam implements team.taskboard (issue 0405): a shared task board
// with compare-and-set revisions, a dependency DAG and advisory write scopes.
package wfteam

import (
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Status is a task lifecycle state.
type Status string

const (
	Pending    Status = "pending"
	InProgress Status = "in_progress"
	Completed  Status = "completed"
	Deleted    Status = "deleted"
)

// Task is one versioned task snapshot.
type Task struct {
	ID          string   `json:"id"`
	Revision    uint64   `json:"revision"`
	Subject     string   `json:"subject"`
	Description string   `json:"description,omitempty"`
	Status      Status   `json:"status"`
	Owner       string   `json:"owner,omitempty"`
	OwnerName   string   `json:"owner_name,omitempty"`
	BlockedBy   []string `json:"blocked_by,omitempty"`
	WriteScopes []string `json:"write_scopes,omitempty"`
}

// ActionKind is the closed mutation set.
type ActionKind string

const (
	Claim    ActionKind = "claim"
	Release  ActionKind = "release"
	Complete ActionKind = "complete"
	Reopen   ActionKind = "reopen"
	Edit     ActionKind = "edit"
	SetDeps  ActionKind = "set_dependencies"
	Reassign ActionKind = "reassign"
	Delete   ActionKind = "delete"
)

// Action is one mutation request.
type Action struct {
	Kind         ActionKind
	Subject      string
	Description  string
	Dependencies []string
	To           string
	ToName       string
}

// Event is one durable team fact.
type Event struct {
	Kind string `json:"kind"` // team/task | team/mode
	Task *Task  `json:"task,omitempty"`
	Mode *bool  `json:"mode,omitempty"`
}

// Options configures the board.
type Options struct {
	MaxTasks int
	// Members are the session ids reachable from the tree root; "root" is
	// always present.
	Members []string
}

// Result carries warnings from an advisory write-scope check.
type Result struct {
	Task     Task
	Warnings []string
}

// Board is goroutine-safe.
type Board struct {
	mu      sync.Mutex
	opts    Options
	tasks   map[string]*Task
	order   []string
	next    int
	events  []Event
	pending []Event
	mode    bool
	obs     Observer
}

// New builds an empty board.
func New(opts Options) *Board {
	if opts.MaxTasks <= 0 {
		opts.MaxTasks = 256
	}
	return &Board{opts: opts, tasks: map[string]*Task{}}
}

// Replay rebuilds a board from durable events.
func Replay(events []Event, opts Options) *Board {
	b := New(opts)
	for _, ev := range events {
		switch ev.Kind {
		case "team/mode":
			if ev.Mode != nil {
				b.mode = *ev.Mode
			}
		case "team/task":
			if ev.Task == nil {
				continue
			}
			t := *ev.Task
			if _, ok := b.tasks[t.ID]; !ok {
				b.order = append(b.order, t.ID)
			}
			b.tasks[t.ID] = &t
			// Advance the id counter past replayed ids; otherwise a reloaded
			// board restarts at 0 and overwrites task-1 on the next Create.
			if n, err := strconv.Atoi(strings.TrimPrefix(t.ID, "task-")); err == nil && n > b.next && strings.HasPrefix(t.ID, "task-") {
				b.next = n
			}
		}
		b.events = append(b.events, ev)
	}
	return b
}

// Events returns a copy of the durable event log.
func (b *Board) Events() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Event, len(b.events))
	copy(out, b.events)
	return out
}

// SetMode records the team-mode switch.
func (b *Board) SetMode(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mode = on
	m := on
	b.append(Event{Kind: "team/mode", Mode: &m})
}

// Mode reports team mode.
func (b *Board) Mode() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.mode }

// List returns non-deleted tasks in creation order.
func (b *Board) List() []Task {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Task, 0, len(b.order))
	for _, id := range b.order {
		t := b.tasks[id]
		if t != nil && t.Status != Deleted {
			out = append(out, *t)
		}
	}
	return out
}

// Get returns one task.
func (b *Board) Get(id string) (Task, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

func (b *Board) liveCount() int {
	n := 0
	for _, t := range b.tasks {
		if t.Status != Deleted {
			n++
		}
	}
	return n
}

func (b *Board) authorize(caller string, t *Task) error {
	if caller == "root" || t.Owner == "" || caller == t.Owner {
		return nil
	}
	return &wfcore.WFError{Code: wfcore.WF5503, Op: "unauthorized",
		Msg: "caller " + caller + " does not own task " + t.ID}
}

func (b *Board) isMember(id string) bool {
	if id == "root" {
		return true
	}
	for _, m := range b.opts.Members {
		if m == id {
			return true
		}
	}
	return false
}

// validDeps checks existence, self-reference and cycles.
func (b *Board) validDeps(id string, deps []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(deps))
	for _, d := range deps {
		if d == id {
			return nil, &wfcore.WFError{Code: wfcore.WF5504, Op: "dependency_cycle", Msg: "task depends on itself"}
		}
		if b.tasks[d] == nil {
			return nil, &wfcore.WFError{Code: wfcore.WF5504, Op: "dependency_missing", Msg: "unknown dependency " + d}
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Strings(out)
	if id != "" && b.reaches(id, out) {
		return nil, &wfcore.WFError{Code: wfcore.WF5504, Op: "dependency_cycle", Msg: "dependency cycle"}
	}
	return out, nil
}

// reaches reports whether any dependency path returns to id.
func (b *Board) reaches(id string, deps []string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(cur string) bool {
		if cur == id {
			return true
		}
		if seen[cur] {
			return false
		}
		seen[cur] = true
		t := b.tasks[cur]
		if t == nil {
			return false
		}
		for _, d := range t.BlockedBy {
			if walk(d) {
				return true
			}
		}
		return false
	}
	for _, d := range deps {
		if walk(d) {
			return true
		}
	}
	return false
}

// scopeWarnings reports overlapping write scopes with other in-progress tasks.
// The overlap is advisory: it never blocks the mutation.
func (b *Board) scopeWarnings(t *Task) []string {
	var out []string
	for id, other := range b.tasks {
		if id == t.ID || other.Status != InProgress {
			continue
		}
		for _, a := range t.WriteScopes {
			for _, c := range other.WriteScopes {
				if overlap(a, c) {
					out = append(out, "write scope "+a+" overlaps "+c+" with "+id)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func overlap(a, b string) bool {
	if a == b {
		return true
	}
	return strings.HasPrefix(a, strings.TrimSuffix(b, "/")+"/") ||
		strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/")
}

func normalizeScopes(in []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || strings.HasPrefix(s, "/") || strings.Contains(s, "\\") {
			return nil, invalid("write scope must be a relative prefix")
		}
		clean := path.Clean(s)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, invalid("write scope escapes the workspace")
		}
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (b *Board) append(ev Event) {
	b.events = append(b.events, ev)
	b.pending = append(b.pending, ev)
}

// Drain returns events produced since the last drain (durable writers use it).
func (b *Board) Drain() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.pending
	b.pending = nil
	return out
}

// replaceFrom refreshes the receiver's state in place from a committed
// snapshot so callers holding the *Board pointer never read a stale board.
func (b *Board) replaceFrom(o *Board) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tasks := make(map[string]*Task, len(o.tasks))
	for id, t := range o.tasks {
		cp := *t
		cp.BlockedBy = append([]string(nil), t.BlockedBy...)
		cp.WriteScopes = append([]string(nil), t.WriteScopes...)
		tasks[id] = &cp
	}
	b.tasks = tasks
	b.order = append([]string(nil), o.order...)
	b.next = o.next
	b.events = append([]Event(nil), o.events...)
	b.pending = nil
}

func invalid(msg string) error {
	return &wfcore.WFError{Code: wfcore.WF5504, Op: "team", Msg: msg}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
