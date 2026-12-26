# 0815 — server.subagents: 子代理 ACP 协议映射与子会话流

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0815 |
| 插件 id | `server.subagents` |
| 插件类型 (PluginKind) | Subagent Protocol Bridge |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0810, 0813 |
| blocks | 0830 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | ACP v1 官方 subagent 协议（`subagent_update`）；复用上一轮接好的 `wfsubagent.Runtime.SetSink` 事件源，无新依赖 |

## 1. 背景与目标

父 agent 在对话中会 spawn 子代理并行处理任务。TUI 必须能看到「父会话派生了哪些子代理、它们正在跑还是等人输入、结果是什么」，
但不能把子代理当成可随意往里面 `session/prompt` 的顶层独立会话。ACP v1 已经定义了标准 subagent 协议，我们应严格按标准映射，而不是自造子代理面板协议。

## 2. 参考实现剖析

- **grok-build**：leader 维护子会话路由，但有个被源码注释明确指出的坑：**子会话路由只是 spawn 时的快照**，如果客户端在子代理 spawn 之后才 attach/reconnect 到父会话，
  没有回填（`backfill_child_routes`）就永远收不到子代理的实时更新（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:628`–`:630` 注释与 `:629` 函数）。
  此外父会话模型能看到子代理状态与停止原因（`wfsubagent` 的配对 start/stop 事件思想同源）。
- **pi**：`spawn_subagent` 任务支持后台运行与结果回传，子代理作为子会话存在，父会话携带 tool content 引用（对比 ACP `type:"session"` content item）。
- **claude-code-analysis**：subagent 由 Task 工具启动并作为独立上下文运行，结果汇总回父会话，主 UI 默认只显示父层任务进度卡片。
- **deepseek-harness**：明确区分 root idle 与 managed descendant 的进度（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`）。

ACP v1 官方 subagent 规范（<https://agentclientprotocol.com/protocol/v1/subagents>，检索 2026-12-27）：
- `clientCapabilities.subagents`（值 `{}`）是**客户端**能力；客户端未声明时 agent **不得**发送 `subagent_update`、`session_message` 或 `type:"session"` tool content。
- 子代理通过 `session/update` 的 `update.sessionUpdate = "subagent_update"` 公布：外层 `params.sessionId` 是**直接父会话** id，内层 `update.sessionId` 是**子会话** id；
  字段含 `title`、`description`、`capabilities: {"cancel": {}}`、`state`（`running` / `requires_action` / `idle` / `unknown`，`idle` 可带 `stopReason`）、`cwd`。
- 首次 `subagent_update` 建立归属且必须在子代理任何实时更新之前到达；后续同 child 的更新是 patch（不能改父）。
- 子代理自身的消息、思考、工具、plan 作为普通 `session/update`（外层 `params.sessionId` 用**子会话自己的 id**）发送；权限请求也带子 `sessionId`。
- 客户端对 child **只能**发 `session/cancel`（需 `capabilities.cancel`），**严禁**对 child 发 `session/prompt`、`session/load`、`session/resume`、`session/close`、`session/delete`。

## 3. wonderful 的 SOTA 设计

1. **事件源映射**：0807 `TurnDriver` 建图时把 `wfsubagent.Runtime` 的 `SetSink`（生命周期 start/stop，`wfsubagent.Event{Type, ID, Name, Kind, StopReason}`）与 EventHub 关联起来。
   - `Type == "start"`：为该 child 生成稳定的子会话 ID（映射到持久会话/内部 ID，对外唯一不复用），发出 `subagent_update`（外层 = 直接父 sessionID，内层 `state: {state: "running"}`，`capabilities.cancel`）。
   - `Type == "stop"`：发 `subagent_update` patch，`state` 按 `StopReason` 映射：`completed` → `{state:"idle", stopReason:"end_turn"}`；`aborted` → `{state:"idle", stopReason:"cancelled"}`；`error`/`max_tokens` 异常 → `{state:"idle", stopReason:"error"}`；观测中断无法确认时发 `state` 省略（保留前态，官方 patch 规则）。
   - 若 child 正在等待远端审批/问答（其交互注册表计数 > 0），则 `state.state` 为 `requires_action`。
2. **能力门控**：server 按连接记录 `clientCapabilities.subagents`：未声明的客户端只收到父会话里普通的工具调用状态（例如 spawn/wait 工具进度），**绝不收到** `subagent_update` 或子会话实时流。
3. **子会话流与迟加入补发（解决 Grok 的坑）**：子会话的实时事件也进入 EventHub，以子 sessionID 为 key。任何后来 attach 到父会话的客户端（声明了 `subagents` 能力）在 `session/load`/`resume` 回放阶段会收到**所有历史与当前活跃子会话的首次 `subagent_update` 公告**（先于它们的任何历史/实时子更新），并通过 EventHub `CatchUp` 补齐子会话流——结构上不可能漏掉在 spawn 之后才加入的子代理路由。
4. **父会话工具引用**：spawn/wait 工具的 `tool_call` content 在客户端支持时附加 `{"type":"session", "sessionId": "<child>"}`（官方 ACP tool-calls 规范规定此 item 仅作显示引用，不构成控制授权）。

