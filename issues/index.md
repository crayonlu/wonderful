# Backlog — one plugin, one issue

> Filed on GitHub: <https://github.com/crayonlu/wonderful/issues> — 80 active issues + 2 deferred (2026-12-27).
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
| 0801 | `ui.tui` | TUI early reference design (superseded by M7 `0803`–`0833` implementation specs) | — | 0701 | grok TUI crates; pi `packages/tui` |
| 0802 | `ui.commands` | TUI slash early reference design (superseded by M7 `0829` which maps to `core.control`) | — | 0801, 0004 | grok slash; pi |


## Server & UI (08xx, M7 — C/S architecture & decoupled TUI)

> Scope update 2026-12-27 (`docs/011` + ADR 0007–0010): 用户批准启动 UI 开发，选择 TUI 优先、GUI 未来平级接入。
> 已同步到 GitHub Issues **#48–#78**（milestone `M7 Server and UI`）。
> Core（`internal/` 与 `wf`）保持零 UI 且不计这些项进 `docs/006` SOTA gate；Server 与 TUI 各自独立 `go.mod`，M7 门禁见 `docs/008`。

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0803 | `server.wire` | C/S wire contract: JSON-RPC 2.0 + ACP v1 subset + `_` extensions & length-prefixed frames | M7 | — | grok leader `protocol.rs`; ACP extensibility |
| 0804 | `server.arch` | Module boundaries & import-graph gate (`server/` and `tui/` separate modules) | M7 | — | pi `packages/tui`; ADR 0007 |
| 0805 | `tui.toolkit` | TUI stack foundation: bubbletea v2 / lipgloss v2 / bubbles v2, Theme, CJK width safety | M7 | 0804 | grok theme; pi `pi-tui`; ADR 0009 |
| 0806 | `core.runtime-scope` | Per-session runtime Scope context (remove process-global env cross-talk) | M7 | — | ADR 0010; grok leader |
| 0807 | `core.turn-driver` | Persistent Session Runtime & `TurnDriver` seam (multi-turn, steer, interrupt, compact) | M7 | 0806 | pi RPC; grok leader |
| 0808 | `core.ask-bridge` | Remote `ask_user` Handler explicit seam for NeedsInput | M7 | 0806, 0807 | grok leader interactions; dsh sdk |
| 0809 | `core.approval-bridge` | Per-session approval seam + ACP `session/request_permission` mapping | M7 | 0806, 0807 | ACP tool-calls permission; `wfapproval` |
| 0810 | `server.event-hub` | EventHub fan-out, replay/live isolation, seq catch-up & slow-consumer lag | M7 | 0803, 0807 | grok leader `server.rs` load buffering |
| 0811 | `server.transport` | Unix socket transport, flock single-instance, 0700/0600 & token/UID auth | M7 | 0803 | grok leader `lock.rs`/`protocol.rs` |
| 0812 | `server.roster` | Global session registry & 6-state roster merge state machine | M7 | 0807, 0808, 0809, 0810 | grok `roster.rs`; `dashboard/state.rs` |
| 0813 | `server.session-lifecycle` | Session lifecycle (new/load/resume/close/delete), disconnect & ownership | M7 | 0807, 0810, 0811, 0812 | ACP session-setup; grok dashboard |
| 0814 | `server.interactions` | Shared multi-client interactions, first-answer-wins & resolved broadcast | M7 | 0808, 0809, 0810 | grok `server.rs` shared modals |
| 0815 | `server.subagents` | Subagent ACP `subagent_update` bridge & late-attach route backfill | M7 | 0810, 0813 | ACP subagents; grok `server.rs` |
| 0816 | `server.workspace-store` | Dashboard workspace metadata SQLite store (pin/rank/capacity/safe open) | M7 | 0804 | grok `xai-grok-dashboard-store` |
| 0817 | `server.control-bridge` | `wf.control.v1` bridge (`_com.wonderful/op/call`) & per-session capability checks | M7 | 0803, 0807, 0813 | dsh sdk protocol; pi RPC |
| 0818 | `server.daemon-lifecycle` | Connect-or-spawn, idle reap, graceful drain upgrade & zombie reclaim | M7 | 0811, 0813 | grok leader `mod.rs`/`protocol.rs` |
| 0819 | `tui.client-transport` | TUI protocol client, auto-reconnect & generation isolation | M7 | 0804, 0805 | grok `leader_bridge.rs`; pi rpc |
| 0820 | `tui.reducer` | Pure-function state reducer & multi-session transcript model | M7 | 0805, 0819 | ACP tool_call_update rules |
| 0821 | `tui.transcript-view` | Transcript detail view, virtualized viewport & key priority | M7 | 0820 | grok keyboard docs; pi `pi-tui` |
| 0822 | `tui.dashboard-view` | Agent Dashboard list view (grouping, fold rules, pin, search) | M7 | 0820 | grok `23-dashboard.md` |
| 0823 | `tui.dashboard-ux` | Dashboard peek panel, detail switching, Esc ladder & row actions | M7 | 0822, 0824 | grok `23-dashboard.md` key table |
| 0824 | `tui.prompt-interaction` | Multi-line prompt, per-session draft & permission/ask_user modals | M7 | 0808, 0809, 0814, 0820 | ACP permission security; pi editor |
| 0825 | `tui.inline-diff` | Inline diff (ACP `diff` content producer + DiffHunk rendering & timeout) | M7 | 0807, 0820, 0821 | grok `xai-grok-pager-diff`; ACP tool-calls |
| 0826 | `tui.plan-approval` | Plan preview & review modal (Preview/Prompt/Commenting, empty-plan fallback) | M7 | 0814, 0824 | grok `plan_approval_view.rs` |
| 0827 | `tui.rewind-view` | Rewind checkpoint UI & explicit server Rewind seam | M7 | 0807, 0820 | grok `rewind.rs`; `wfrewind.Store` |
| 0828 | `tui.theme-status-keys` | Theme quantization, configurable status bar & Simple/Vim keymap contexts | M7 | 0805, 0820, 0821 | grok theme / status-line / keyboard docs |
| 0829 | `tui.commands` | TUI slash command palette & `@` file completion (via `core.control`) | M7 | 0817, 0821 | grok slash; pi `autocomplete.ts`/`fuzzy.ts` |
| 0830 | `tui.subagent-panel` | Subagent cards & read-only child session view | M7 | 0815, 0820, 0821 | ACP subagents; grok `16-subagents.md` |
| 0831 | `testkit.cs` | C/S & TUI PTY harness, virtual screen grid & chaos fault matrix | M7 | 0803, 0805, 0811, 0819 | grok `xai-grok-pager-pty-harness` |
| 0832 | `bench.cs` | Server & TUI performance budgets & benchmark JSON evidence | M7 | 0831, 0821, 0810, 0813 | 1002 bench rules; `docs/005` |
| 0833 | `release.cs` | Server/TUI packaging, CI matrix & `verify-m7.sh` E2E delivery gate | M7 | 0804, 0818, 0831, 0832 | 1001 release; grok PTY harness |

