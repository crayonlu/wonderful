# 0808 — core.ask-bridge: ask_user 远程问答显式插入 seam

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0808 |
| 插件 id | `core.ask-bridge` |
| 插件类型 (PluginKind) | Core Ask Bridge (explicit seam) |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0806, 0807 |
| blocks | 0814, 0824 |
| labels | `type:plugin`, `area:runtime`, `priority:P1` |
| 复用 (reuse) | 复用已有 `wfask.Handler` 接口（`internal/wfask/ask.go`）与四种 `AskOutcome` 类型，不改问答校验逻辑 |

## 1. 背景与目标

Dashboard 的核心价值之一是「哪个 agent 在等人回答」（Needs input）。审批之外，模型调用 `ask_user` 提问也是阻塞交互。
但今天 `wfask` 插件初始化时 handler 为 nil（`internal/wfask/plugin.go` 中 `New(cfg, nil)`），非交互环境直接按
`WF_ASK_HEADLESS_POLICY`（默认 `no_response`）返回，server 无法把问题发给客户端并等回答。本 issue 用显式 Handler seam 接通这条路径。

## 2. 参考实现剖析

- **grok-build**：leader 把交互反向请求（含 `x.ai/ask_user_question`）视为共享交互广播给所有订阅客户端，先到先得（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:507`），
  并用 `InteractionResolved` 广播让其他客户端撤回弹窗（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/tests/interactions.rs:5`）。
- **pi**：交互工具通过 UI 上下文把对话框代理到当前终端；无 UI 时走 headless 默认策略。
- **claude-code-analysis**：工具执行前的权限/问答阻塞等待用户输入（`refs/claude-code-analysis/analysis/01-architecture-overview.md:14` 分层图）。
- **deepseek-harness**：带 parked input 的 idle 会话保持驻留而不被当成普通运行中 turn（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`）。

小结：远程 `ask_user` 必须是可观察、可重放、可取消、可超时的阻塞状态；客户端断线时绝不能自动替用户选答案。

## 3. wonderful 的 SOTA 设计

1. **显式 Scope 注入 Handler（不改问答核心）**：给 `wfask.Service` 增加公开 `SetHandler(h Handler)`；插件 `Init` 检查 Scope 中的
   `wfask.Handler`（键 `ScopeAskHandler`），有则 `p.svc.SetHandler(h)`。无 Scope Handler 时保持原 headless policy，CLI 行为零变化。
2. **远程协议形态**：server 组装网络 Handler，向客户端发反向请求 `_com.wonderful/session/ask_user`，参数含
   `{sessionId, interactionId, questions:[...]}`（`questions` 复用 `wfask` 的字段：`id`、`question`、`options`、`multi_select`、`allow_custom`），
   返回 `{answers:[{id, selected, custom}], cancelled:bool}`（映射回 `wfask.Answered` / `wfask.Cancelled`）。
3. **NeedsInput 联动**：进入远端 `Ask` 时立即触发 Runtime 状态变为 `needs_input`（0812 消费），回答或取消后恢复 `working`/`idle`。
4. **取消与 fail-closed**：
   - turn 被 `Interrupt`/`session/cancel` 取消时立即回 `wfask.Cancelled{Reason:"turn cancelled"}`，不残留阻塞。
   - 超时（可配，默认 10 分钟）返回 `wfask.TimedOut`，绝不自动选第一项。
   - 答案校验：未知 `id`、`selected` 不在 options 且非 `custom`、多选数量不符 → 拒绝本次应答（回 `-32602`），保持挂起直到收到合法答案。

## 4. 接口与契约

```go
// internal/wfask 新增
func (s *Service) SetHandler(h Handler)

// Scope 键（0806 ScopeKey）
const ScopeAskHandler ScopeKey = "ask_handler" // 值为 wfask.Handler
```

不变量：(1) 每次 `Ask` 恰有一个终态 `AskOutcome`；(2) 远端回答每个 `id` 必须属于原问题集合；(3) 取消立即解除阻塞；
(4) `Ask` 挂起期间 `TurnDriver` 可观测为 NeedsInput。

## 5. 验证方法

1. 用脚本化假 Handler 经 Scope 注入 graph，跑真实 `ExecuteBatch` 执行 `ask_user` 工具：断言模型收到答案文本且自定义文本/多选原样传递。
2. 取消测试：Handler 阻塞在 `select <-ctx.Done()`，调 `TurnDriver.Interrupt`，断言 200ms 内返回。
3. 超时与非法答案测试：超时回 `TimedOut`；非法答案被拒且不唤醒工具，直到合法 answer 到达。

## 6. 测试方案

- **L1 单测**：`TestAskScopeHandlerTakesPrecedenceOverHeadlessPolicy`、`TestAskOutcomeTypesPreserved`。
- **L3 集成**：`TestAskUserRemoteHandlerAnswersThroughRegistry`。
- **L6 故障注入**：`TestAskRemoteCancelledOnTurnInterrupt`、`TestAskRemoteTimeoutReturnsTimedOut`、`TestAskRejectsMalformedAnswerIDs`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0808-1 | Scope 注入 `wfask.Handler` 后 `ask_user` 通过 Handler 取答案而非 headless 默认策略 | `TestAskScopeHandlerTakesPrecedenceOverHeadlessPolicy` | ⬜ |
| AC-0808-2 | 单选、多选、自定义文本与多问题批量答案原样到达模型工具结果 | `TestAskUserRemoteHandlerAnswersThroughRegistry` | ⬜ |
| AC-0808-3 | turn 取消在 200ms 内解除挂起 `Ask` 并返回取消 outcome | `TestAskRemoteCancelledOnTurnInterrupt` | ⬜ |
| AC-0808-4 | 超时返回 `TimedOut`；未知 question id 的答案被拒绝且不关闭挂起问题 | `TestAskRemoteTimeoutReturnsTimedOut`、`TestAskRejectsMalformedAnswerIDs` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 现状 CLI headless | wonderful（本 issue） |
|---|---|---|
| ask_user 远端化 | handler 恒 nil，headless 丢弃问题 | 显式 Scope 注入 Handler，协议挂起等真实用户 |
| 失败安全 | NoResponse 立刻返回 | 超时/取消显式区分，绝不自动选默认项冒充同意 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:507` — ask_user 归入共享交互。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/tests/interactions.rs:5` — 撤销其他窗口问题弹窗测试。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — parked input 驻留状态。
- 本仓库：`internal/wfask/ask.go`、`internal/wfask/plugin.go`。
- ADR 0010。

## 10. 风险与回滚

- 风险：CLI headless 被误注入 → 仅当 Scope 显式提供 Handler 时生效，CLI 路径不注入。
- 回滚：不设 Scope 键时 `New(cfg, nil)` 原行为不变。
