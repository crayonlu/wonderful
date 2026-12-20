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
│ Capability plugins (trait impls, link-time registered, user-toggled)  │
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
capability, including all of the orchestration layer, is a plugin implementing a kernel trait. This
is the "everything is a plugin" half; the "everything is built-in" half is that all of these live in
this workspace and register through one link-time inventory.

**Scope**: this repo is core + extensions only; there is no UI layer here. A future external UI
plugin can consume `wf.event.v1` / `wf.control.v1` (see `docs/011-scope-and-boundaries.md`; the old
`ui.*` specs were moved to `issues/deferred/`).

## Plugin kinds (capability traits)

A plugin kind is a fixed, versioned trait. Implementations are built-in. Users enable/disable.

| Kind | Trait (sketch) | Default impl(s) | Notes |
|---|---|---|---|
| Provider | `trait Provider { async fn stream(&self, req) -> Stream; }` | `provider-openai`, `provider-anthropic` | One seam for all wire protocols. |
| TurnEngine | `trait TurnEngine { async fn run_turn(&self, ctx) -> Outcome; }` | `engine-default` | Steering/follow-up/interrupt semantics. |
| SessionStore | `trait SessionStore { fn append(&mut self, ev: SessionEvent); fn replay(&self) -> Projection; }` | `session-jsonl` | Append-only, replayable. |
| ContextEngine | `trait Compactor`, `trait TokenMeter`, `trait PromptAssembler` | `context-4layer` | L0 spill/L1 prune/L2 summary/L3 handoff. |
| MemoryStore | `trait MemoryStore { fn search(...) ; fn propose(...); }` | `memory-markdown-fts` | File truth + FTS index. |
| Tool | `trait Tool { fn schema(); async fn invoke(); }` | fs, shell, search, todo, web, ask | One plugin per tool family. |
| Hook | `trait Hook { async fn on(&self, ev: HookEvent) -> HookOutcome; }` | `hooks-claude-compat` | Claude-compatible lifecycle. |
| Sandbox | `trait Sandbox { fn confine(&self, cmd) -> Confined; }` | macOS Seatbelt, Linux Landlock/bwrap | |
| ApprovalPolicy | `trait ApprovalPolicy { fn decide(&self, action) -> Decision; }` | yolo / ask | |
| McpClient | `trait McpClient { fn list_tools(); fn call(); }` | `mcp-stdio`, `mcp-http` | |
| TelemetrySink | `trait TelemetrySink { fn record(&self, e: Span); }` | `telemetry-sqlite` | Local only. |
| SecretRedactor | `trait Redactor { fn redact(&self, s) -> String; }` | `redact-default` | Single choke point. |
| SkillSource | `trait SkillSource { fn discover(); }` | `skills-md` | Progressive disclosure. |
| RewindStore | `trait RewindStore { fn checkpoint(); fn restore(); }` | `rewind-shadowgit` | |
| SubagentRuntime | `trait SubagentRuntime` | `subagent-inproc` | |
| WorkflowEngine | `trait WorkflowEngine` | `workflow-dag` | Restricted AST, no eval. |
| Scheduler | `trait Scheduler` | `schedule-cron` | |
| Interop | `trait Interop` | `acp`, `sdk-jsonrpc` | |
| ControlInterface | `trait ControlOp { fn spec() -> OpSpec; async fn invoke(..) }` | `core.control` | Headless typed op catalog, `wf.control.v1` (0004) |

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

```
struct Conversation {
    system: SystemPrompt,          // frozen prefix, cache-stable
    turns: Vec<Turn>,              // validated: every ToolCall has a ToolResult
}
enum Item { User{..}, Assistant{..}, ToolCall{..}, ToolResult{..}, Summary{..} }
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

Three event domains, all typed Rust enums (not strings):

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
sandbox/approval (`WF6xxx`), session/replay (`WF7xxx`), interop (`WF8xxx`). Retry classification is
a single function shared by all callers (issue 0103).

## Target crate map

Bootstrap ships one crate (`crates/wonderful`). The target split (created as issues land):

```
crates/
  wf-core         # kernel: registry, inventory, events, message model, config, errors
  wf-provider     # Provider impls (openai-chat, openai-responses, anthropic)
  wf-engine       # default TurnEngine
  wf-session      # SessionStore (jsonl + replay + migrations)
  wf-context      # TokenMeter, Compactor (4-layer), PromptAssembler
  wf-memory       # MemoryStore + FTS index
  wf-tools        # Tool impls (fs, shell, search, todo, ask, web)
  wf-subagent     # SubagentRuntime
  wf-workflow     # WorkflowEngine (restricted AST)
  wf-hooks        # Hook impls
  wf-sandbox      # Sandbox impls (seatbelt/landlock/bwrap)
  wf-approval     # ApprovalPolicy impls
  wf-mcp          # McpClient impls
  wf-schedule     # Scheduler + jobs + goal
  wf-telemetry    # TelemetrySink
  wf-interop      # headless stream-json, sdk-jsonrpc, acp
  wf-cli          # `wf` binary (thin)
  # no wf-tui: UI is out of this repo's scope (docs/011); a future external plugin
```

## Dependency rule

Dependencies point inward: `wf-cli`/frontends → orchestration → capability plugins → `wf-core`.
`wf-core` depends on nothing harness-specific. Capability plugins never import the engine; they
communicate through `wf-core` traits and events. This is what makes the plugin set swappable without
a privileged core.
