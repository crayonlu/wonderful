package wfcontrol

import (
	"context"
	"encoding/json"
	"os"
	"sort"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfprovider"
)

type entry struct {
	spec OpSpec
	fn   handler
}

type handler func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error)

// object builds a strict JSON schema object (additionalProperties: false).
func object(props string, required ...string) json.RawMessage {
	req, _ := json.Marshal(required)
	if required == nil {
		req = json.RawMessage(`[]`)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `},"required":` + string(req) + `,"additionalProperties":false}`)
}

func strProp(name string) string { return `"` + name + `":{"type":"string"}` }
func intProp(name string) string { return `"` + name + `":{"type":"integer"}` }

func joinProps(parts ...string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}

var genericResult = json.RawMessage(`{"type":"object","additionalProperties":true}`)

func buildCatalog() []entry {
	all := []Surface{SurfaceCLI, SurfaceSDK, SurfaceACP}
	mk := func(id, summary, owner string, mutates bool, cap Capability, args json.RawMessage, fn handler) entry {
		return entry{spec: OpSpec{
			ID: id, Summary: summary, ArgsSchema: args, ResultSchema: genericResult,
			Mutates: mutates, Capability: cap, Owner: owner, AvailableIn: all,
		}, fn: fn}
	}
	cat := []entry{
		// turn (owner 0102)
		mk("turn.submit", "Submit a prompt and run a turn", "0102", true, CapProcSpawn,
			object(joinProps(strProp("prompt"), strProp("model")), "prompt"),
			func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaTurn(ctx, "turn.submit", args, cx)
			}),
		mk("turn.steer", "Steer a running turn", "0102", true, CapProcSpawn,
			object(joinProps(strProp("text")), "text"),
			func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaTurn(ctx, "turn.steer", args, cx)
			}),
		mk("turn.follow_up", "Queue a follow-up for the next turn", "0102", true, CapProcSpawn,
			object(joinProps(strProp("text")), "text"),
			func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaTurn(ctx, "turn.follow_up", args, cx)
			}),
		mk("turn.interrupt", "Interrupt the current turn", "0102", true, CapNone,
			object(`"reason":{"type":"string"}`),
			func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaTurn(ctx, "turn.interrupt", args, cx)
			}),

		// session (owner 0105)
		mk("session.list", "List durable sessions", "0105", false, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				if cx.Session == nil {
					return json.Marshal(map[string]any{"sessions": []string{}})
				}
				return json.Marshal(map[string]any{"sessions": []string{sessionIDOf(cx)}})
			}),
		mk("session.get", "Get session metadata", "0105", false, CapNone,
			object(strProp("session")), sessionGet),
		mk("session.new", "Create a durable session", "0105", true, CapFSWrite,
			object(strProp("title")), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return newSession(ctx, args, cx)
			}),
		mk("session.resume", "Resume a durable session", "0105", false, CapFSWrite,
			object(strProp("session"), "session"), sessionGet),
		mk("session.fork", "Fork a session at a point", "0105", true, CapFSWrite,
			object(joinProps(strProp("session"), intProp("at_seq")), "session"), forkSession),
		mk("session.clone", "Clone a session", "0105", true, CapFSWrite,
			object(strProp("session")), forkSession),
		mk("session.rename", "Rename a session", "0105", true, CapFSWrite,
			object(joinProps(strProp("title")), "title"), renameSession),
		mk("session.delete", "Tombstone a session", "0105", true, CapFSWrite,
			object(strProp("session")), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "session.delete", args, func(st *State, a map[string]any) { st.Deleted = true })
			}),
		mk("session.export", "Export session entries as JSON", "0105", false, CapFSWrite,
			object(strProp("session")), exportSession),
		mk("session.import", "Import exported entries into a session", "0105", true, CapFSWrite,
			object(`"entries":{"type":"array"}`), importSession),

		// context (owner 0202 / 0201)
		mk("context.status", "Token and context waterline status", "0201", false, CapNone,
			object(""), contextStatus),
		mk("context.compact", "Compact the context now", "0202", true, CapNone,
			object(strProp("hint")), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				if cx.Compact == nil {
					return nil, unavailable("context.compact needs a live engine with a compactor")
				}
				return cx.Compact(ctx)
			}),

		// model (owner 0103)
		mk("model.list", "List configured models", "0103", false, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return json.Marshal(map[string]any{"models": availableModelsOf(cx)})
			}),
		mk("model.set", "Set the session model", "0103", true, CapNone,
			object(strProp("model"), "model"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "model.set", args, func(st *State, a map[string]any) { st.Model = str(a, "model") })
			}),
		mk("effort.set", "Set the reasoning effort", "0103", true, CapNone,
			object(strProp("effort"), "effort"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "effort.set", args, func(st *State, a map[string]any) { st.Effort = str(a, "effort") })
			}),
		mk("thinking.set", "Set the thinking budget mode", "0103", true, CapNone,
			object(strProp("thinking"), "thinking"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "thinking.set", args, func(st *State, a map[string]any) { st.Thinking = str(a, "thinking") })
			}),

		// plan (owner 0305)
		mk("plan.enter", "Enter plan mode", "0305", true, CapFSWrite,
			object(strProp("goal")), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				if cx.Plan == nil {
					return nil, unavailable("plan.enter needs a live plan gate")
				}
				return cx.Plan(ctx, "plan.enter", args)
			}),
		mk("plan.view", "View the current plan", "0305", false, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				if cx.Plan == nil {
					return json.Marshal(map[string]any{"plan": nil})
				}
				return cx.Plan(ctx, "plan.view", args)
			}),

		// memory (owner 0204 / 0203)
		mk("memory.search", "Search memory", "0204", false, CapNone,
			object(strProp("query"), "query"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Memory, "memory.search", args, "memory store not configured")
			}),
		mk("memory.add", "Write a memory topic", "0203", true, CapFSWrite,
			object(joinProps(strProp("title"), strProp("body")), "title", "body"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Memory, "memory.add", args, "memory store not configured")
			}),
		mk("memory.flush", "Flush memory index", "0203", true, CapFSWrite,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Memory, "memory.flush", args, "memory store not configured")
			}),

		// orchestration (owner 0403 / 0402)
		mk("goal.set", "Set a session goal", "0403", true, CapNone,
			object(strProp("goal"), "goal"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "goal.set", args, func(st *State, a map[string]any) { st.Goal, st.GoalState = str(a, "goal"), "active" })
			}),
		mk("goal.pause", "Pause the session goal", "0403", true, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "goal.pause", args, func(st *State, _ map[string]any) { st.GoalState = "paused" })
			}),
		mk("goal.resume", "Resume the session goal", "0403", true, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "goal.resume", args, func(st *State, _ map[string]any) { st.GoalState = "active" })
			}),
		mk("goal.clear", "Clear the session goal", "0403", true, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return applyMutate(ctx, cx, "goal.clear", args, func(st *State, _ map[string]any) { st.Goal, st.GoalState = "", "" })
			}),
		mk("schedule.add", "Add a scheduled rule", "0403", true, CapProcSpawn,
			object(joinProps(strProp("prompt"), strProp("every")), "prompt", "every"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Schedule, "schedule.add", args, "scheduler not configured")
			}),
		mk("schedule.list", "List scheduled rules", "0403", false, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Schedule, "schedule.list", args, "scheduler not configured")
			}),
		mk("schedule.remove", "Remove a scheduled rule", "0403", true, CapProcSpawn,
			object(strProp("id"), "id"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Schedule, "schedule.remove", args, "scheduler not configured")
			}),
		mk("workflow.run", "Run a workflow file", "0402", true, CapProcSpawn,
			object(strProp("path"), "path"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Workflow, "workflow.run", args, "workflow runner not configured")
			}),

		// extensions (owner 0206 / 0603 / 0601)
		mk("skill.list", "List discovered skills", "0206", false, CapFSWrite,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Skills, "skill.list", args, "skill source not configured")
			}),
		mk("mcp.list", "List configured MCP servers", "0603", false, CapNone,
			object(""), mcpList),
		mk("hooks.list", "List configured hooks", "0601", false, CapNone,
			object(""), hooksList),

		// diagnostics (owner 0001 / 0201)
		mk("doctor.run", "Run diagnostics", "0001", false, CapNone,
			object(""), doctorRun),
		mk("usage.get", "Token usage summary", "0201", false, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return viaSeam(ctx, cx.Usage, "usage.get", args, "usage ledger not configured")
			}),
		mk("cost.get", "Cost summary (token-only accounting by design)", "0201", false, CapNone,
			object(""), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return json.Marshal(map[string]any{
					"cost_micros": nil, "complete": false,
					"note": "wonderful accounts tokens only; cost is intentionally not computed",
				})
			}),

		// introspection (owner 0004)
		mk("op.list", "List the control operation catalogue", "0004", false, CapNone,
			object(`"surface":{"type":"string"}`), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				return json.Marshal(Ops())
			}),
		mk("op.describe", "Describe one operation", "0004", false, CapNone,
			object(strProp("op"), "op"), func(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error) {
				var a struct {
					Op string `json:"op"`
				}
				_ = json.Unmarshal(args, &a)
				s, ok := SpecOf(a.Op)
				if !ok {
					return nil, &wfcore.WFError{Code: CodeUnknownOp, Op: "op.describe", Msg: "unknown operation " + a.Op}
				}
				return json.Marshal(s)
			}),
	}
	sort.Slice(cat, func(i, j int) bool { return cat[i].spec.ID < cat[j].spec.ID })
	return cat
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// availableModelsOf resolves model.list through the host seam when attached,
// and otherwise through the same config/env catalogue so a zero-config host
// never pretends to succeed with an empty model list (0846).
func availableModelsOf(cx *ControlCtx) []string {
	if cx == nil {
		return []string{}
	}
	if cx.Models != nil {
		if models := cx.Models(); len(models) > 0 {
			return models
		}
	}
	sessionModel := ""
	if st, err := StoredStateIfSession(cx); err == nil {
		sessionModel = st.Model
	}
	out := wfprovider.AvailableModels(cx.ConfigPath, "", sessionModel, os.Getenv)
	if out == nil {
		return []string{}
	}
	return out
}
