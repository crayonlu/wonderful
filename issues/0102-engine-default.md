# 0102 — engine.default: 回合引擎 step/steer/follow-up/interrupt/loop guard

| 字段 | 值 |
|---|---|
| ID | 0102 |
| 插件 id | `engine.default` |
| 插件类型 (PluginKind) | TurnEngine |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| SOTA level | SOTA-verified for D2 (AC-0102-01..06 tests, storage-first via 0105) |
| depends-on | #0101, #0103 |
| blocks | #0104, #0301 |
| labels | `area:engine`, `type:plugin`, `D2` |

## 1. 背景与目标

回合引擎是用户控制的唯一入口，但"steer / follow-up / interrupt"在参考实现里语义黏糊：steer 是否重启 turn、follow-up 是否新建 run、interrupt 时飞行中的工具结果如何闭合，都依赖模式或宿主。可观察故障包括：用户在工具执行期间输入被当成下一轮 prompt 而重启 turn；最终答复后排队的消息丢失；Ctrl+C 后会话日志留下 `ToolCall` 无 `ToolResult`；模型重复同一失败工具直到耗尽预算。

目标：实现 `TurnEngine` interface 的默认插件，明确定义四件事：外层 follow-up 循环 + 内层 steering 队列；Steer 在 tool 批结束后、下一请求前 append 用户消息且**不重启 turn**；FollowUp 在最终答复后继续**同一 run**；Interrupt 取消在飞的模型与工具、闭合 pending tool_result、退出原因 `interrupted`。再加确定性 loop guard：同签名同错误 N 次先提醒后暂停。并行工具结果按调用序投影（执行仍并发）。覆盖 D2.1–D2.4（`docs/006-sota-scorecard.md:31`–`:35`）。

## 2. 参考实现剖析

- **pi**：`Agent` 拥有两条独立队列 `steeringQueue` / `followUpQueue`（`refs/pi/packages/agent/src/agent.ts:199`–`:200`），`steer()` 与 `followUp()` 分别入队（`:313`–`:320`），两者可用不同 `QueueMode`（`:294`–`:309`；模式定义见 `refs/pi/packages/agent/src/types.ts:49`–`:54`）。`runLoop()` 是双层循环：外层 `while(true)` 处理 follow-up（`:187`–`:188`），内层 `while (hasMoreToolCalls || pendingMessages.length > 0)` 处理工具与 steering（`:191`–`:192`）。steering 在 `prepareNextTurn` 之后、下一次请求之前注入（`:210`–`:224`），且只在先前轮询为空时才再次轮询，避免 one-at-a-time 模式一次投递两条（`:211`–`:213`）。请求由注入 `StreamFn` 产生（`:250`；`refs/pi/packages/agent/src/stream-fn.ts:11`–`:19`）。`FinishTurn` 回调可在 `turn_end` 前要求再发一次请求（types.ts:150–`:158`）。`length` 停止时所有工具调用被判失败而非执行（agent-loop.ts:270–`:283`）。

- **grok-build**：`Agent` 构造后基本不可变（`refs/grok-build/crates/codegen/xai-grok-agent/src/agent.rs:14`），循环策略下沉到配置：`max_turns` 字段（`:740`）在反序列化时拒绝 0（`:636`）。终止原因被类型化：`StopCancelledReason::{UserInterrupt, MaxTurns, NoProgress}`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:329`–`:334`），并按用户/运行时归类（`:346`–`:352`）。这只给出 guard 的**出口枚举**，未给出"先提醒"的确定性阶梯。

- **claude-code-analysis**：工具按并发安全性分批，结果先做 UI 呈现、再规范化回流模型（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:31`–`:59`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:346`）。属闭源第三方分析，仅作行为对照。

- **deepseek-harness**：`Agent` 把 durable inbox 建成两个有序 pending 列表 `nextTurn` / `nextStep`（`refs/deepseek-harness/docs/subsystems/core.md:272`–`:278`）；`followup()` / `steer()` / `inject()` 是同一 `send()` 的固定预设别名（`:116`–`:125`）。生命周期图显示 followup 唤醒 driver、开 `turn/start`，step 内取 next-step 输入并重跑 pre-step（`refs/deepseek-harness/docs/agent-lifecycle.md:19`–`:27`、`:72`–`:77`），steering 经过同一 waterfall（`:88`）。崩溃中的 turn 由 resume 侧追加合成 `turn/end { reason: interrupted }` 闭合（`refs/deepseek-harness/docs/subsystems/persistence.md:110`–`:112`）。

小结：pi 的队列语义最清晰但依赖宿主回调；dsh 的 inbox 抽象好但 step 重跑 pre-step 使"不重启 turn"变得模糊；grok 只有终止枚举。wonderful 借用 pi 的双队列和 dsh 的 durable inbox，但把三者语义写成类型化状态机并加确定性 guard。

## 3. wonderful 的 SOTA 设计

```go
// sketch
type Control interface{ control() }
type ControlSteer struct{ Items []Item }
type ControlFollowUp struct{ Items []Item }
type ControlInterrupt struct{ Cause Cause }