## Harness Full-Stack SOTA Polish (0834–0838, M8)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0834 | `server.event-fidelity` | Full-fidelity live & replay ACP projection (thinking, streaming tool output, compaction, errors) | M8 | 0810, 0813, 0820 | ACP v1 tool-calls; `internal/wfshell` |
| 0835 | `server.status-telemetry` | `TurnDriver.ContextUsage` seam, zero-subprocess `.git/HEAD` branch & status bar alarm | M8 | 0807, 0812, 0828 | `tui/status`; `specs/server/roster-entry.schema.json` |
| 0836 | `tui.live-turn-control` | Live turn steer (`Enter`), follow-up queue (`Ctrl+J`) & `Ctrl+X` interrupt in session view | M8 | 0813, 0824, 0828 | `server/app/rpc_session.go`; `0102` |
| 0837 | `tui.op-feedback` | Decode `_com.wonderful/op/call` results into readable transcript notices & live header sync | M8 | 0817, 0829 | `server/app/control.go`; `0829` |
| 0838 | `tui.ergonomics-and-cli` | Mouse wheel scroll, bracketed paste collapse, safe `Ctrl+C` ladder & `wf tui` launcher | M8 | 0805, 0824, 0828, 0833 | `tui/prompt`; `internal/wfcli/server.go` |

