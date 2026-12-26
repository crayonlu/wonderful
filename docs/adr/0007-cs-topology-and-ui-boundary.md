# ADR 0007 — C/S 拓扑与 UI 边界（Server / TUI / 未来 GUI 解耦）

Status: accepted · 2026-12-27
Supersedes（部分）: `docs/011-scope-and-boundaries.md` 2026-12-20 的「本仓库不含任何 UI」范围决定（由用户 2026-12-27 明确批准启动 UI 开发）。
关联: `docs/000-vision.md`（Any UI is a consumer）、`docs/adr/0003-headless-first.md`、`docs/004-spec-driven-development.md`。

## Context

用户决定启动 UI 开发，选择 **TUI 优先（GUI 以后再加）**，并要求：
1. 采用 **C/S 架构**：server 层统一对所有状态的 session 进行管理（对标 Grok Build 的 dashboard 形态）；
2. TUI 是一个**独立 module**；未来可能还有 GUI，因此 **UI 与 server 尽可能解耦**，UI 层不影响内部 server；
3. 凡涉及 **agent 内部逻辑** 的部分，必须做 **显式的插入以及架构设计**，不能由 UI/server 隐式伸手进引擎内部。

而 Grok Build 的 dashboard 有两类 session 混在一起（本 pager 进程内的 agent 与 leader roster 里其他进程托管的冷 session，`refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs:141`–`:155`），它的托管中心 `leader` 则是单机单 leader、多客户端经 Unix socket 接入的 C/S 进程（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:1`）。

## Decision

1. **三层物理与逻辑隔离**
   - **Core（既有 `internal/*`）**：继续 zero-UI，不 import 任何 server/TUI 代码；`wf` headless 二进制零 UI 依赖。`docs/006` 的 44 条 SOTA 门禁不变。
   - **Server（本仓库内独立 module `server/`，自带 `go.mod`）**：唯一持有引擎实例、活跃 session 运行时与 roster 真相；对外只讲 `wf.server.v1` 协议（ADR 0008）。
   - **TUI（本仓库内独立 module `tui/`，自带 `go.mod`）**：纯客户端。只依赖标准 JSON-RPC/ACP 类型与 `specs/` 下公布的 schema，**严禁 import `internal/` 或 server 内部包**。未来 GUI 是平级第三个 module。
   - 因 Go 的 `internal/` 可见性规则，server 放在本仓库目录树下以合法复用 `internal/` 能力；`server` 与 `tui` 各有 `go.mod` 使它们编译与依赖隔离独立成立。

2. **依赖方向单向**：`TUI / GUI ──协议──▶ Server ──显式 EngineSeam──▶ Core 插件图`。反向只有事件与交互请求通知。

3. **显式插入原则（EngineSeam）**：server 接触 agent 内部逻辑只能通过四个明确定义、在 `internal/` 内实现并有单测的 seam：
   - `RuntimeScope`（`0806`）：per-session 配置、session id、workspace、审批/问答回调通过上下文注入 graph，替代进程级环境变量与包级全局钩子。
   - `TurnDriver`（`0807`）：常驻 session runtime（一次建图、多轮 prompt、固定 ChainID、Steer/FollowUp/Interrupt/Compact）。
   - `AskBridge`（`0808`）：`ask_user` 远端问答的显式 Handler，而非让 server 改 `wfask` 内部状态。
   - `SessionApprovalBridge`（`0809`）：按 graph 隔离的审批回调与 `allow_always` 记忆作用域。
   - 事件订阅与路由通过 `EventHub`（`0810`），server 其余模块只消费 `SessionManager` 与 `EventHub` 的公共接口。

4. **治理与验收**：M7 里程碑独立验收（`docs/008-roadmap.md`），不计入 core 的 `docs/006` SOTA scorecard，也不被 core 门禁因 UI 未完工而阻塞。每次改动必须满足 `scripts/check-issues.sh`、`scripts/check-docs.sh`、`scripts/check-file-size.sh`（`server/**/*.go`、`tui/**/*.go` 同样 ≤600 行）。

## Consequences

- 正面：TUI 与 GUI 可并行或不同时开发而互不阻塞；多客户端（TUI + headless SDK + 未来 GUI）看到同一份 session 状态；core 的 headless SOTA 证据不被 UI 污染。
- 代价：跨 module 契约必须显式版本化；`internal/` 中读取进程环境变量的点需要一次集中改造（0806），但可用回落默认值保证 CLI 兼容。
