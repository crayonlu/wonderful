package wfteam

import (
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Create adds a pending task. The observer is called after the lock is
// released, so a slow hook can never block the board.
func (b *Board) Create(subject, description string, blockedBy, scopes []string) (Task, error) {
	b.mu.Lock()
	t, err := b.createLocked(subject, description, blockedBy, scopes)
	obs := b.obs
	b.mu.Unlock()
	if err == nil && obs != nil {
		obs(Notice{Kind: NoticeCreated, Task: t})
	}
	return t, err
}

func (b *Board) createLocked(subject, description string, blockedBy, scopes []string) (Task, error) {
	if strings.TrimSpace(subject) == "" {
		return Task{}, invalid("task subject is empty")
	}
	if b.liveCount() >= b.opts.MaxTasks {
		return Task{}, &wfcore.WFError{Code: wfcore.WF5506, Op: "task_limit",
			Msg: "task board is full"}
	}
	deps, err := b.validDeps("", blockedBy)
	if err != nil {
		return Task{}, err
	}
	norm, err := normalizeScopes(scopes)
	if err != nil {
		return Task{}, err
	}
	b.next++
	t := Task{
		ID: "task-" + itoa(b.next), Revision: 1, Subject: subject, Description: description,
		Status: Pending, BlockedBy: deps, WriteScopes: norm,
	}
	b.tasks[t.ID] = &t
	b.order = append(b.order, t.ID)
	b.append(Event{Kind: "team/task", Task: &t})
	return t, nil
}

// Update applies one CAS mutation. caller is the acting session id ("root" for
// the lead). TaskCompleted and TeammateIdle notices reach the observer after
// the lock is released.
func (b *Board) Update(caller, id string, expected uint64, act Action) (Result, error) {
	b.mu.Lock()
	res, notices, err := b.updateLocked(caller, id, expected, act)
	obs := b.obs
	b.mu.Unlock()
	if err == nil && obs != nil {
		for _, n := range notices {
			obs(n)
		}
	}
	return res, err
}

func (b *Board) updateLocked(caller, id string, expected uint64, act Action) (Result, []Notice, error) {
	t, ok := b.tasks[id]
	if !ok || t.Status == Deleted {
		return Result{}, nil, &wfcore.WFError{Code: wfcore.WF5501, Op: "task_missing", Msg: "unknown task " + id}
	}
	if t.Revision != expected {
		return Result{}, nil, &wfcore.WFError{Code: wfcore.WF5502, Op: "stale_revision",
			Msg: "task revision changed; re-read and retry"}
	}
	prev := *t
	var warnings []string
	switch act.Kind {
	case Claim:
		if t.Status != Pending {
			return Result{}, nil, invalid("only a pending task can be claimed")
		}
		for _, dep := range t.BlockedBy {
			d := b.tasks[dep]
			if d == nil || d.Status != Completed {
				return Result{}, nil, &wfcore.WFError{Code: wfcore.WF5504, Op: "not_ready",
					Msg: "task " + t.ID + " is blocked by " + dep}
			}
		}
		t.Status = InProgress
		t.Owner = caller
		warnings = b.scopeWarnings(t)
	case Release:
		if err := b.authorize(caller, t); err != nil {
			return Result{}, nil, err
		}
		if t.Status != InProgress {
			return Result{}, nil, invalid("only an in-progress task can be released")
		}
		t.Status, t.Owner, t.OwnerName = Pending, "", ""
	case Complete:
		if err := b.authorize(caller, t); err != nil {
			return Result{}, nil, err
		}
		if t.Status != InProgress {
			return Result{}, nil, invalid("only an in-progress task can be completed")
		}
		t.Status = Completed
	case Reopen:
		if t.Status != Completed {
			return Result{}, nil, invalid("only a completed task can be reopened")
		}
		t.Status, t.Owner, t.OwnerName = Pending, "", ""
	case Edit:
		if err := b.authorize(caller, t); err != nil {
			return Result{}, nil, err
		}
		if strings.TrimSpace(act.Subject) == "" {
			return Result{}, nil, invalid("edited subject is empty")
		}
		t.Subject, t.Description = act.Subject, act.Description
	case SetDeps:
		if err := b.authorize(caller, t); err != nil {
			return Result{}, nil, err
		}
		deps, err := b.validDeps(t.ID, act.Dependencies)
		if err != nil {
			return Result{}, nil, err
		}
		t.BlockedBy = deps
	case Reassign:
		if err := b.authorize(caller, t); err != nil {
			return Result{}, nil, err
		}
		if !b.isMember(act.To) {
			return Result{}, nil, &wfcore.WFError{Code: wfcore.WF5505, Op: "not_a_member",
				Msg: "target " + act.To + " is not a reachable member"}
		}
		t.Owner, t.OwnerName = act.To, act.ToName
		if t.Status == Pending {
			t.Status = InProgress
		}
		warnings = b.scopeWarnings(t)
	case Delete:
		for id2, other := range b.tasks {
			if id2 == t.ID || other.Status == Deleted {
				continue
			}
			for _, dep := range other.BlockedBy {
				if dep == t.ID {
					return Result{}, nil, &wfcore.WFError{Code: wfcore.WF5504, Op: "task_blocks_other",
						Msg: "task " + t.ID + " still blocks " + id2}
				}
			}
		}
		t.Status = Deleted
	default:
		return Result{}, nil, invalid("unknown task action " + string(act.Kind))
	}
	t.Revision++
	snapshot := *t
	b.append(Event{Kind: "team/task", Task: &snapshot})
	res := Result{Task: snapshot, Warnings: warnings}
	return res, b.updateNoticesLocked(caller, prev, res, act), nil
}
