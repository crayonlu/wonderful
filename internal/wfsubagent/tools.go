package wfsubagent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type funcTool struct {
	name   string
	desc   string
	schema string
	run    func(ctx context.Context, args json.RawMessage) (string, error)
}

func (t funcTool) Schema() json.RawMessage { return json.RawMessage(t.schema) }
func (t funcTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (t funcTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (t funcTool) IsReadOnly() bool                          { return false }
func (t funcTool) RequiresUserInteraction() bool             { return false }

// Description exposes the tool's summary to the registry catalog and search_tools.
func (t funcTool) Description() string { return t.desc }
func (t funcTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	out, err := t.run(ctx, args)
	if err != nil {
		return &wfcore.ToolResult{Content: err.Error(), IsError: true}, nil
	}
	return &wfcore.ToolResult{Content: out}, nil
}

// NewTools returns the five subagent tools bound to one Runtime.
func NewTools(r *Runtime) map[string]wfcore.Tool {
	return map[string]wfcore.Tool{
		"spawn_task": funcTool{name: "spawn_task", desc: "Spawn a child subagent with its own prompt and budget. Input: prompt, optional kind, name, worktree, timeout_ms, max_tokens.", schema: spawnSchema, run: func(ctx context.Context, args json.RawMessage) (string, error) {
			var a struct {
				Kind      string `json:"kind"`
				Prompt    string `json:"prompt"`
				Parent    string `json:"parent"`
				Name      string `json:"name"`
				Worktree  bool   `json:"worktree"`
				MaxTokens int    `json:"max_tokens"`
				TimeoutMS int    `json:"timeout_ms"`
				Backend   string `json:"backend"`
				Depth     int    `json:"depth"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return "", err
			}
			if a.Parent == "" {
				a.Parent = "root"
			}
			id, err := r.Spawn(ctx, SpawnReq{
				Kind: Kind(a.Kind), Prompt: a.Prompt, Parent: a.Parent, Name: a.Name,
				Worktree: a.Worktree, MaxTokens: a.MaxTokens,
				Timeout: time.Duration(a.TimeoutMS) * time.Millisecond, Backend: Backend(a.Backend), Depth: a.Depth,
			})
			if err != nil {
				return "", err
			}
			b, _ := json.Marshal(map[string]string{"id": id})
			return string(b), nil
		}},
		"wait_task": funcTool{name: "wait_task", desc: "Wait for subagent ids to finish and return their outputs. Input: ids.", schema: waitSchema, run: func(ctx context.Context, args json.RawMessage) (string, error) {
			var a struct {
				IDs []string `json:"ids"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return "", err
			}
			res, err := r.Wait(ctx, a.IDs...)
			if err != nil {
				return "", err
			}
			out := make([]map[string]any, len(a.IDs))
			for i := range a.IDs {
				out[i] = map[string]any{"id": a.IDs[i], "output": res[i].Output,
					"stop_reason": res[i].StopReason, "usage": res[i].Usage}
			}
			b, _ := json.Marshal(map[string]any{"results": out})
			return string(b), nil
		}},
		"send_task": funcTool{name: "send_task", desc: "Send a follow-up message to a running subagent. Input: id, message.", schema: sendSchema, run: func(ctx context.Context, args json.RawMessage) (string, error) {
			var a struct {
				ID      string `json:"id"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return "", err
			}
			if err := r.Send(ctx, a.ID, a.Message); err != nil {
				return "", err
			}
			return `{"ok":true}`, nil
		}},
		"stop_task": funcTool{name: "stop_task", desc: "Stop a running subagent. Input: id.", schema: stopSchema, run: func(ctx context.Context, args json.RawMessage) (string, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return "", err
			}
			if err := r.Stop(a.ID); err != nil {
				return "", err
			}
			return `{"ok":true}`, nil
		}},
		"list_tasks": funcTool{name: "list_tasks", desc: "List subagents owned by this runtime with their status.", schema: listSchema, run: func(ctx context.Context, args json.RawMessage) (string, error) {
			b, err := json.Marshal(r.List())
			return string(b), err
		}},
	}
}

const spawnSchema = `{"type":"object","properties":{
 "kind":{"type":"string","enum":["explore","plan","general"]},
 "prompt":{"type":"string"},
 "parent":{"type":"string"},
 "name":{"type":"string"},
 "worktree":{"type":"boolean"},
 "max_tokens":{"type":"integer","minimum":0},
 "timeout_ms":{"type":"integer","minimum":0},
 "backend":{"type":"string","enum":["inproc","acp","sdk"]},
 "depth":{"type":"integer","minimum":0}
},"required":["prompt"],"additionalProperties":false}`

const waitSchema = `{"type":"object","properties":{"ids":{"type":"array","items":{"type":"string"}}},"required":["ids"],"additionalProperties":false}`
const sendSchema = `{"type":"object","properties":{"id":{"type":"string"},"message":{"type":"string"}},"required":["id","message"],"additionalProperties":false}`
const stopSchema = `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`
const listSchema = `{"type":"object","properties":{},"additionalProperties":false}`
