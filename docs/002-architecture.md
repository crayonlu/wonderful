# 002 — Architecture

Status: accepted (target) · 2026-12-20. The bootstrap binary is a stub; this is the target the
issues build toward.

## Layers

```
┌──────────────────────────────────────────────────────────────────────┐
│ Frontends (consumers of the event stream, never peers of the engine)  │
│   wf-cli (headless: plain/json/stream-json)   wf-sdk (JSON-RPC)       │
│   wf-acp (Agent Client Protocol)                                      │
├──────────────────────────────────────────────────────────────────────┤
│ Orchestration                                                        │
│   wf-engine      turn engine (step/steer/follow-up/interrupt)         │
│   wf-subagent    fork/spawn/wait/send/stop/list, worktree isolation   │
│   wf-workflow    DAG fan-out + verifier over a restricted AST         │
│   wf-schedule    durable cron / background jobs / goal                │
├──────────────────────────────────────────────────────────────────────┤
│ Capability plugins (Go interfaces, package-init registered, user-toggled)  │
│   Provider · SessionStore · ContextEngine · MemoryStore · Tool       │
│   Hook · Sandbox · ApprovalPolicy · McpClient · TelemetrySink        │
│   SecretRedactor · PromptAssembler · SkillSource · RewindStore       │
├──────────────────────────────────────────────────────────────────────┤
│ Kernel (this is the only "core")                                     │
│   wf-core: plugin registry + inventory, typed event bus, message     │
│   model (invariants), config schema (validated), error codes,        │
│   cancellation tokens, capabilities (fs/net/proc handles)            │
└──────────────────────────────────────────────────────────────────────┘
```

The "kernel" is deliberately small: it defines *contracts and guarantees*, not capabilities. Every
capability, including all of the orchestration layer, is a plugin implementing a kernel interface. This
is the "everything is a plugin" half; the "everything is built-in" half is that all of these live in
this workspace and register through one package-level registry (`init()`).

**Scope**: this repo is core + extensions only; there is no UI layer here. A future external UI
plugin can consume `wf.event.v1` / `wf.control.v1` (see `docs/011-scope-and-boundaries.md`; the old
`ui.*` specs were moved to `issues/deferred/`).

## Plugin kinds (capability interfaces)

A plugin kind is a fixed, versioned Go interface. Implementations are built-in. Users enable/disable.

| Kind | Go interface (sketch) | Default impl(s) | Notes |
|---|---|---|---|
| Provider | `type Provider interface { Stream(ctx context.Context, req *LlmRequest) (*LlmStream, error) }` | `provider.goai` | One seam; goai covers all 13 wire families. |
| TurnEngine | `type TurnEngine interface { RunTurn(ctx context.Context, cx *TurnCtx) (*TurnOutcome, error) }` | `engine-default` | Steering/follow-up/interrupt semantics. |
| SessionStore | `type SessionStore interface { Append(SessionEvent) error; Replay() (*Projection, error) }` | `session-jsonl` | Append-only, replayable. |
| ContextEngine | `type Compactor interface{}; type TokenMeter interface{}; type PromptAssembler interface{}` | `context-4layer` | L0 spill/L1 prune/L2 summary/L3 handoff. |
| MemoryStore | `type MemoryStore interface { Search(...) ([]Hit, error); Propose(...) error }` | `memory-markdown-fts` | File truth + FTS index. |
| Tool | `type Tool interface { Schema() json.RawMessage; Invoke(ctx, args *Args) (*Result, error) }` | fs, shell, search, todo, web, ask | One plugin per tool family. |
| Hook | `type Hook interface { On(ctx context.Context, ev HookEvent) (HookOutcome, error) }` | `hooks-claude-compat` | Claude-compatible lifecycle. |
| Sandbox | `type Sandbox interface { Confine(cmd *exec.Cmd) error }` | macOS Seatbelt, Linux Landlock/bwrap | |
| ApprovalPolicy | `type ApprovalPolicy interface { Decide(action Action) Decision }` | yolo / ask | |
| McpClient | `type McpClient interface { ListTools() ([]Tool, error); Call(...) (any, error) }` | `mcp-stdio`, `mcp-http` | |
| TelemetrySink | `type TelemetrySink interface { Record(e Span) }` | `telemetry-sqlite` | Local only. |
| SecretRedactor | `type Redactor interface { Redact(s string) string }` | `redact-default` | Single choke point. |
| SkillSource | `type SkillSource interface { Discover() ([]Skill, error) }` | `skills-md` | Progressive disclosure. |
| RewindStore | `type RewindStore interface { Checkpoint() error; Restore(...) error }` | `rewind-shadowgit` | |
| SubagentRuntime | `type SubagentRuntime interface{}` | `subagent-inproc` | |
| WorkflowEngine | `type WorkflowEngine interface{}` | `workflow-dag` | Restricted AST, no eval. |
| Scheduler | `type Scheduler interface{}` | `schedule-cron` | |
| Interop | `type Interop interface{}` | `acp`, `sdk-jsonrpc` | |
| ControlInterface | `type ControlOp interface { Spec() OpSpec; Invoke(ctx context.Context, args json.RawMessage) (any, error) }` | `core.control` | Headless typed op catalog, `wf.control.v1` (0004) |
| CredentialStore | `type CredentialStore interface { Resolve(ctx, ref) (*SecretHandle, error); Refresh(ctx) error }` | `credentials.file` | 0600 atomic store; provider only sees the interface (0505) |

## Control interface — the only command surface of headless

