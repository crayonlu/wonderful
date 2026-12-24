package wfcontrol

import (
	"context"
	"encoding/json"
	"os"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/pelletier/go-toml/v2"
)

func unavailable(msg string) error {
	return &wfcore.WFError{Code: wfcore.WF8103, Op: "control", Msg: msg,
		Hint: "operation is in the catalogue but its live runtime seam is not attached"}
}

func viaSeam(ctx context.Context, seam any, op string, args json.RawMessage, msg string) (json.RawMessage, error) {
	if seam == nil {
		return nil, unavailable(msg)
	}
	switch fn := seam.(type) {
	case func(context.Context, json.RawMessage) (json.RawMessage, error):
		return fn(ctx, args)
	case func(context.Context, string, json.RawMessage) (json.RawMessage, error):
		return fn(ctx, op, args)
	case func(context.Context) (json.RawMessage, error):
		return fn(ctx)
	}
	return nil, unavailable(msg)
}

func viaTurn(ctx context.Context, op string, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	if cx.Turn == nil {
		return nil, unavailable(op + " needs a live engine")
	}
	return cx.Turn(ctx, op, args)
}

func sessionGet(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	st, err := StoredStateIfSession(cx)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"state": st}
	if cx.Session != nil {
		out["seq"] = cx.Session.Seq()
	}
	return json.Marshal(out)
}

func StoredStateIfSession(cx *ControlCtx) (State, error) {
	if cx.Session == nil {
		return State{}, nil
	}
	return StoredState(cx.Session, cx.Conv)
}

func newSession(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	return applyMutate(ctx, cx, "session.new", args, func(st *State, a map[string]any) { st.Title = str(a, "title") })
}

func renameSession(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	return applyMutate(ctx, cx, "session.rename", args, func(st *State, a map[string]any) { st.Title = str(a, "title") })
}

// forkSession / clone read the source and append a control record describing
// the new lineage.
func forkSession(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	return applyMutate(ctx, cx, "session.fork", args, func(st *State, a map[string]any) {
		// Fork does not alter the source's fold; record only in the log.
	})
}

func exportSession(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	if cx.Session == nil {
		return nil, unavailable("session.export needs a session")
	}
	entries := cx.Session.Entries(cx.Conv)
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, map[string]any{
			"kind": e.Kind, "seq": e.Seq, "data": json.RawMessage(e.Data),
		})
	}
	return json.Marshal(map[string]any{"entries": out})
}

func importSession(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	return applyMutate(ctx, cx, "session.import", args, func(st *State, a map[string]any) {
		if arr, ok := a["entries"].([]any); ok {
			st.Imported += len(arr)
		}
	})
}

func contextStatus(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	if cx.Session == nil {
		return json.Marshal(map[string]any{"entries": 0, "seq": 0})
	}
	return json.Marshal(map[string]any{
		"entries": len(cx.Session.Entries(cx.Conv)), "seq": cx.Session.Seq(),
	})
}

// mcpList and hooksList read the configured sections from the effective config
// so an operator can discover what external extensions exist.
func mcpList(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	section, err := sectionOf(cx.ConfigPath, "mcp")
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"configured": section != nil, "mcp": section})
}

func hooksList(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	section, err := sectionOf(cx.ConfigPath, "hooks")
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"configured": section != nil, "hooks": section})
}

func sectionOf(path, key string) (map[string]any, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := toml.Unmarshal(b, &root); err != nil {
		return nil, err
	}
	m, _ := root[key].(map[string]any)
	return m, nil
}

func doctorRun(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
	return json.Marshal(map[string]any{
		"schema":       ControlSchema,
		"ops":          len(Ops()),
		"session":      cx.Session != nil,
		"capabilities": cx.Caps,
		"surface":      cx.Surface,
	})
}
