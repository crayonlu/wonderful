# 0809 — core.approval-bridge: 会话级审批插入 seam 与 ACP 权限协议适配

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0809 |
| 插件 id | `core.approval-bridge` |
| 插件类型 (PluginKind) | Core Approval Bridge (explicit seam) |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0806, 0807 |
| blocks | 0814, 0824 |
| labels | `type:plugin`, `area:safety`, `priority:P0` |
| 复用 (reuse) | 复用 `wfapproval.Ask`/`Broker`/`Guard` 与 `wfcontrol` 权限模型；ACP `session/request_permission` 官方语义；无新依赖 |

## 1. 背景与目标

上一轮迁移我们刚加了进程级 `SetFrontendHook` 审批钩子（解决单会话无 TTY 前端审批），但它是包级全局变量：常驻 server 同进程并发跑会话 A 和会话 B 时，后装的会覆盖先装的，
A 的写文件审批会弹到 B 的屏幕上。同时 ACP 官方标准的权限流是 server→client 反向请求 `session/request_permission`（支持 `allow_once/allow_always/reject_once/reject_always` 四种 kind），
而我们现有的 `wfacp` 用的是自定义 `session/approval` 通知。本 issue 显式建立按 session 隔离的审批 seam 并对齐 ACP 标准。

## 2. 参考实现剖析

- **grok-build**：leader 把权限请求列入共享交互 `session/request_permission`（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:507`），并缓存 pending 项以便新 attach 客户端重放（同文件 `:521` 注释）。
  Grok 的 leader 在会话创建时按客户端能力注入 `yoloMode`/`autoMode`（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:179`–`:186`）——权限模式被按客户端注入共享 agent 会互相影响（C/S 下必须按会话而非按客户端注入）。
- **pi**：`RpcCommand` 中权限模式通过显式 `steeringMode` 等会话配置设置，审批由 session 内扩展点代理。
- **claude-code-analysis**：权限决策优先级与会话 allow 规则（`allow_always` 记忆）由权限层管理而非 UI 自行改写工具行为（见分层结构 `refs/claude-code-analysis/analysis/01-architecture-overview.md:14`）。
- **deepseek-harness**：交互与 elicitation 在纯自动化 ACP 面上被明确划出范围（`refs/deepseek-harness/packages/acp/acp/README.md:175`），说明审批应走专门交互面。

ACP 官方权限规则（<https://agentclientprotocol.com/protocol/v1/tool-calls>，检索 2026-12-27）：
- 参数 `{sessionId, toolCall: {...}, options: [{optionId, name, kind}]}`；结果 `{outcome: {outcome: "selected", optionId}}` 或 `{outcome: "cancelled"}`。
- `kind` 为 `allow_once` / `allow_always` / `reject_once` / `reject_always`；**「The Agent owns remembered decisions」**：`kind` 只是 UI 提示，`allow_always` 的作用范围由 agent 决定并以 `name` 说明。
- 取消 prompt turn 时 client 必须以 `"cancelled"` 应答；agent 不得把不认识的 outcome 当成同意。

## 3. wonderful 的 SOTA 设计

1. **会话级审批回调替换包级全局**：把审批 sink 存入 `wfcore.Scope`（键 `ScopeApprovalSink`），`wfapproval` 插件 `Init` 优先从 `PluginCtx.Context()` 读取；
   读到则该 graph 的 `ask.HasTTY = true`（启用 Broker）且 `ApprovalRequested` 路由到本 graph 的 sink（不再用包级 `frontendHook`）。`SetFrontendHook` 保留作兼容包装但不再被 server 使用。
2. **ACP `session/request_permission` 标准映射**：
   - `toolCall` 带 `toolCallId`、`title`（工具名+动作摘要）、`kind`（映射 `fs_write/edit`→`edit`、`shell_run`→`execute`、`net_egress`→`fetch` 等官方 `ToolKind`）、`rawInput`（脱敏后的工具参数）、`locations`（路径）。
   - `options` 默认提供：`allow-once`（`allow_once`）、`reject-once`（`reject_once`）；`allow_always` / `reject_always` 仅当 `[approval]` 允许记忆时提供，且 `name` 写明作用范围（如 `允许本目录下所有 write`）。
3. **记忆归属在 agent（不在 TUI）**：server 的 `SessionApprovalBridge` 在收到 `allow_always` 选项的 `optionId` 时，把决策转成策略层规则（复用 `wfapproval.Allowlist` 追加会话级内存规则或调策略 API），按声明的 scope 匹配后续调用；`reject_always` 同理加入会话拒绝列表。
4. **取消与 fail-closed**：turn 取消（`session/cancel` 或 `Interrupt`）时，`SessionApprovalBridge` 取消挂起 ticket 并把对应 `approval.Resolve` 以 `AnswerNo` 结束（或 `Broker` 关闭使 guard 返回 `WF6003`），同时按 ACP 规则保证挂起请求以取消结局收尾；收到未知 `optionId` 回 `-32602` 且不解除挂起，绝不默认批准。

