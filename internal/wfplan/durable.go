package wfplan

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// PlanDoc is the wf.plan document: the durable Gate state.
type PlanDoc struct {
	State     PlanState      `json:"state"`
	Goal      string         `json:"goal,omitempty"`
	PlanFile  string         `json:"plan_file,omitempty"`
	Approved  ApprovalSource `json:"approved,omitempty"`
	RejectWhy string         `json:"reject_why,omitempty"`
}

// Snapshot returns the gate state as a document.
func (g *Gate) Snapshot() PlanDoc {
	g.mu.Lock()
	defer g.mu.Unlock()
	return PlanDoc{State: g.state, Goal: g.goal, PlanFile: g.planFile, Approved: g.approved, RejectWhy: g.rejectWhy}
}

// RestoreGate builds a Gate from a persisted document.
func RestoreGate(d PlanDoc) *Gate {
	return &Gate{state: d.State, goal: d.Goal, planFile: d.PlanFile, approved: d.Approved, rejectWhy: d.RejectWhy}
}

// SavePlan writes the gate state to the wf.plan document.
func SavePlan(ctx context.Context, s *wfdurable.Session, conv wfdurable.ConversationID, g *Gate) error {
	_, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.plan", 1, g.Snapshot())
	})
	return err
}

// LoadPlan reads wf.plan, returning a fresh Off gate when absent.
func LoadPlan(s *wfdurable.Session, conv wfdurable.ConversationID) (*Gate, error) {
	d, ok := s.Document(conv, "wf.plan")
	if !ok {
		return NewGate(""), nil
	}
	var doc PlanDoc
	if err := json.Unmarshal(d.Value, &doc); err != nil {
		return nil, err
	}
	return RestoreGate(doc), nil
}

// DurableGate persists every transition to wf.plan.
type DurableGate struct {
	G    *Gate
	S    *wfdurable.Session
	Conv wfdurable.ConversationID
	ctx  context.Context
}

// NewDurableGate loads the gate and returns a persisting wrapper.
func NewDurableGate(s *wfdurable.Session, conv wfdurable.ConversationID, planFile string) (*DurableGate, error) {
	g, err := LoadPlan(s, conv)
	if err != nil {
		return nil, err
	}
	if g.planFile == "" {
		g.planFile = planFile
	}
	return &DurableGate{G: g, S: s, Conv: conv, ctx: context.Background()}, nil
}

func (d *DurableGate) save() error { return SavePlan(d.ctx, d.S, d.Conv, d.G) }
func (d *DurableGate) Enter(goal string) error {
	if err := d.G.Enter(goal); err != nil {
		return err
	}
	return d.save()
}
func (d *DurableGate) Submit() error {
	if err := d.G.Submit(); err != nil {
		return err
	}
	return d.save()
}
func (d *DurableGate) Approve(by ApprovalSource) error {
	if err := d.G.Approve(by); err != nil {
		return err
	}
	return d.save()
}
func (d *DurableGate) Reject(reason string) error {
	if err := d.G.Reject(reason); err != nil {
		return err
	}
	return d.save()
}
func (d *DurableGate) Revise() error {
	if err := d.G.Revise(); err != nil {
		return err
	}
	return d.save()
}
func (d *DurableGate) Exit() error {
	if err := d.G.Exit(); err != nil {
		return err
	}
	return d.save()
}

// TodoDoc is the wf.todo document.
type TodoDoc struct {
	Items []TodoItem `json:"items"`
}

// SaveTodos writes the todo list to wf.todo.
func SaveTodos(ctx context.Context, s *wfdurable.Session, conv wfdurable.ConversationID, t *TodoService) error {
	_, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(conv, "wf.todo", 1, TodoDoc{Items: t.Items()})
	})
	return err
}

// LoadTodos reads wf.todo.
func LoadTodos(s *wfdurable.Session, conv wfdurable.ConversationID) *TodoService {
	t := NewTodoService()
	d, ok := s.Document(conv, "wf.todo")
	if !ok {
		return t
	}
	var doc TodoDoc
	if err := json.Unmarshal(d.Value, &doc); err != nil {
		return t
	}
	t.items = append([]TodoItem(nil), doc.Items...)
	return t
}

// DurableTodos persists every Write to wf.todo.
type DurableTodos struct {
	T    *TodoService
	S    *wfdurable.Session
	Conv wfdurable.ConversationID
}

// NewDurableTodos loads the todo list and returns a persisting wrapper.
func NewDurableTodos(s *wfdurable.Session, conv wfdurable.ConversationID) *DurableTodos {
	return &DurableTodos{T: LoadTodos(s, conv), S: s, Conv: conv}
}

// Write applies the todo write and persists the result.
func (d *DurableTodos) Write(ctx context.Context, in []TodoItem, merge bool) ([]TodoItem, string, error) {
	items, msg, err := d.T.Write(in, merge)
	if err != nil {
		return nil, "", err
	}
	if err := SaveTodos(ctx, d.S, d.Conv, d.T); err != nil {
		return nil, "", err
	}
	return items, msg, nil
}
