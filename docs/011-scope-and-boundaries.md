# 011 — Scope & boundaries: core UI-free, external C/S server + decoupled TUI

Status: accepted · 2026-12-27（更新用户 2026-12-20 的范围决定；决策记录见 `docs/adr/0007-cs-topology-and-ui-boundary.md`）

## Scope

**Core & extensions（保持零 UI）**
- `internal/` 下的插件与内核（`wf-core`、engine、provider、session、context、memory、tools、subagent、
  workflow、schedule、hooks、sandbox、approval、mcp、telemetry、rewind、credentials、control 等）：
  **不得 import TUI/终端渲染库、不得解析 slash 命令、不得持有 UI 焦点或键位状态**。
- headless `wf` CLI 二进制（`cmd/wf`）：保持 headless-first 与零 UI 依赖。
- 核心 SOTA 门禁仍为 `docs/006-sota-scorecard.md`（44 条），UI 不计入也不阻塞它。

**M7（Server + TUI，2026-12-27 起纳入；2026-12-27 交付）**
- **Server module（`server/`，独立 `go.mod`）**：在本仓库目录内，可 import `internal/`，是唯一管理
  全部 session（活跃 + 磁盘冷会话）与引擎图实例的运行时，向客户端提供 `wf.server.v1` 协议（ADR 0008）。
- **TUI module（`tui/`，独立 `go.mod`）**：纯协议客户端，只渲染状态、发送控制与回答交互；
  **严禁 import `internal/` 或 `server/` 内部包**。未来 GUI 是平级的独立 module，与 TUI 互不依赖。
- 工具链测试、PTY harness、基准与发布脚本：支持 M7 的独立验收（`docs/008-roadmap.md` M7 门禁）。

## Boundary definition

1. **UI ↔ Server**：只经 `wf.server.v1` 协议（JSON-RPC 2.0 帧 over Unix socket，ACP v1 子集 +
   `_` 前缀反向 DNS 扩展，ADR 0008），事件 `wf.event.v1` / ACP `session/update` 表达会话进展，
   `wf.control.v1` 经 server 桥接表达通用控制操作。
2. **Server ↔ Agent 内部**：只经四个显式插入点（`RuntimeScope` 0806、`TurnDriver` 0807、
   `AskBridge` 0808、`SessionApprovalBridge` 0809）和 `EventHub`（0810）；禁止 server 直接改插件
   内部字段、修改进程级环境变量（`os.Setenv`）或在 server 中实现引擎/压缩/审批业务逻辑。
3. **机械强制**：依赖方向与 import 白名单由静态测试校验（issue 0804），不是口头约定。

## Handling of the former UI entries

- `issues/deferred/0801-ui-tui.md` 与 `issues/deferred/0802-ui-commands.md` 保留作早期参考设计；
  M7 的 31 个正式 issue（`issues/0803-*.md` 至 `issues/0833-*.md`）承接并细化其实现与验收，
  两者不计入 `docs/006` SOTA gate，按 M7 门禁验收。
- 新增或改变 agent 内部语义的逻辑一律先在显式 seam 的 issue 中定义契约，再写代码。