## 4. 接口与契约

```go
// internal/wfapproval Scope 注入接口（core 侧）
type ApprovalRequest struct {
    Ticket uint64
    SessionID string
    ToolName string
    Kind string // fs_write | shell_run | net_egress ...
    Target string
    ToolCallID string
}
type SessionApprover func(ctx context.Context, req ApprovalRequest) (wfcore.Answer, error)
const ScopeApprovalApprover wfcore.ScopeKey = "approval_approver" // 值为 SessionApprover

// server 侧桥接 ACP option 决策（optionId 与 kind 一一对应校验）
// allow-once -> AnswerYes；reject-once -> AnswerNo（WF6001）；
// allow-always / reject-always -> AnswerYes/No + 写入本 session 的 Allowlist（限定 scope 字符串）。
```

不变量：(1) 同进程 32 个会话各自 `ApprovalRequested` 只发给绑定本 graph 的 `SessionApprover`，零交叉；
(2) 任何工具在收到明确 `allow` 前绝不执行；(3) `allow_always` 的 scope 由服务端显式记录且仅匹配该 scope，不扩大为全局放行。

## 5. 验证方法

1. 多 graph 并发隔离测试：两个不同 Scope 的 graph 同时触发 `write`，断言各自 Approver 收到各自 Ticket 且互不串线；其中一个答 Yes 另一个答 No，结果分别是文件创建成功与 `WF6001`。
2. ACP 选项映射契约测试：构造 `SessionApprover` 桥接 ACP 反向请求 fixture，验证 `allow-once` 放行、`reject-once` 拒绝（`WF6001`）、未知 `optionId` 被拒且继续等待。
3. `allow_always` scope 测试：第一次对 `/ws/dir/a.txt` 选「允许本目录」，随后写 `/ws/dir/b.txt` 不再询问，但写 `/ws/other/c.txt` 仍然询问。
4. 取消测试：审批挂起时调用 `TurnDriver.Interrupt`，断言 200ms 内工具返回取消/拒绝且文件未写，broker ticket 被关闭。

## 6. 测试方案

- **L1 单测**：`TestApprovalScopeOverridesGlobalHookPerGraph`、`TestACPPermissionOptionKindMapping`。
- **L3 引擎集成**：`TestConcurrentGraphApprovalsAreIsolated`、`TestApprovalAlwaysScopeBoundedToDirectory`。
- **L6 故障注入**：`TestApprovalCancelledOnInterruptLeavesFileUnchanged`、`TestApprovalUnknownOptionRejectedWithoutAutoAllow`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0809-1 | 审批回调来自 per-graph Scope 而非包级变量，32 并发会话互不漏票/抢答 | `TestApprovalScopeOverridesGlobalHookPerGraph`、`TestConcurrentGraphApprovalsAreIsolated` | ⬜ |
| AC-0809-2 | ACP `allow_once`/`reject_once` 正确映射放行与 `WF6001` 拒绝，选项 `kind`/`name` 语义一致 | `TestACPPermissionOptionKindMapping` | ⬜ |
| AC-0809-3 | `allow_always` 作用范围由服务端按声明 scope 记录且不越界，写其他目录仍需询问 | `TestApprovalAlwaysScopeBoundedToDirectory` | ⬜ |
| AC-0809-4 | turn 取消解除审批挂起且文件不变；未知 `optionId` 不触发批准 | `TestApprovalCancelledOnInterruptLeavesFileUnchanged`、`TestApprovalUnknownOptionRejectedWithoutAutoAllow` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 现状 `SetFrontendHook` / Grok `yoloMode` 注入 | wonderful（本 issue） |
|---|---|---|
| 并发隔离 | 包级全局 hook，多会话互相覆盖 | per-graph Scope 注入，多会话物理隔离 |
| 模式注入 | Grok 按客户端往共享 agent 注入 `yoloMode`（`protocol.rs:181`），跨客户端污染 | 审批策略绑定会话本身，与哪个客户端连入无关 |
| 协议标准 | `session/approval` 自造通知 | 标准 ACP `session/request_permission` 与四种 optionKind |

## 9. 溯源

- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— `session/request_permission`、`optionKind`、Agent owns remembered decisions、安全要求。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:507` — 权限列入共享交互。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:179` — `ClientCapabilities` 含 yolo/auto 模式注入。
- 本仓库：`internal/wfapproval/plugin.go`（包级 `frontendHook`）、`internal/wfapproval/policy.go`（`Allowlist`/`Broker`）。
- ADR 0010。

## 10. 风险与回滚

- 风险：替换 `SetFrontendHook` 时破坏上一轮已合入的 7 个前端审批测试 → 保留兼容包装并让 `wfapproval` 与 `wfrun` 既有测试全量回归。
- 回滚：Scope 未提供 `ScopeApprovalApprover` 时回落原全局 hook 逻辑。
