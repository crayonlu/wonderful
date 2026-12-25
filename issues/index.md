# Backlog — one plugin, one issue

> Filed on GitHub: <https://github.com/crayonlu/wonderful/issues> — 49 active issues + 2 deferred (2026-12-26).
> GitHub issue numbers are creation order, not file ids (e.g. #40 = `0802`); the issue title starts with the file id.

Every row is a spec (`issues/NNNN-*.md`) per `docs/004-spec-driven-development.md`. Status is tracked
per issue; milestone gates are in `docs/008-roadmap.md`; the "done" bar is `docs/006-sota-scorecard.md`.

Conventions: `depends-on` lists hard predecessors; a `—` means none. `refs` points at the primary
reference files an author must read (more in `docs/007-references.md`). Plugin ids are the config
keys (`kind.name`).

## Kernel & platform (0xxx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0001 | `core.registry` | Plugin registry & package-level registry (init()) lifecycle | M1 | — | dsh `docs/architecture.md`, `docs/capability-seams.md` |
| 0002 | `core.config` | Config system: schema, sources, presets, validation | M1 | 0001 | grok `crates/codegen/xai-grok-config*`, pi `core/config.ts` |
| 0003 | `core.telemetry` | Telemetry & observability (local sqlite + OTel adapter) | M6 | 0001 | grok `xai-grok-otel`, pi `packages/telemetry` |
| 0004 | `core.control` | Headless control interface: typed operations (`wf.control.v1`) | M1 | 0102, 0105 | pi RPC `RpcCommand` union, dsh SDK protocol |

## Runtime spine (01xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0101 | `core.message` | Message model & invariants | M1 | 0001 | pi `packages/agent/src/types.ts`, dsh `subsystems/core.md` |
| 0102 | `engine.default` | Turn engine: step/steer/follow-up/interrupt/guard | M1 | 0101,0103 | pi `packages/agent/src/agent-loop.ts`; grok `xai-grok-agent` |
| 0103 | `provider.goai` | 统一 Provider 适配：goai 之上 13 wire family / 25+ 厂商 | M1 | 0101 | goai ADR 0004; pi `KnownApi`; grok `xai-grok-models` |
| 0104 | `core.events` | Event bus & streaming (typed lifecycle events) | M1 | 0101 | dsh `docs/event-producer-consumer.md`; pi `core/event-bus.ts` |
| 0105 | `core.durable` / `session.sqlite` | Storage-first durable core: atomic commits, entries/documents/submissions, SQLite, crash recovery | M1 | 0101 | pi-durable spec §1/§2; dsh `persistence.md`; cca `04i-session-storage-resume.md` |

## Context & memory (02xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0201 | `context.tokens` | Token meter & usage accounting | M2 | 0103 | pi `core/cache-stats.ts`; grok compaction crates |
| 0202 | `context.compact` | Compaction: L0 spill→L1 prune→L2 summary→L3 handoff | M2 | 0201,0105 | cca `04f-context-management.md`; grok `xai-compaction-transcript`; pi `core/compaction/` |
| 0203 | `memory.markdown-fts` | Memory store: file truth + FTS index + inbox proposals | M2 | 0105 | cca `04-agent-memory.md`; grok `xai-grok-memory`; pi `core/tools/` memory |
| 0204 | `memory.search` | Session & memory search (FTS5, ranking, reindex) | M2 | 0203 | grok `xai-grok-memory`; pi-go docs/16 AC-C5 |
| 0205 | `context.prompt` | System-prompt assembly & prefix stability | M2 | 0103 | cca `04g-prompt-management.md`; pi `core/prompt-templates.ts` |
| 0206 | `skills.md` | Skills: SKILL.md discovery & progressive disclosure | M2 | 0205 | cca `04c-skills-implementation.md`; grok skills |
| 0207 | `attach.image` | Attachments & image input | M2 | 0101 | pi `core/` image refs; grok `xai-grok-image` |

## Tools (03xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0301 | `tool.registry` | Tool registry & execution pipeline (schema/validate/parallel/order/repair) | M3 | 0102,0104 | dsh `docs/tool-execution-pipeline.md`; cca `04b-tool-call-implementation.md` |
| 0302 | `tool.fs` | read/write/edit with layered edit tiers | M3 | 0301 | cca `04b`; pi `core/tools/`; grok `xai-file-utils`, `xai-fast-worktree` |
| 0303 | `tool.shell` | Shell execution: foreground→background jobs, process groups, spill | M3 | 0301,0502 | grok `xai-grok-*` shell; pi `core/bash-executor.ts` |
| 0304 | `tool.search` | glob / grep / list_dir | M3 | 0301 | grok `xai-fuzzy-file-search`, `xai-gix-status`; pi tools |
| 0305 | `tool.todo` | Todo & plan tools | M3 | 0301 | dsh `subsystems/todo.md`, `plan.md`; pi |
| 0306 | `tool.ask` | ask_user / interaction primitive | M3 | 0301,0104 | pi `core/` interaction; grok |
| 0307 | `tool.web` | web_fetch: SSRF-guarded fetch, HTML→markdown, cache | M3 | 0301,0502 | grok `web_fetch` ssrf/cache; cca `WebFetchTool`; dsh `web.md` (anti-pattern) |
| 0308 | `tool.output` | Output shaping: spill, head/tail view, recall token | M3 | 0301 | pi-go docs/16 AC on spill; pi spill |
| 0309 | `tool.web` | web_search: generic config-driven provider (`search.http`) | M3 | 0301,0307 | Tavily/Brave/Exa/SerpAPI/Bing/SearXNG response shapes; grok `web_search` |
| 0310 | `tool.codemode` | code mode: model-written JS over injected tools, nested results stay out of context | M3 | 0301 | pi `packages/codemode`; goja |
| 0311 | `env.ssh` | remote execution: one pinned host, single-argument command, optional remote wrapper | M3 | 0301 | pi `packages/env` (`ssh.ts`); grok computer-hub |

## Multi-agent & orchestration (04xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0401 | `subagent.inproc` | Subagent runtime: spawn/wait/send/stop/list, worktree isolation, concurrency | M4 | 0102,0301 | grok `xai-fast-worktree`; cca `04h-multi-agent.md`; dsh `subagent` |
| 0402 | `workflow.dag` | Workflow engine: restricted-AST DAG fan-out + verifier | M4 | 0401 | grok workflow crates/rhai; dsh `workflow` |
| 0403 | `schedule.cron` | Scheduler / background jobs / goal long-run | M4 | 0105 | grok `/loop`, goal; dsh `schedule`, `goal` |
| 0404 | `continue` | Cross-session continuation (resume scoring) | M4 | 0105,0202 | pi-go `docs/06-continue-command-design.md` |
| 0405 | `team.taskboard` | Team task board (shared CAS task board) | M4 | 0401 | dsh `packages/team/agent-team/src/task-board.ts` |

## Safety, state & recovery (05xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0501 | `approval.policy` | Approvals: yolo/ask, policy decisions | M5 | 0301 | grok approvals; cca `04e-sandbox-implementation.md` |
| 0502 | `sandbox.default` | Sandbox: Seatbelt / Landlock / bwrap, fs+net confinement | M5 | 0303 | grok sandbox; cca `04e`; dsh `sandbox` |
| 0503 | `rewind.shadowgit` | Rewind / checkpoint: shadow-git file restore + side-effect disclosure | M5 | 0105,0302 | grok `/rewind`; pi-go rewind AC |
| 0504 | `redact.default` | Secret redaction at single choke point | M5 | 0301,0308 | pi-go docs/16 AC-H-09; grok redaction |
| 0505 | `credentials.file` | Credentials / auth storage (write-only, user-only) | M5 | 0002 | dsh credentials; grok `xai-grok-auth` |

## Extensibility & interop (06xx/07xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0601 | `hooks.claude-compat` | Hooks: Claude-compatible lifecycle, fail-open, chained updatedInput | M5 | 0102,0301 | cca `hooks`; pi `core/hooks`; grok `xai-grok-hooks` |
| 0602 | `core.policy` | Managed policy, project trust & enterprise controls | M5 | 0002 | grok `xai-grok-config*` MDM; cca trust |
| 0603 | `mcp.client` | MCP client: stdio+http, reconnect, tool injection | M5 | 0301 | cca `04d-mcp-implementation.md`; grok `xai-grok-mcp`; pi `packages/mcp` |
| 0604 | `mcp.oauth` | MCP OAuth 2.1: discovery, DCR, PKCE, refresh (follow-up to 0603) | M3 | 0603,0005 | pi `packages/mcp/src/oauth/*`; RFC 9728/8414/7591/7636 |
| 0701 | `interop.headless` | Headless contract: plain/json/stream-json, exit codes, RunResult | M1 | 0104 | grok `-p`; pi rpc |
| 0702 | `interop.acp-sdk` | ACP server + JSON-RPC SDK | M5 | 0102,0701 | dsh `acp`, `sdk`; grok `xai-acp-lib` |

## Deferred — out-of-core (not in gate)

> Scope decision 2026-12-20 (`docs/011-scope-and-boundaries.md`): this repo is core + extensions only,
> no UI. These two specs are kept as reference for a future **external UI plugin** and do NOT count
> toward the SOTA gate.

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0801 | `ui.tui` | TUI (deferred, out-of-core) | — | 0701 | grok TUI crates; pi `packages/tui` |
| 0802 | `ui.commands` | TUI slash commands & palette (deferred, out-of-core) | — | 0801, 0004 | grok slash; pi |

## Quality & process (09xx/10xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0901 | `testkit` | Test harness: fake provider SSE, PTY e2e, fault injection, replay fixtures | M1 (spine) | — | pi-go `docs/11-e2e-testing.md` |
| 0902 | `docs.lint` | Docs & citation lint; issue-spec lint | M1 | — | this repo's `scripts/` |
| 1001 | `release` | Release engineering: pinned toolchain, static binary, signing | M6 | — | grok `rust-toolchain.toml`, release |
| 1002 | `bench` | Benchmark & reference-comparison harness | M6 | 0901 | `docs/005`, `scripts/bench.sh` |
| 0106 | `provider.goai` | 13 wire family adapters & fixtures (follow-up to 0103) | M2 | 0103, 0901 | goai `provider/*` |

## Extensibility (11xx)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 1101 | *(cross-cutting)* | Plugin system: on-demand tool retrieval, permission declarations, config-driven loading, discovery, external-plugin decision | M3 | 0001, 0301, 0603 | Claude Code ToolSearch/settings; grok `xai-grok-mcp`; pi `packages/mcp` |
