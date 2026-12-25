# 008 — Roadmap & milestones

Status: accepted · 2026-12-20

Milestones are gates, not dates. A milestone closes when every issue in it is `done` per
`docs/004-spec-driven-development.md`. Issue ids map to files in `issues/`.

## M0 — Bootstrap (this round)
Repo, refs, docs, plugin taxonomy, backlog. Issue `0001` (plugin registry) is the first code issue: the only kernel root (depends-on: —) and it blocks 0002, 0003, 0101, 0102, 0104.

## M1 — Minimal headless agent (the spine)
Goal: `wf run --prompt` works end-to-end against a fake and a real provider, with a deterministic,
replayable session and a stable stream-json contract.

- `0001` plugin registry & lifecycle **DONE 2026-12-20** · `0002` config system **DONE 2026-12-22** · `0004` headless control interface **DONE 2026-12-23**
- `0106` provider wire adapters & fixtures (follow-up to 0103)
- `0101` message model & invariants **DONE 2026-12-20** · `0102` turn engine **DONE 2026-12-20** · `0103` provider.goai (统一, goai) **DONE 2026-12-20** · `0104` event bus & streaming **DONE 2026-12-20** · `0105` durable core + SQLite **IN PROGRESS 2026-12-21** (entries/docs/submissions, recovery; wf.live/tasks next)
- `0201` token meter & usage accounting **DONE 2026-12-21** · `0701` headless output formats & exit codes **DONE 2026-12-21**

## M2 — Context & memory
- `0202` 4-layer compaction **IN PROGRESS 2026-12-21** (AC-1..9 done; live recall probe BF-D1.4) · `0203` memory store (markdown+FTS) **DONE 2026-12-21** · `0204` session search & ranking **DONE 2026-12-21**
- `0205` prompt assembly & prefix stability **IN PROGRESS 2026-12-21** (AC-1..7 done; reference benchmark BF-0205-REF) · `0206` skills **IN PROGRESS 2026-12-21** (AC-1..7 done; reference benchmark BF-0206-REF) · `0207` attachments/images **IN PROGRESS 2026-12-21** (AC-1..5/7/8 done; TUI placeholder BF-0207-TUI)

## M3 — Tools
- `0301` tool registry & execution pipeline **DONE 2026-12-20** · `0302` fs tools & layered edit **DONE 2026-12-20** · `0303` shell & jobs **DONE 2026-12-20**
- `0304` search (glob/grep/list_dir) **DONE 2026-12-20** · `0305` todo & plan **DONE 2026-12-21** · `0306` ask_user **DONE 2026-12-21** · `0307` web_fetch **DONE 2026-12-21**
- `0308` output shaping / spill+recall **DONE 2026-12-21** · `0309` web_search (generic provider, split from 0307) **DONE 2026-12-21**
- `1101` plugin system: on-demand tool retrieval (`search_tools`), permission declarations + trust gate, `wf plugins plan|info|audit|manifest`, external-plugin ADR **DONE 2026-12-26**

## M4 — Multi-agent & orchestration
- `0401` subagent runtime **DONE 2026-12-21** · `0402` workflow DSL (restricted AST) **DONE 2026-12-21** · `0403` scheduler/jobs/goal
- `0404` continue (cross-session resume scoring) **DONE 2026-12-21** · `0405` team task board **DONE 2026-12-21**

## M5 — Safety, recovery & interop
- `0501` approvals **DONE 2026-12-23** · `0502` sandbox **DONE 2026-12-23** · `0503` rewind/checkpoint **DONE 2026-12-21** · `0504` secret redaction **DONE 2026-12-21** · `0505` credentials **DONE 2026-12-21**
- `0601` hooks **DONE 2026-12-23** · `0602` config layering/managed policy **DONE 2026-12-22** · `0603` MCP client **DONE 2026-12-23** · `0702` ACP + JSON-RPC SDK **DONE 2026-12-23**

## M6 — Quality and the SOTA proof
- `0901` testkit (fake provider, PTY e2e, fault injection) · `0902` docs/citation lint
- `1001` release engineering (pinned, static, signed) · `1002` benchmark & comparison harness
- UI (former `0801`/`0802`) is out of this repo's scope → future external plugin (`docs/011-scope-and-boundaries.md`)
- `0003` telemetry/observability

## Sequencing rule

A milestone may start before the previous fully closes only for issues with no unsatisfied
`depends-on`. The spine (M1) must be green before tool/context work merges, because every later
issue's tests depend on the fake-provider + replay harness.
