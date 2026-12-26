# 0817 — server.control-bridge: wf.control.v1 桥接与按会话能力鉴权

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0817 |
| 插件 id | `server.control-bridge` |
| 插件类型 (PluginKind) | Control Surface Bridge |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0803, 0807, 0813 |
| blocks | 0829, 0833 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 直接复用已有 `internal/wfcontrol`（`Dispatch`、41 个 op 目录、`Ops` JSON Schema 与 `WF8101/8102/8103/8104`）；零重写 |

## 1. 背景与目标

TUI（以及未来 GUI）的 slash 命令（`/compact`、`/model`、`/plan`、`/usage` 等）不应该各自实现语义，也不应该直接往模型发 `/xxx` 文本。
仓库已经有 41 个 typed control op（`wf.control.v1`）与严格 JSON Schema 校验。本 issue 定义 server 如何把这套控制面通过 C/S 协议暴露给客户端，
同时把其中依赖「当前活跃会话 Runtime」的 op 绑定到正确的 session 上。

## 2. 参考实现剖析

- **grok-build**：Grok 把命令分 builtin（agent shell 与 pager）与 skill 来源（见 deferred 0802 参考，但核心是后端动作应走结构化命令而非 prompt 文本）。
- **pi**：`RpcCommand` 是显式 union（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:20`），控制命令与 prompt 严格分开——`prompt` 只发用户文本，`compact`/`set_model` 等是独立 command。
- **claude-code-analysis**：101 个 slash 命令与 UI 组件交织（deferred 0802 已指出的反面模式），导致非 TUI 的 SDK 难以复用命令语义。
- **deepseek-harness**：`session/prompt` 明确不做原生 slash 路由（`refs/deepseek-harness/packages/sdk/protocol/README.md:67`）；识别出命令时 `session/query` 返回 `{kind:"command", execution}` 而普通文本返回 `{kind:"prompt", messageId}`（同文件 `:65`），把「命令」与「prompt」分成两种结构清晰的返回。

小结：slash 字符串只是客户端的输入语法糖；跨过 C/S 协议后必须变成 `{op, args}` 调用 `core.control`，与 prompt 通道完全分离。

## 3. wonderful 的 SOTA 设计

1. **桥接方法 `_com.wonderful/op/call`**：请求 `{sessionId?: string, op: string, args: object}`，响应 `{ok: true, result: <JSON>}` 或 JSON-RPC error（`data.code` 透传 `WF8101`/`WF8102`/`WF8103`/`WF8104`）。
   server 端处理顺序固定：解析 op 是否在目录（`WF8101`）→ 校验参数 JSON Schema（`WF8102`）→ 校验调用能力 mask（`WF8104`）→ 绑定会话 `ControlCtx` 执行。
2. **`ControlCtx` 按会话绑定**：server 为该请求构造专属 `ControlCtx`（绝不共享全局指针）：
   - `Session` / `Conv` 绑定目标 session 的持久库（若 op 需要 session 且会话未加载，则按只读打开 `OpenDetached` 用完关闭）；
   - 若目标 session 有活跃 `TurnDriver`（0807），把 `ControlCtx.Turn`、`Plan`、`Compact` 等运行时 seam 指向该实例的 `SubmitPrompt/Steer/Interrupt/Compact/PlanGate`；
   - 非 session 级 op（`memory.*`、`schedule.*`、`skill.list`、`usage.get`、`mcp.list`、`doctor.run`、`model.list`）复用 0807/现有 `wfcli` 的真实 seam（抽取 `wireRealSeams` 为可复用公开函数供 server 调用，避免复制粘贴两套）。
3. **能力与信任边界**：TUI 默认会话的 `ControlCtx.Caps` 由 server 策略决定（默认与本地用户一致，但 `secrets` 等敏感 capability 默认不授予前端 op 调用）；
   托管锁定配置（`0602` policy）仍然优先生效——任何被托管禁用的 op 返回原有拒绝码。
4. **slash 永不进模型**：契约测试断言通过 `_com.wonderful/op/call` 执行的命令不会往 provider 的 `messages` 里写入以 `/` 开头的伪用户指令（除非 op 本身设计为 prompt 模板）。
5. **目录发现**：提供 `op.list` 与 `op.describe`（本身就在 `core.control` 目录内）给 TUI slash 菜单拉取可执行命令的 `id`、`summary`、`args_schema` 与参数提示（0829 消费）。

## 4. 接口与契约

```json
// 请求 _com.wonderful/op/call
{"jsonrpc":"2.0","id":"req-1","method":"_com.wonderful/op/call",
 "params":{"sessionId":"s1","op":"context.compact","args":{"instructions":"保留未完成的代码任务"}}}
