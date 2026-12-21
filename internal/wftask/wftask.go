// Package wftask is the durable task record layer: generation, tool,
// compaction, and subagent tasks with checkpoints and owner-based abort
// cascades. Records are documents on a wfdurable.Session, so they survive
// restarts and replay.
package wftask

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// Task kinds.
const (
	KindGeneration Kind = "generation"
	KindTool       Kind = "tool"
	KindCompaction Kind = "compaction"
	KindSubagent   Kind = "subagent"
)

// Task statuses.
const (
	StatusPending     Status = "pending"
	StatusRunning     Status = "running"
	StatusPaused      Status = "paused"
	StatusInterrupted Status = "interrupted"
	StatusDone        Status = "done"
	StatusFailed      Status = "failed"
	StatusAborted     Status = "aborted"
)

// Kind names a task kind.
type Kind string

// Status names a task status.
type Status string

// Task is one durable task record.
type Task struct {
	ID           string                   `json:"id"`
	Conversation wfdurable.ConversationID `json:"conversation"`
	Parent       string                   `json:"parent,omitempty"`
	Owner        wfdurable.ConversationID `json:"owner,omitempty"`
	Kind         Kind                     `json:"kind"`
	Phase        string                   `json:"phase,omitempty"`
	Status       Status                   `json:"status"`
	Checkpoint   json.RawMessage          `json:"checkpoint,omitempty"`
	UpdatedSeq   wfdurable.Seq            `json:"updated_seq"`
	CreatedAt    time.Time                `json:"created_at"`
	UpdatedAt    time.Time                `json:"updated_at"`
}

// LiveState is the wf.live document: the run, current generation, tool slots,
// and failure reason.
type LiveState struct {
	Run         *RunState            `json:"run,omitempty"`
	Generation  *GenerationState     `json:"generation,omitempty"`
	Tools       map[string]*ToolSlot `json:"tools,omitempty"`
	NestedTools map[string]*ToolSlot `json:"nested_tools,omitempty"`
	Compactions []CompactionState    `json:"compactions,omitempty"`
	RunFailure  string               `json:"run_failure,omitempty"`
}

// RunState is the current run.
type RunState struct {
	TaskID    string `json:"task_id,omitempty"`
	Inputs    int    `json:"inputs,omitempty"`
	Turns     int    `json:"turns,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
}

// GenerationState is the current model turn.
type GenerationState struct {
	TaskID  string `json:"task_id,omitempty"`
	Partial string `json:"partial,omitempty"`
	Retry   int    `json:"retry,omitempty"`
	Model   string `json:"model,omitempty"`
}

// ToolSlot is one in-flight or finished tool call.
type ToolSlot struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Output string `json:"output,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// CompactionState records one compaction step.
type CompactionState struct {
	FirstKept int    `json:"first_kept"`
	Summary   string `json:"summary,omitempty"`
}

// Manager owns task records and live state on one Session.
type Manager struct {
	s  *wfdurable.Session
	mu sync.Mutex
}

// New binds a Manager to a durable Session.
func New(s *wfdurable.Session) *Manager { return &Manager{s: s} }

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("t%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func (m *Manager) loadTasks() map[string]Task {
	tasks := map[string]Task{}
	if d, ok := m.s.Document(m.conv(), "wf.tasks"); ok {
		_ = json.Unmarshal(d.Value, &tasks)
	}
	return tasks
}

// conv is the conversation used for the wf.tasks document (root).
func (m *Manager) conv() wfdurable.ConversationID { return wfdurable.RootConversationID }

func (m *Manager) saveTasks(ctx context.Context, tasks map[string]Task) error {
	_, err := m.s.CommitWith(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(m.conv(), "wf.tasks", 1, tasks)
	}, wfdurable.CommitOptions{Persist: wfdurable.PersistImmediate})
	return err
}

// Create starts a new task.
func (m *Manager) Create(conv wfdurable.ConversationID, parent string, owner wfdurable.ConversationID, kind Kind, phase string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	tasks := m.loadTasks()
	id := newID()
	tasks[id] = Task{
		ID: id, Conversation: conv, Parent: parent, Owner: owner, Kind: kind,
		Phase: phase, Status: StatusPending, CreatedAt: now, UpdatedAt: now,
	}
	return id, m.saveTasks(context.Background(), tasks)
}

// Update changes a task's phase and checkpoint.
func (m *Manager) Update(id, phase string, checkpoint json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tasks := m.loadTasks()
	t, ok := tasks[id]
	if !ok {
		return fmt.Errorf("wftask: unknown task %q", id)
	}
	t.Phase = phase
	t.Checkpoint = checkpoint
	t.UpdatedAt = time.Now()
	t.UpdatedSeq = m.s.Seq()
	tasks[id] = t
	return m.saveTasks(context.Background(), tasks)
}

// Complete marks a task done.
func (m *Manager) Complete(id string) error {
	return m.setStatus(id, StatusDone, "")
}

// Fail marks a task failed with a reason.
func (m *Manager) Fail(id, reason string) error {
	return m.setStatus(id, StatusFailed, reason)
}

func (m *Manager) setStatus(id string, status Status, detail string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tasks := m.loadTasks()
	t, ok := tasks[id]
	if !ok {
		return fmt.Errorf("wftask: unknown task %q", id)
	}
	t.Status = status
	t.Phase = detail
	t.UpdatedAt = time.Now()
	t.UpdatedSeq = m.s.Seq()
	tasks[id] = t
	return m.saveTasks(context.Background(), tasks)
}

// Tasks returns a copy of every task.
func (m *Manager) Tasks() map[string]Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadTasks()
}

// Task returns one task.
func (m *Manager) Task(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tasks := m.loadTasks()
	t, ok := tasks[id]
	return t, ok
}

// Abort aborts every task owned by conv, including descendants.
func (m *Manager) Abort(conv wfdurable.ConversationID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tasks := m.loadTasks()
	abort := map[string]bool{}
	for {
		changed := false
		for id, t := range tasks {
			if abort[id] {
				continue
			}
			if t.Owner == conv || abort[t.Parent] {
				abort[id] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	if len(abort) == 0 {
		return nil
	}
	now := time.Now()
	for id := range abort {
		t := tasks[id]
		t.Status = StatusAborted
		t.UpdatedAt = now
		t.UpdatedSeq = m.s.Seq()
		tasks[id] = t
	}
	return m.saveTasks(context.Background(), tasks)
}

// SetLive writes the wf.live document with deferred persistence, so streaming
// progress is visible immediately and stored on Flush.
func (m *Manager) SetLive(ctx context.Context, conv wfdurable.ConversationID, live LiveState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.s.CommitWith(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.live", 1, live)
	}, wfdurable.CommitOptions{Persist: wfdurable.PersistDeferred})
	return err
}

// Live reads the current wf.live document.
func (m *Manager) Live(conv wfdurable.ConversationID) LiveState {
	var live LiveState
	if d, ok := m.s.Document(conv, "wf.live"); ok {
		_ = json.Unmarshal(d.Value, &live)
	}
	return live
}