## Real-World Usability & Daily-Driver Closure (0839–0847, M9)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0839 | `provider.zero-config-and-init` | Zero-config env provider auto-discovery (7 vendors) & `wf init` onboarding wizard | M9 | 0002, 0103, 0505 | `internal/wfprovider/config.go`; `internal/wfconfig` |
| 0840 | `tui.zero-friction-start` | Fix empty-dashboard `n`/typing dead-end, CLI `--new`/`--resume`/[prompt] & `WF2001` setup hint | M9 | 0822, 0823, 0831, 0839 | `tui/app/dashboard_ctl.go`; `tui/cmd/wf-tui/main.go` |
| 0841 | `tui.interactive-pickers` | Interactive fuzzy `/model` & `/effort` picker modals | M9 | 0829, 0837 | `tui/app/modal_chrome.go`; `internal/wfcontrol` |
| 0842 | `tui.session-power-tools` | In-session search (`Ctrl+F`), expand/collapse all tool cards (`Ctrl+O`) & `/copy` last reply | M9 | 0821, 0825, 0828 | `tui/transcript`; `tui/reducer` |
| 0843 | `release.install-and-reliability` | One-command 3-binary `Makefile`/`scripts/install.sh`, fix `wfshell` CI flake & cold-start smoke | M9 | 0833, 0838, 0839, 0840 | `tests/wfshell/shell_test.go`; `internal/wfcli` |
| 0844 | `cs.wire-parity-and-lifecycle` | Fix 8 real server↔TUI wire/lifecycle bugs (plan outcome, modal ghost, real cmd, 15m promptCtx, pin, recovery, auto-title, rewind) | M9 | 0813, 0814, 0824, 0826, 0827 | `server/app/interactions_wire.go`; `tui/app/modals.go` |
| 0845 | `testkit.real-server-tui-e2e` | Real `tui/app.Model` ↔ real `wf-server` full-chain contract test suite (zero mock drift) | M9 | 0839, 0840, 0844 | `tui/tests/commands`; `0844` |
| 0846 | `tui.closed-set-combobox` | Closed-set slash args open filterable pickers; real `model.list` returns usable models | M9 | 0829, 0837, 0841, 0845 | `internal/wfcontrol/catalog.go`; `tui/app/picker.go` |
| 0847 | `cli.init-select` | `wf init` numbered provider/model selection instead of typed kind names | M9 | 0839, 0103 | `internal/wfcli/init.go`; `internal/wfprovider/kinds.go` |
| 0848 | `tui.overlay-and-style-fidelity` | Overlay/status clear previous glyphs; hide injected context; clean Markdown | M9 | 0821, 0828, 0829, 0846 | `tui/app/render.go`; `server/app/session_registry.go` |

## Grok Build TUI parity (0849–0852, M10)