## 4. 接口与契约

```go
// server 侧 child 会话追踪（子会话 ID 与父 sessionID 显式关联，且标记 isSubagent=true）
type SubagentBinding struct {
    ChildSessionID  string
    ParentSessionID string // 直接父会话 ID（用于外层 params.sessionId）
    Title           string
    Description     string
    State           string // running | requires_action | idle | unknown
    StopReason      string
}
func ToSubagentUpdate(binding SubagentBinding) SessionUpdate // 输出 sessionUpdate="subagent_update" 的纯函数
```

不变量：(1) 客户端未声明 `clientCapabilities.subagents` 时，发出的所有字节流中零 `subagent_update`；
(2) 每个 `childSessionID` 在客户端收到的任何以该 child 为 `params.sessionId` 的事件之前，必先收到公告该归属的 `subagent_update`；
(3) 发给 child 的 `session/prompt`/`load`/`close` 一律被拒绝（`-32601`/`-32602` 业务码），`session/cancel` 放行。

## 5. 验证方法

1. 门控矩阵测试：客户端 `clientCapabilities.subagents` 分别取 `{}` 与 `nil` 跑同一个含子代理 spawn/stop 的假 runtime 流程，断言前者收到 `subagent_update` 后者零收到。
2. 状态映射测试：覆盖 `completed`、`aborted`、`error`、pending ask（`requires_action`）四种路径断言 `state`/`stopReason` 精确符合官方枚举。
3. 迟加入测试：先在父会话 spawn 2 个子代理并跑若干子事件，然后新客户端 attach（带 `subagents` 能力）执行 `session/load`：断言该客户端收到全部子代理公告（父归属正确）以及公告之后才出现的子会话事件。
4. 权限矩阵测试：向 child sessionID 发 `session/prompt`/`session/load`/`session/close` 全部被拒；发 `session/cancel` 成功并收到 `idle` + `stopReason:"cancelled"` 确认。

## 6. 测试方案

- **L1 单测**：`TestSubagentUpdatePureMappingStates`、`TestSubagentCapabilityGateSuppressesAnnouncements`。
- **L3 集成**：`TestLateAttachReceivesChildAnnouncementBeforeChildEvents`、`TestChildSessionForbidsPromptLoadClose`。
- **L6 故障注入**：`TestChildCancelEmitsIdleCancelledAfterObservedStop`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0815-1 | 未声明 `clientCapabilities.subagents` 的客户端零收到 `subagent_update`，声明者收到 | `TestSubagentCapabilityGateSuppressesAnnouncements` | ⬜ |
| AC-0815-2 | `running`/`requires_action`/`idle(stopReason)` 状态与 `stopReason` 映射完全符合 ACP 枚举 | `TestSubagentUpdatePureMappingStates` | ⬜ |
| AC-0815-3 | 迟加入客户端收到全部子代理公告，且所有子会话事件都排在归属公告之后（外层 ID = 直接父 ID） | `TestLateAttachReceivesChildAnnouncementBeforeChildEvents` | ⬜ |
| AC-0815-4 | child 只许 `session/cancel`，拒绝 `prompt/load/resume/close/delete` | `TestChildSessionForbidsPromptLoadClose` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader 子路由 | wonderful（本 issue） |
|---|---|---|
| 协议 | `x.ai` 私有子代理扩展 | ACP v1 官方 `subagent_update` 与 `clientCapabilities.subagents` |
| 迟加入客户端 | 需手工 `backfill_child_routes` 防漏（`server.rs:628`） | EventHub 回放含公告屏障，因果序由测试强制保证 |

## 9. 溯源

- <https://agentclientprotocol.com/protocol/v1/subagents>（2026-12-27）— `subagent_update` 字段、父子 `sessionId` 位置、state patch 规则、child 控制限制、client 能力门控。
- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— `type:"session"` content item 语义。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:628` — 迟加入客户端子路由缺失问题注释。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — descendant 进度跟踪参考。
- 本仓库：`internal/wfsubagent/runtime.go`（`Event`/`SetSink`）。

## 10. 风险与回滚

- 风险：`wfrun` 的子代理嵌套 runner 目前用独立 `HeadlessRun` 而非父子 ID 关联 → 在 `OpenRuntime`（0807）内 bindSubagentRunner 时通过 Context 传递父 sessionID 与 event 收集器，使子事件能打到 `EventHub`。
- 回滚：能力门控默认关闭（客户端不发 `subagents` 能力即退回普通工具进度显示）。
