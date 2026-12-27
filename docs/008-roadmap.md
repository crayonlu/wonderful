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
- UI 经 2026-12-27 范围更新（`docs/011` / ADR 0007）移入 M7：core 保持零 UI，server 与 TUI 各自独立 module。
- `0003` telemetry/observability

## M7 — C/S Server & TUI（**DONE 2026-12-27**；UI 不计入 `docs/006` SOTA 门禁，按下列门禁验收）
- **协议与边界**（DONE）：`0803` 线协议契约 · `0804` 模块解耦门禁 · `0805` TUI 技术栈与渲染内核
- **显式插入 seam**（DONE）：`0806` RuntimeScope · `0807` TurnDriver 常驻运行时 · `0808` AskBridge · `0809` 会话级审批 seam
- **Server 核心**（DONE）：`0810` EventHub · `0811` 传输与鉴权 · `0812` Roster 6 状态机 · `0813` Session 生命周期 · `0814` 多客户端共享交互 · `0815` Subagent 协议 · `0816` WorkspaceStore · `0817` `wf.control.v1` 桥接 · `0818` 守护进程启停与优雅升级
- **TUI 客户端**（DONE）：`0819` 协议客户端 · `0820` 纯函数 Reducer · `0821` 转录视图 · `0822` Dashboard 列表 · `0823` Dashboard 交互 · `0824` 输入与审批/问答弹窗 · `0825` Inline diff · `0826` Plan 预览审批 · `0827` Rewind 视图 · `0828` Theme/状态栏/键位 · `0829` Slash 与 `@` 补全 · `0830` 子代理面板
- **验收与交付**（DONE）：`0831` PTY 测试工具包与故障注入 · `0832` 性能基准门禁 · `0833` 打包/CI/E2E 验收剧本

M7 验收门禁（`scripts/verify-m7.sh`，2026-12-27 通过，CI run 52086017599 之后的 `eae09eb` 全部 job success）：31 个 issue 的 AC 全 ✅ 且有通过测试；`tui` 依赖图不含任何 `internal/` 或 `server` 包；
`wf` headless 二进制不含 UI 依赖；PTY 故障注入矩阵（断连重连、服务端重启、多客户端并发）全过；性能基准产出 `benchmarks/results/*.json`。

## Sequencing rule

A milestone may start before the previous fully closes only for issues with no unsatisfied
`depends-on`. The spine (M1) must be green before tool/context work merges, because every later
issue's tests depend on the fake-provider + replay harness.
