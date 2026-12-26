# 0813 — server.session-lifecycle: 会话生命周期、加载回放与断连语义

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0813 |
| 插件 id | `server.session-lifecycle` |
| 插件类型 (PluginKind) | Session Lifecycle & Attach Semantics |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0807, 0810, 0811, 0812 |
| blocks | 0819, 0823 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | ACP 官方 session 生命周期规范 + 复用 `wfacp` 会话票据串行化思路（`internal/wfacp/server.go`）与 `wfdurable` |

## 1. 背景与目标

C/S server 常驻运行，客户端（TUI/GUI）会打开、切换、关闭甚至中途退出。这里最容易做错的 5 件事：
(1) 客户端关掉窗口，服务端 turn 被误杀或永远挂起；
(2) 冷会话被两个客户端同时 `load` 导致同一 session 跑了两个引擎实例；
(3) `session/load`（回放历史）和 `session/resume`（不回放直接续跑）语义混为一谈；
(4) 删除一个正在跑的会话造成文件与运行态不一致；
(5) `cwd` 用相对路径或越界目录。本 issue 把这些语义定死并验证。

## 2. 参考实现剖析

- **grok-build**：leader 追踪 session 所有权与路由（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:567` 注释），并把 `session/load` 与 `session/resume` 都视为需要缓冲实时广播的 attach 请求（`server.rs:424`–`:425`）。
  Grok dashboard 明确区分删除与关闭：运行中只能取消 turn，非运行状态连按两次 `Ctrl+X`（2 秒确认窗）才删除（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:154`–`:157`），
  `RowState.allows_delete` 限定只有 `Idle / Inactive / Completed / Failed` 可删（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs:158`–`:164`）。
- **pi**：`new_session` 可带 `parentSession`（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:27`）；pi 支持单会话多客户端 attach 到同一后台进程。
- **claude-code-analysis**：CLI 会话通过 session id 持久化与恢复，`cwd` 是会话元数据的一部分。
- **deepseek-harness**：SDK 明确 `session/wait` 只针对已存在 session，未知 id 拒绝（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`），ACP 层不支持 delete/fork（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

ACP 官方生命周期规则（<https://agentclientprotocol.com/protocol/v1/session-setup> 与 <https://agentclientprotocol.com/protocol/overview>，检索 2026-12-27）：
- `session/new` 的 `cwd` 必须是绝对路径；有效根集合 `[cwd, ...additionalDirectories]`。
- `session/load`：**必须**先以 `session/update` 通知回放整个对话，回放完后才响应 `{}`。
- `session/resume`：**不得**在响应前通过 `session/update` 回放历史，直接恢复上下文并响应。
- `session/close`：幂等，取消在跑工作并释放资源；不存在的会话返回 `{}` 或视为 `-32002` 等价成功。

## 3. wonderful 的 SOTA 设计

1. **`SessionRegistry`（server 唯一）**：维护 `map[sessionID]*sessionEntry`，每 session 一个加载互斥锁（singleflight 加载）与生命周期状态。
   - 第一次 `open` 冷会话（`inactive` → `idle`）：创建一次 `TurnDriver`（0807），同一时刻其他并发 `load` 同一个 sessionID 共享这个实例，绝不重复建图。
2. **标准 ACP 方法语义**：
   - `session/new {cwd}`：强制 `filepath.IsAbs(cwd)` 且目录存在，否则 `-32602`（`data.code` = `WF4100` 或专门参数错误码）；默认生成会话 id（调用方也可在 `_meta` 指定已有 id 续用）；返回 `{sessionId}` 并立即在 roster 发布。
   - `session/load {sessionId, cwd}`：要求会话在 server 已知的 roster 或 durable 目录中；通过 EventHub 的 `CatchUp`（0810）向**请求方单连接**回放全部历史 `session/update`（带 `isReplay` 标记），回放完毕再返回 `{sessionId}`。
   - `session/resume {sessionId, cwd}`：加载/挂载 Runtime 但不回放任何历史 `session/update`，立即返回 `{sessionId, lastSeq}`，客户端据此调 `_com.wonderful/session/since_seq` 增量补拉（适合本地已有缓存的重连）。
   - `session/close {sessionId}`：取消在跑 turn、关闭该会话的 `TurnDriver`（释放插件图与 SQLite 句柄），从 active 表移除（roster 中变为 `inactive`）；幂等，未知 id 也返回 `{}`。
   - `session/delete`：server 端硬校验 `allows_delete`：若 session 当前是 `working` 或 `needs_input` → 拒绝删除并返回业务错误（`data.code` = `WF7105` 或专用 `session_busy` 错误），仅 `idle`/`inactive`/`completed`/`failed` 可删除；删除需请求参数显式 `{confirm: true}`，删除会话文件与 workspace store 成员记录。
3. **客户端断连与所有权**：
   - server 拥有 session，**客户端 socket 断开绝不取消该 session 正在运行的 turn**（用户关掉 TUI，后台任务照跑，重开 TUI 还能接上）——这是 C/S 架构相对单进程 TUI 的核心价值。
   - 例外：该客户端发起的、尚未有任何人回答的 `session/request_permission` 反向请求，若所有订阅者全部断开且持续超时，按 fail-closed 拒绝（绝不自动通过）。
   - 多个客户端同时 `prompt` 同一个 session 时：所有请求都按到达顺序进入该 session 的 FIFO 队列（复用 `TurnDriver` 串行保证），并在响应与事件里带原始 requestId 归属（使用 Grok `rewrite_request_id` 思路 `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:379` 保证多客户端 `id: 1` 不冲突）。

## 4. 接口与契约

```go
type SessionRegistry interface {
    New(ctx context.Context, cwd string, meta map[string]any) (string, error)
    Load(ctx context.Context, sessionID string, cwd string, clientID uint64) (uint64, error) // 回放完才返回 lastSeq
    Resume(ctx context.Context, sessionID string, cwd string) (uint64, error)                 // 不回放历史
    Close(ctx context.Context, sessionID string) error                                         // 幂等
    Delete(ctx context.Context, sessionID string, confirm bool) error
    Get(sessionID string) (SessionHandle, bool)
}
```

不变量：(1) 同一 sessionID 在 server 内至多有一个活跃 Runtime 实例（并发 `Load`/`Resume` 100 次单实例计数为 1）；
(2) `session/load` 响应到达前，请求连接必已收到该 session 全部回放帧；`session/resume` 响应到达前无任何回放帧；
(3) `working`/`needs_input` 会话 `Delete` 100% 被拒绝且文件完好。

## 5. 验证方法

1. 并发加载测试：10 个客户端 goroutine 同时 `Load` 同一个磁盘会话，断言 Runtime 实例计数 = 1，每个客户端收到自己的完整回放序列且互不串流。
2. 断连续跑测试：客户端 A 发一个含 2 个工具步骤的长任务，`session/prompt` 未完成时直接关掉 A 的 socket；另开客户端 B `session/resume`，断言任务最终完成，B 通过 `since_seq` 拿到完整结果文本。
3. `new/load/resume/close/delete` 矩阵测试：非绝对 `cwd` 拒绝；`load` 与 `resume` 的响应前后事件计数断言；`close` 调两次返回 `{}`；`working` 态 `delete` 被拒，`close` 后 `delete(confirm=true)` 成功。

## 6. 测试方案

- **L1 单测**：`TestSessionNewRequiresAbsoluteExistingCwd`、`TestSessionDeleteRefusesActiveStates`。
- **L3 并发集成**：`TestConcurrentLoadCreatesSingleRuntime`、`TestLoadReplaysBeforeResponseResumeDoesNot`。
- **L4 断连故障测试**：`TestClientDisconnectDoesNotCancelTurnAndResumeRecovers`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0813-1 | `cwd` 非绝对路径或不存在返回参数错误且根集合隔离 | `TestSessionNewRequiresAbsoluteExistingCwd` | ⬜ |
| AC-0813-2 | `session/load` 回放完历史后才响应且回放只发给请求者；`session/resume` 响应前零历史回放 | `TestLoadReplaysBeforeResponseResumeDoesNot` | ⬜ |
| AC-0813-3 | 并发 10 路加载同一会话只创建一个 Runtime；`session/close` 幂等 | `TestConcurrentLoadCreatesSingleRuntime` | ⬜ |
| AC-0813-4 | 客户端断连不取消在跑 turn，`resume` + `since_seq` 能完整恢复结果；`working`/`needs_input` 禁止删除 | `TestClientDisconnectDoesNotCancelTurnAndResumeRecovers`、`TestSessionDeleteRefusesActiveStates` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 普通单进程 TUI | wonderful（本 issue） |
|---|---|---|
| 关窗对任务影响 | 进程退出 turn 即死 | server 持有 session，断连不取消任务，重连可恢复 |
| `load`/`resume` | 常混用导致重放抖动 | 严格对齐 ACP 官方两种语义 + `since_seq` 增量恢复 |
| 多客户端 id 冲突 | 无多客户端概念 | 请求 id 命名空间映射（`server.rs:379` 模式） |

## 9. 溯源

- <https://agentclientprotocol.com/protocol/v1/session-setup>（2026-12-27）— `session/new`/`load`/`resume`/`close` 参数、回放规则、绝对 `cwd` 与 root set。
- <https://agentclientprotocol.com/protocol/overview>（2026-12-27）— `session/list`/`delete` 与 capability 门控。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs:158` — `allows_delete` 规则。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:154` — `Ctrl+X` 取消与二次确认删除区分。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:379` — 请求 ID 命名空间映射避免客户端冲突。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:27` — `new_session` 命令形态。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — 未知 session 显式拒绝语义。

## 10. 风险与回滚

- 风险：`session/delete` 误删用户重要历史 → 强制 `confirm:true` + 活动态拒绝 + 记录到 durable `control` 审计条目。
- 回滚：删除会话不物理删 shadowgit 仓库（只删 session DB），误删可恢复文件。