// 响应
{"jsonrpc":"2.0","id":"req-1","result":{"ok":true,"result":{}}}
```

不变量：(1) 未知 op 返回 `WF8101`、非法参数返回 `WF8102`、能力不符返回 `WF8104`（与本地 `core.control` 完全同码）；
(2) 携带 `sessionId` 的运行态 op 作用于该 session 自己的引擎实例，不影响其他 session；(3) 并行 20 个不同会话调用互不污染 `ControlCtx`。

## 5. 验证方法

1. 桥接参数与错误码一致性测试：同一组合法/非法请求分别直接调 `wfcontrol.Dispatch` 与走 server `_com.wonderful/op/call`，断言返回码和结果 JSON 完全一致。
2. session 绑定测试：两个 session A、B 同时存在，向 A 调 `session.rename` 或 `turn.steer` 等 session 级操作，断言只有 A 的 durable state/引擎发生变化，B 无变化。
3. 上下文压缩闭环：对正在持有 Runtime 的 A 调 `context.compact`，断言 A 的 durable log 出现压缩摘要且下一次模型请求历史变短。
4. slash 隔离测试：发送 `/compact` 字符串经 UI 映射器转成 `context.compact` op 调用后，断言 fake provider 收到的最后一条 user 消息**不是** `"/compact"`。

## 6. 测试方案

- **L1 单测**：`TestControlBridgeMatchesDispatchErrorCodes`、`TestControlBridgeRejectsUnknownOp`。
- **L3 集成**：`TestControlBridgeBindsSessionRuntimeForCompactAndSteer`、`TestControlBridgeConcurrentSessionsIsolated`。
- **L6 权限测试**：`TestControlBridgeDeniesCapabilityLessOps`、`TestSlashNeverReachesModelAsPromptText`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0817-1 | `_com.wonderful/op/call` 与本地 `wfcontrol.Dispatch` 对同输入给出一致的返回或 `WF8101/8102/8104` 错误码 | `TestControlBridgeMatchesDispatchErrorCodes` | ⬜ |
| AC-0817-2 | 会话级与 Runtime 级 op 绑定正确的 session 实例，并发 20 会话互不污染状态 | `TestControlBridgeConcurrentSessionsIsolated` | ⬜ |
| AC-0817-3 | 有 Runtime 时 `context.compact`/`turn.steer` 经 control 桥接真实生效 | `TestControlBridgeBindsSessionRuntimeForCompactAndSteer` | ⬜ |
| AC-0817-4 | slash 文本只解析为 op 调用，绝不作为 `/...` 文本 prompt 发给模型 | `TestSlashNeverReachesModelAsPromptText` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Claude Code slash（UI 与命令耦合） | wonderful（本 issue） |
|---|---|---|
| 命令语义归属 | UI 组件直接改状态 | 全部走服务端 typed `wf.control.v1` + JSON Schema |
| headless 一致性 | SDK 难复用 TUI 命令 | TUI slash 与 `wf op call` 调同一实现，结果等价 |

## 9. 溯源

- `refs/deepseek-harness/packages/sdk/protocol/README.md:67` — `session/prompt` 不做原生 slash 路由。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:65` — `session/query` 区分 prompt 回执与 command 结果。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:20` — pi 显式 `RpcCommand` 命令集。
- 本仓库：`internal/wfcontrol/catalog.go`（41 op 目录）、`internal/wfcli/opseams.go`（`wireRealSeams` 与仍报 WF8103 的 seam 说明）、`internal/wfcli/op.go:131`（`runOpServe` 可复用模式）。

## 10. 风险与回滚

- 风险：`wireRealSeams` 目前在 `internal/wfcli` 且开全局库（memory/schedule），server 并发调用多次 `Open` SQLite 库开销与争锁 → 在桥接时复用单实例 Store（Runtime 或 server 级共享 Store）而非每次重开（实现时注意文件锁与 WAL）。
- 回滚：`_com.wonderful/op/call` 为独立扩展方法，失败不影响 `session/prompt` 与流式事件主链路。
