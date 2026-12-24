package wfcontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

var (
	catalogOnce sync.Once
	catalog     []entry
	byID        map[string]*entry
)

func ensureCatalog() {
	catalogOnce.Do(func() {
		catalog = buildCatalog()
		byID = make(map[string]*entry, len(catalog))
		for i := range catalog {
			byID[catalog[i].spec.ID] = &catalog[i]
		}
	})
}

// Ops returns the catalogue, sorted by id, deep-copied so callers cannot mutate
// the shared truth.
func Ops() []OpSpec {
	ensureCatalog()
	out := make([]OpSpec, 0, len(catalog))
	for _, e := range catalog {
		s := e.spec
		s.AvailableIn = append([]Surface(nil), s.AvailableIn...)
		s.ArgsSchema = append(json.RawMessage(nil), s.ArgsSchema...)
		s.ResultSchema = append(json.RawMessage(nil), s.ResultSchema...)
		out = append(out, s)
	}
	return out
}

// SpecOf returns the spec for an id.
func SpecOf(id string) (OpSpec, bool) {
	ensureCatalog()
	e, ok := byID[id]
	if !ok {
		return OpSpec{}, false
	}
	return e.spec, true
}

// Dispatch is the only entry point for headless control. It validates args
// against the op's strict schema BEFORE checking capabilities or running.
func Dispatch(ctx context.Context, op string, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	ensureCatalog()
	e, ok := byID[op]
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF8101, Op: "control",
			Msg:  "unknown operation " + op,
			Hint: "call op.list to see the catalogue; slash commands are never parsed here"}
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if err := validateStrict(e.spec.ID, e.spec.ArgsSchema, args); err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF8102, Op: op,
			Msg:  "invalid arguments for " + op + ": " + err.Error(),
			Hint: "call op.describe with this id for args_schema"}
	}
	if cx == nil {
		cx = &ControlCtx{}
	}
	if e.spec.Capability != CapNone && !cx.Caps.Has(e.spec.Capability.mask()) {
		return nil, &wfcore.WFError{Code: wfcore.WF8104, Op: op,
			Msg:  "operation " + op + " requires capability " + string(e.spec.Capability),
			Hint: "grant the capability in the ControlCtx"}
	}
	if e.spec.AvailableIn == nil {
		return nil, unavailable(op + " has no exposure surface")
	}
	return e.fn(ctx, args, cx)
}

func validateStrict(id string, schemaRaw, args json.RawMessage) error {
	var doc, val any
	if err := json.Unmarshal(schemaRaw, &doc); err != nil {
		return err
	}
	if err := json.Unmarshal(args, &val); err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	url := "https://wf.local/control/" + id + ".json"
	if err := c.AddResource(url, doc); err != nil {
		return err
	}
	s, err := c.Compile(url)
	if err != nil {
		return err
	}
	return s.Validate(val)
}

// --- durable replay ------------------------------------------------------------

const (
	// KindControlEntry is the durable entry kind written by mutating ops.
	KindControlEntry = "control"
	// DocControlState holds the folded state.
	DocControlState = "wf.control"
)

// applyMutate applies a state transition, persists the control entry AND the
// folded state document in one commit, so a replay of the log alone rebuilds
// exactly the same state.
func applyMutate(ctx context.Context, cx *ControlCtx, op string, args json.RawMessage,
	apply func(st *State, a map[string]any)) (json.RawMessage, error) {
	if cx.Session == nil {
		return nil, unavailable("mutating operation " + op + " needs a session")
	}
	var a map[string]any
	_ = json.Unmarshal(args, &a)
	conv := cx.Conv
	_, err := cx.Session.Commit(ctx, func(tx *wfdurable.Tx) error {
		st := State{}
		if doc, ok := cx.Session.Document(conv, DocControlState); ok {
			_ = json.Unmarshal(doc.Value, &st)
		}
		apply(&st, a)
		b, err := json.Marshal(st)
		if err != nil {
			return err
		}
		if err := tx.PutDocument(conv, DocControlState, 1, st); err != nil {
			return err
		}
		tx.Append(conv, KindControlEntry, 0, nil, map[string]any{"op": op, "args": json.RawMessage(args)})
		_ = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Return the resulting state so the caller can assert on it.
	doc, _ := cx.Session.Document(conv, DocControlState)
	return doc.Value, nil
}

// ReplayState folds the durable control entries of a session from scratch. It
// must equal the stored document for a session whose mutations all went through
// Dispatch.
func ReplayState(s *wfdurable.Session, conv wfdurable.ConversationID) (State, error) {
	st := State{}
	for _, e := range s.Entries(conv) {
		if e.Kind != KindControlEntry {
			continue
		}
		var rec struct {
			Op   string          `json:"op"`
			Args json.RawMessage `json:"args"`
		}
		if err := json.Unmarshal(e.Data, &rec); err != nil {
			return State{}, fmt.Errorf("replay: bad control entry: %w", err)
		}
		var a map[string]any
		_ = json.Unmarshal(rec.Args, &a)
		fold(&st, rec.Op, a)
	}
	return st, nil
}

// StoredState reads the state document.
func StoredState(s *wfdurable.Session, conv wfdurable.ConversationID) (State, error) {
	st := State{}
	doc, ok := s.Document(conv, DocControlState)
	if !ok {
		return st, nil
	}
	err := json.Unmarshal(doc.Value, &st)
	return st, err
}

// fold mirrors the handlers' transitions. It is a pure function of (op, args),
// which is what makes the replay equivalence test meaningful.
func fold(st *State, op string, a map[string]any) {
	switch op {
	case "session.rename":
		st.Title = str(a, "title")
	case "session.new":
		st.Title = str(a, "title")
	case "session.delete":
		st.Deleted = true
	case "model.set":
		st.Model = str(a, "model")
	case "effort.set":
		st.Effort = str(a, "effort")
	case "thinking.set":
		st.Thinking = str(a, "thinking")
	case "goal.set":
		st.Goal, st.GoalState = str(a, "goal"), "active"
	case "goal.pause":
		st.GoalState = "paused"
	case "goal.resume":
		st.GoalState = "active"
	case "goal.clear":
		st.Goal, st.GoalState = "", ""
	case "session.import":
		if arr, ok := a["entries"].([]any); ok {
			st.Imported += len(arr)
		}
	}
}

func sessionIDOf(cx *ControlCtx) string {
	if cx.Session == nil {
		return ""
	}
	return fmt.Sprintf("seq:%d", cx.Session.Seq())
}