headless has no user interaction, so it has no slash commands. The engine's programmable control
surface is `wf.control.v1`: a discoverable, schema-checked, snapshot-verified typed operation
catalog (`op id + structured args → structured result / structured error`, issue 0004).
CLI verbs, the JSON-RPC SDK and ACP all call the same `dispatch`.
A UI (out of scope here, future external plugin) would render a menu and map a `/name` alias to an
op; that binding defines no semantics and never enters the headless input path
(`wf run --prompt "/compact"` treats `/compact` as plain text).

| | UI (future external plugin; out of scope) | Non-interactive layer (`core.control`, 0004) |
|---|---|---|
| Form | text `/name args` + menu | `OpSpec` + JSON Schema + `dispatch` |
| Source | plugin | built-in `ControlOp` plugins |
| Role | input parsing & display only | the single source of semantics; CLI/SDK/ACP share it |

## Message & session model (invariants are types)

The validated projection the model sees is:

```go
type Conversation struct {
    System SystemPrompt // frozen prefix, cache-stable
    Turns  []Turn       // validated: every ToolCall has a ToolResult
}
type Item interface{ isItem() } // sealed: User | Assistant | ToolCall | ToolResult | Summary
```

Invariants enforced at construction and at replay:
- **Pairing**: every `ToolCall(id)` has exactly one `ToolResult(id)` in the same turn; an errored
  tool still yields a `ToolResult` (never an orphan call). Verified by `AC` in issues 0101/0301.
- **Prefix stability**: `system` bytes are identical pre/post compaction; compaction inserts a
  `Summary` after the first retained user turn and drops the pruned middle. (issue 0202)
- **Replay determinism**: `replay(log) == the messages that were actually sent`, byte-for-byte,
  for a session produced by the same binary + config. (issue 0105)
- **Generation tagging**: streaming deltas carry a turn generation; stale deltas are dropped by
  consumers, never fused into a new turn. (issue 0104)

## Event model

Three event domains, all typed Go sealed-interface variants (not strings):

- **SessionEvent** — durable, appended to the log. Example: `UserTurnAdded`, `ToolCallRecorded`,
  `ToolResultRecorded`, `CompactionApplied{summary, first_kept}`, `Rewind{to}`, `GoalUpdated`.
- **AgentEvent** — live, observed by frontends. Example: `StepStarted`, `TextDelta{gen}`, `ToolStarted`,
  `ToolFinished{ok}`, `TurnFinished{reason}`, `Error{coded}`.
- **CapabilityEvent** — policy/adapters attached to a seam without importing the engine, e.g.
  `fs/read`, `tools/pre`, `telemetry/span`.

The headless contract (`stream-json`) is a stable serialization of `AgentEvent` + terminal
`RunResult`; its schema is versioned (`wf.event.v1`).

## Error codes

Stable `WFxxxx` codes with an actionable message and a docs anchor. Categories: config (`WF1xxx`),
provider (`WF2xxx`), tool (`WF3xxx`), context/compact (`WF4xxx`), subagent/workflow (`WF5xxx`),
sandbox/approval (`WF6xxx`), session/replay (`WF7xxx`), interop (`WF8xxx`), engine/turn (`WF9xxx`). Retry classification is
a single function shared by all callers (issue 0103).

## Target package map

Bootstrap ships one module (`github.com/crayonlu/wonderful`) with `cmd/wf` + `internal/wf`. The target split (created as issues land):

```
internal/
  wfcore        # kernel: registry, inventory, events, message model, config, errors
  wfcore/message # 0101: canonical Message/Conversation, TurnBuilder, Project, Codec
  wfcredentials # 0505: CredentialStore strategies (env/file) + SecretHandle
  wftool        # 0301: ToolRegistry pipeline + tool.registry plugin
  wfshell       # 0303: shell/jobs plugin
  wfsearch      # 0304: grep/glob/list_dir/fuzzy plugin
  wfplan        # 0305: todo state + plan Gate/Guard
  wfask         # 0306: ask_user headless/interactive primitive
  wfprovider    # universal Provider over goai (13 wire families)
  wfengine      # default TurnEngine (storage-first via wfcore.TurnLog)
  wfdurable     # 0105: durable core — atomic commits, entries/documents/submissions, SQLite
  wfsession     # session header + replay guard; storage backend plugins
  wfcontext     # TokenMeter, Compactor (4-layer), PromptAssembler
  wfmemory      # MemoryStore + FTS index
  wfweb         # 0307/0309: web_fetch + generic web_search
  wfoutput      # 0308: output shaping (spill/head-tail/recall)
  wftools       # Tool impls (fs, shell, search, todo, ask, web)
  wfsubagent    # SubagentRuntime
  wfworkflow    # WorkflowEngine (restricted AST)
  wfhooks       # Hook impls
  wfsandbox     # Sandbox impls (seatbelt/landlock/bwrap)
  wfapproval    # ApprovalPolicy impls
  wfmcp         # McpClient impls
  wfschedule    # Scheduler + jobs + goal
  wftelemetry   # TelemetrySink
  wfinterop     # headless stream-json, sdk-jsonrpc, acp
  cmd/wf        # `wf` binary (thin)
  # no wf-tui: UI is out of this repo's scope (docs/011); a future external plugin
```

## Dependency rule

Dependencies point inward: `wf-cli`/frontends → orchestration → capability plugins → `wf-core`.
`wf-core` depends on nothing harness-specific. Capability plugins never import the engine; they
communicate through `wf-core` interfaces and events. This is what makes the plugin set swappable without
a privileged core.
