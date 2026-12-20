package wfplan

import (
	"fmt"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// TodoStatus is the three-state todo machine.
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoDone       TodoStatus = "done"
)

// TodoItem is one todo.
type TodoItem struct {
	ID      string     `json:"id"`
	Content string     `json:"content"`
	Status  TodoStatus `json:"status"`
}

// TodoService holds the current todo list.
type TodoService struct {
	mu    sync.Mutex
	items []TodoItem
}

func NewTodoService() *TodoService { return &TodoService{} }

func normalizeStatus(s TodoStatus) (TodoStatus, bool) {
	switch s {
	case TodoPending, TodoInProgress, TodoDone:
		return s, true
	case "completed":
		return TodoDone, true
	default:
		return "", false
	}
}

func (s *TodoService) Items() []TodoItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]TodoItem(nil), s.items...)
}

// Write applies replace (merge=false) or merge-by-id (merge=true).
func (s *TodoService) Write(in []TodoItem, merge bool) ([]TodoItem, string, error) {
	seen := map[string]bool{}
	for i := range in {
		if in[i].ID == "" {
			return nil, "", &wfcore.WFError{Code: wfcore.WF3502, Op: "empty_todo_id", Msg: "todo id is required"}
		}
		if seen[in[i].ID] {
			return nil, "", &wfcore.WFError{Code: wfcore.WF3501, Op: "duplicate_todo_id", Msg: "duplicate todo id " + in[i].ID}
		}
		seen[in[i].ID] = true
		st, ok := normalizeStatus(in[i].Status)
		if !ok {
			return nil, "", &wfcore.WFError{Code: wfcore.WF3502, Op: "invalid_todo_status", Msg: "invalid status " + string(in[i].Status)}
		}
		in[i].Status = st
		if strings.TrimSpace(in[i].Content) == "" {
			return nil, "", &wfcore.WFError{Code: wfcore.WF3502, Op: "empty_todo_content", Msg: "todo content is empty"}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var next []TodoItem
	if merge {
		idx := map[string]int{}
		for i, it := range s.items {
			idx[it.ID] = i
		}
		next = append([]TodoItem(nil), s.items...)
		for _, it := range in {
			if i, ok := idx[it.ID]; ok {
				next[i] = it
			} else {
				next = append(next, it)
				idx[it.ID] = len(next) - 1
			}
		}
	} else {
		next = append([]TodoItem(nil), in...)
	}
	s.items = next
	warning := ""
	n := 0
	for _, it := range next {
		if it.Status == TodoInProgress {
			n++
		}
	}
	if n > 1 {
		warning = fmt.Sprintf("%d todos are in_progress (max 1 recommended)", n)
	}
	return append([]TodoItem(nil), next...), warning, nil
}