type ExitReason interface{ exitReason() }
type ExitStop struct{}
type ExitToolUse struct{}
type ExitInterrupted struct{}
type ExitPausedByGuard struct{}
type ExitError struct{ Code WFCode }

type TurnOutcome struct {
    Chain      ChainId
    Reason     ExitReason
    Generation Generation
}

type TurnEngine interface {
    Plugin
    RunTurn(ctx context.Context, cx *TurnCtx) (TurnOutcome, error)
    Steer(ctx context.Context, chain ChainId, items []Item) error
    FollowUp(ctx context.Context, chain ChainId, items []Item) error
    Interrupt(ctx context.Context, chain ChainId, cause Cause) error
}
```

状态机（单 run 内 `chain` 不变）：

1. `Idle → TurnStart`：从 durable inbox 取 next-step 输入；steering 在 tool 批结束后注入，append 到 `Conversation`，发 `StepStarted{Gen}`，**不发新的 `TurnStarted`**。
2. `TurnStart → Request`：唯一一次 provider 请求；流式 delta 带 generation（0101/0104）。
3. `Request → ToolBatch`：并行执行工具，结果按 `ToolCall` 出现顺序写回投影（D2.5 的执行并发/投影保序分离）。
4. `ToolBatch → Request` 或 `→ TurnEnd`：若 steering 队列非空先注入再请求；否则结束 turn。
5. `TurnEnd → FollowUp`：若同 run 的 follow-up 队列非空，继续下一 turn，`chain` 不变；否则 `ExitStop`。
6. 任意态 `Interrupt`：先取消 provider stream 与工具 goroutine，再为每个 pending `ToolCall` 合成 `ToolResult{IsError: true, Synthetic: true}`（0101 的兜底），最后 `ExitInterrupted`。

Loop guard：对每个 `ToolCall` 计算稳定签名 `sha256(tool_name || canonical(arguments))`；同一签名 + 同一错误码在滑动窗口内出现 N 次（默认 3，可配置）→ 先向模型插入一条提醒 Item（`WF9001` 语义），再出现 N 次 → `ExitPausedByGuard`。计数来自 durable 投影而非内存，重放后仍一致。

相对参考更强：pi 的 follow-up 靠外层 while + 宿主回调，dsh 的 steering 走 waterfall 可改写输入；wonderful 把"不重启 turn / 同 run / 闭合 pending"写成状态转移与不变量，并由 fuzz 检查。

错误码（engine 专属 `WF9xxx`）：`WF9001` guard 提醒、`WF9002` guard 暂停、`WF9003` interrupt 期间工具未闭合、`WF9004` 未知 chain。

## 4. 接口与契约

```go
// sketch
type EngineConfig struct {
    LoopGuardWindow    int       // default 8
    LoopGuardThreshold int       // default 3
    SteerMode          QueueMode // All | OneAtATime
    FollowUpMode       QueueMode
    ToolTimeout        time.Duration
}
```

```toml
[plugins.engine.default]
loop_guard_window = 8
loop_guard_threshold = 3
steer_mode = "one-at-a-time"
follow_up_mode = "all"
tool_timeout_ms = 120000
```

契约：
- Steer 注入点唯一：tool 批结束之后、下一次 `Request` 之前，且必须产生 `StepStarted{Gen}` 而非 `TurnStarted`。
- FollowUp 只在前一个 turn 的 `AgentTurnFinished` 之后消费，且 `chain` 不变。
- Interrupt 后 `Project(log)` 必须无 orphan（0101 AC-0101-02），且 `ExitReason` 只能是 `ExitInterrupted`。
- 并行工具结果写入投影的顺序等于 `Assistant` 消息中 `ToolCall` 的顺序。

## 5. 验证方法

L3 用 fake provider 脚本驱动：先返回 tool call，测试在工具执行中调用 `Steer()`，断言下一个请求体里用户消息位于 tool result 之后且只有一个 `TurnStarted`；再在最终答复后调用 `FollowUp()`，断言 `chain` 不变。L6 在 stream 中间注入 `Interrupt()`，断言 model+tool 均被取消、pending tool result 闭合、退出码为 `interrupted`。L7 随机生成 steer/follow-up/interrupt 交错序列，断言不变量。guard 用确定性脚本：同一签名连发 N 次，断言先提醒后暂停。

## 6. 测试方案

- **L1** `engine::tests::steer_does_not_restart_turn`、`engine::tests::follow_up_keeps_chain_id`、`engine::tests::guard_signature_is_stable`。
- **L2** `engine::conformance::turn_engine_contract`（generic over `TurnEngine` interface）。
- **L3** `integration::steer_injected_after_tool_batch_before_next_request`、`integration::follow_up_after_final_answer_same_run`、`integration::parallel_results_in_call_order`。
- **L4** `e2e::interrupt_via_cli_closes_pending_results`（真实二进制 + fake provider）。
- **L6** `fault::interrupt_during_stream_and_tool`、`fault::guard_warn_then_pause_at_n`。
- **L7** `proptest::control_sequence_preserves_pairing_and_generation`。
- **L8** `bench::turn_overhead`（与 1002 共享）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0102-01 | steer 后请求体中用户消息位于 tool result 之后，且 `TurnStarted` 计数不增加 | `TestSteerInjectedAfterToolBatchBeforeNextRequest` | ✅ |
| AC-0102-02 | follow-up 继续后 `chain` 不变，`RunResult.StopReason` 仍为最终答复 | `TestFollowUpKeepsChain` | ✅ |
| AC-0102-03 | interrupt 取消 model+tool、无 orphan tool call、`ExitInterrupted` | `TestInterruptClosesPendingToolCalls` | ✅ |
| AC-0102-04 | 同签名同错误 N 次先产生一条提醒、再产生 `ExitPausedByGuard`，重放结果一致 | `TestGuardWarnThenPause` | ✅ |
| AC-0102-05 | 并行工具乱序完成后，投影顺序等于调用顺序 | `TestParallelToolsResultsInCallOrder` | ✅ |
| AC-0102-06 | 设置 `TurnCtx.Log` 时 assistant/tool result/turn end 先 commit 再继续；请求 == 已提交上下文；恢复幂等 | `TestEngineCommitBeforeContinue`、`TestRecoverClosesInterruptedTurnIdempotently` | ✅ |
| AC-0102-08 | `TurnOutcome.Usage` 汇总整个 turn 的 provider usage；`MaxTurns` 约束总请求数（工具循环也停）；每个 text delta 进入 agent sink | `TestRunExecutesOneTurn`、`TestRunMaxTurns`、`TestAskUnderHeadlessRun`、`TestBinaryRunMaxTurnsExit3` | ✅ |
| AC-0102-07 | 同一 chain 并发 `RunTurn` 返回 `WF9005`；并发 `Steer`/`FollowUp` 无数据竞争 | `TestOneRunPerChain` | ✅ |

## 8. 为什么这是 SOTA

对应 D2（`docs/006-sota-scorecard.md:31`–`:39`）。pi 有双层循环但语义由宿主回调决定；dsh 的 inbox 是 durable 但 step 可重跑 pre-step，steer 边界不唯一；grok 只有 `MaxTurns`/`NoProgress` 终止枚举，无"先提醒"阶梯。wonderful 给出唯一注入点、同 run 保证、闭合式中断与可配置确定性 guard，并逐条转成 AC 与故障注入测试。SOTA 来自**语义无歧义 + 可机械验证**，不是来自更多功能。

## 9. 溯源

- `refs/pi/packages/agent/src/agent.ts:199`, `:200`, `:294`, `:313`, `:318` — 双队列与 steer/followUp API。
- `refs/pi/packages/agent/src/agent-loop.ts:184`, `:187`, `:191`, `:210`, `:211`, `:250`, `:270`, `:296`, `:311` — 双层循环、注入点、follow-up 与取消路径。
- `refs/pi/packages/agent/src/types.ts:49`, `:150` — QueueMode 与 FinishTurn 契约。
- `refs/pi/packages/agent/src/stream-fn.ts:11`, `:15` — StreamFn 注入缝。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/agent.rs:14`、`:740`、`:636` — Agent 不可变与 max_turns 校验。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:329`, `:333`, `:334`, `:346` — 终止原因类型化。
- `refs/deepseek-harness/docs/subsystems/core.md:116`, `:272` — followup/steer/inject 预设与 inbox 双列表。
- `refs/deepseek-harness/docs/agent-lifecycle.md:19`, `:24`, `:53`, `:72`, `:88` — turn/step 生命周期与 steering 路径。
- `refs/deepseek-harness/docs/subsystems/persistence.md:110` — interrupted 闭合事实。
- `docs/006-sota-scorecard.md:31` — D2 判据。

## 10. 风险与回滚

风险：把 steer 固定为单一注入点可能与某些宿主期望（在 tool 执行中途插入）冲突；缓解：通过 `engine.default` 配置暴露 `steer_mode`，但注入点不开放。Interrupt 期间工具可能不可取消（外部进程）；缓解：取消信号下发后等待 `tool_timeout`，超时则以 `synthetic` 结果闭合并记 `WF9003`。Loop guard 阈值过低会误伤合法重试；默认 3 且可配置。回滚：本插件可通过 `[plugins] disable = ["engine.default"]` 关闭，回落到测试用 engine；但 0104 的事件语义需同步冻结。后续项：与 0301 的并行工具执行器对接 D2.5。