| ID | Plugin id | Issue | Milestone | depends | primary refs |
|---|---|---|---|---|---|
| 0849 | `tui.contextual-shortcuts-bar` | Contextual bottom shortcuts bar by focus, view, and live-turn state | M10 | 0828, 0836, 0848 | grok `03-keyboard-shortcuts.md`; `shortcuts_bar.rs` |
| 0850 | `tui.session-focus-and-turn-nav` | Tab focus toggle, real user-turn jumps, half-page scroll, Ctrl+\ dashboard | M10 | 0821, 0828, 0842, 0849 | grok `03-keyboard-shortcuts.md` |
| 0851 | `tui.resume-picker-and-palette-chords` | Ctrl+P palette, Ctrl+R/`/resume` session picker, `/quit` | M10 | 0829, 0841, 0846, 0849 | grok `04-slash-commands.md`; `session/list` |
| 0852 | `tui.live-turn-cancel-and-queue-hints` | Working Ctrl+C cancels turn; follow-up queue previews visible | M10 | 0836, 0838, 0849 | grok live-turn keys; `tui/app/ergonomics.go` |
| 0853 | `tui.pty-chrome-defects` | Slash Esc clears `/` draft; empty `?` opens help; `/quit` exits | M10 | 0829, 0849, 0851 | PTY 2026-12-29; grok slash Esc / `/quit` |
| 0854 | `tui.boxed-composer` | Rounded boxed session composer with model caption on the bottom edge | M10 | 0824, 0848, 0849 | grok `prompt_widget/mod.rs` |
| 0855 | `tui.glamour-markdown` | Assistant Markdown via cached `charm.land/glamour/v2` | M10 | 0805, 0821, 0848 | ADR 0009; `docs/012` |
| 0856 | `tui.view-switch-clear` | Empty rows paint theme background so dashboard→session leaves no roster ghosts | M10 | 0848, 0849, 0854 | `tui/app/render.go`; PTY 2026-12-29 |
| 0857 | `testkit.tui-pty-e2e` | Real `wf-tui` PTY + real `wf-server` daily-loop e2e gate | M10 | 0831, 0845, 0856 | `tui/pty`; `tui/screengrid` |
| 0858 | `tui.resume-replay-dedup` | `session/load` clears transcript before replay so resume does not duplicate turns | M10 | 0820, 0851 | `tui/app/resume_picker.go`; PTY 2026-12-29 |
| 0859 | `tui.dashboard-quit` | Dashboard `/quit` `/exit` quit instead of starting search | M10 | 0823, 0851, 0853 | `tui/app/dashboard_ctl.go`; PTY 2026-12-29 |
| 0860 | `tui.error-ribbon-clear` | Successful recovery clears the previous failure banner | M10 | 0837, 0845 | `tui/app/app.go`; PTY 2026-12-29 |
| 0861 | `provider.gateway-model-discovery` | Custom OpenAI gateways register remote model IDs and honour `WF_MODEL` | M10 | 0103, 0839, 0846 | OpenAI `GET /v1/models`; magpie live 2026-12-29 |
| 0862 | `testkit.pty-size-matrix` | PTY e2e at real desktop, split-pane, and phone sizes, plus optional live gateway | M10 | 0854, 0855, 0857, 0861 | local tty 215×59 / 63×55 |
| 0863 | `engine.thinking-stream` | Reasoning deltas emit `thinking_delta` for headless, ACP, and TUI | M10 | 0103, 0701, 0834 | ACP `agent_thought_chunk`; magpie live 2026-12-31 |
| 0864 | `tui.desktop-thinking-modals` | Desktop-width thinking cards, user bands, and wider modals | M10 | 0848, 0854, 0862, 0863 | grok thinking folds; local tty 215×59 |
| 0865 | `tui.prompt-stash` | Ctrl+S stashes and restores the session draft | M10 | 0824, 0854 | grok `03-keyboard-shortcuts.md:262` |
| 0866 | `tui.searchable-help` | Help overlay filters keybindings as you type | M10 | 0828, 0853, 0864 | grok command palette filter |
| 0867 | `tui.thinking-expand-read` | Ctrl+E expands thinking and stops follow-tail for reading | M10 | 0842, 0863, 0864 | grok `03-keyboard-shortcuts.md:65` |
| 0868 | `testkit.screengrid-reverse-index` | PTY screen grid honours RI/IND so stash restore redraws correctly | M10 | 0831, 0857 | VT100 ESC M / ESC D; PTY capture 2026-12-31 |
| 0869 | `tui.scrollback-copy-block` | Scrollback `y` copies the last assistant reply | M10 | 0842, 0850 | grok `03-keyboard-shortcuts.md:81` |
| 0870 | `tui.session-export` | `/export` writes the current session to Markdown | M10 | 0821, 0829 | grok `04-slash-commands.md:63` |
| 0871 | `tui.history-panel` | Empty-prompt Up opens a visible prompt history panel | M10 | 0824, 0854 | grok `03-keyboard-shortcuts.md:261` |
| 0872 | `tui.error-ribbon-race` | Failed-turn error banners survive a late working roster snapshot | M10 | 0860, 0857 | CI 52924364658 macos PTY |
| 0873 | `durable.session-fork` | Copy a session database to a new session id | M10 | 0105 | grok `/fork` |
| 0874 | `server.session-fork` | `_com.wonderful/session/fork` creates a session with copied history | M10 | 0813, 0873 | grok `/fork` |
| 0875 | `tui.session-lifecycle-commands` | `/fork` `/clone` `/delete` `/sessions` `/home` stay off the model | M10 | 0829, 0851, 0874 | grok session slash commands |
| 0876 | `tui.unknown-slash-guard` | Unknown `/command` is not sent as a prompt | M10 | 0829 | `tui/commands/commands.go` |
| 0877 | `tui.shell-mode` | Empty-prompt `!` enters shell mode | M10 | 0824, 0854 | grok `03-keyboard-shortcuts.md:263` |
| 0878 | `tui.block-fullscreen` | Scrollback `v` opens a fullscreen block viewer | M10 | 0821, 0850 | grok block viewer |
| 0879 | `tui.queue-pane` | Ctrl+; opens the follow-up queue pane | M10 | 0852 | grok `03-keyboard-shortcuts.md:254` |
| 0880 | `tui.todos-pane` | Ctrl+T opens the session plan/todo pane | M10 | 0826 | grok `03-keyboard-shortcuts.md:257` |
| 0881 | `tui.raw-markdown-toggle` | Vim scrollback `r` shows raw assistant Markdown | M10 | 0855 | grok `03-keyboard-shortcuts.md:66` |
| 0882 | `tui.plan-mode-cycle` | Shift+Tab enters plan mode | M10 | 0826, 0829 | grok `03-keyboard-shortcuts.md:255` |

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
