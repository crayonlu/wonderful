# 0104 — core.events: 事件总线与流式（类型化生命周期事件）

| 字段 | 值 |
|---|---|
| ID | 0104 |
| 插件 id | `core.events` |
| 插件类型 (PluginKind) | 内核内建类型（wf-core 事件总线，非可切换能力插件） |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0101 |
| blocks | #0701 |
| labels | `area:core`, `type:plugin`, `D8.1` |

## 1. 背景与目标

事件是引擎对外的唯一可观察面。若事件用字符串命名并携带 `unknown` 载荷，会出现：前端把 live 事件误当 durable 事实写入日志；流式中止时残留 delta 被拼进下一回合；慢消费者拖垮引擎（无背压）；schema 漂移导致下游静默丢字段。可观察故障包括 `stream-json` 输出同一事件在不同版本字段不同、TUI 显示的文本与重放不一致。

目标：在 `wf-core` 定义三域**全 Go 封闭 sum type**事件——`SessionEvent`（durable）、`AgentEvent`（live）、`CapabilityEvent`（seam）——带背压、generation 归属和稳定序列化 `wf.event.v1`。frontends 只订阅，不拥有引擎逻辑。覆盖 D8.1（`docs/006-sota-scorecard.md:105`）与 D2.3 的中断语义（`:33`）。

## 2. 参考实现剖析

- **[unverified] deepseek-harness**：任务点名的 `refs/deepseek-harness/docs/event-producer-consumer.md` 在锁定 SHA 的 checkout 中不存在（`find refs/deepseek-harness -iname '*event*'` 无此路径）；替代证据为 `refs/deepseek-harness/docs/architecture.md:75` 的 `pnpm gen-doc-graphs --print=event-producer-consumer` 生成命令，以及 `refs/deepseek-harness/docs/cordis-tutorial/04-events.md:80`–`:92` 的派发模式表（emit / parallel / serial / bail / waterfall 五种，模式是事件契约的一部分）。三域划分见 `refs/deepseek-harness/docs/architecture.md:63`–`:69`：Session events 是追加到日志的 durable facts，Agent events 携带 live Agent，Capability events 挂策略/适配器到 seam 而不导入 loop。`:106` 进一步列出 `turn/*`、`tool/*` 等 durable 事件与 `agent/*` live 事件的分界，并指出 `agent/assistant-stream` 是进程内瞬态、`agent/pre-step` 等是 waterfall。

- **deepseek-harness（续）**：派发 API 的类型化签名在 `refs/deepseek-harness/docs/cordis-api/events.md:8`（parallel）、`:31`（emit）、`:58`（serial）、`:81`（bail）、`:104`（waterfall）；`ctx.on()` 是 effect，随插件卸载自动移除（`refs/deepseek-harness/docs/cordis-tutorial/04-events.md:78`）。SDK 消费者只读 `session/event` 获取可重放数据（`refs/deepseek-harness/docs/agent-lifecycle.md:90`）。

- **pi**：`EventBus` 是 `emit(channel: string, data: unknown)`（`refs/pi/packages/coding-agent/src/core/event-bus.ts:3`–`:6`），基于 Node `EventEmitter`（`:1`），handler 异常被 `console.error` 吞掉（`:19`–`:24`），无背压、无类型、无 generation。`Agent` 侧的生命周期事件则带 `AbortSignal`（`refs/pi/packages/agent/src/agent.ts:198`），但不区分 durable/live。

- **grok-build**：终止原因被枚举为 `StopCancelledReason`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:329`），序列化为 snake_case（`:327`–`:328`），给出稳定 wire 值的先例。

小结：dsh 的三域划分与派发模式是最佳概念来源，但载荷是 TypeScript 声明合并、模式靠约定；pi 的总线最弱（字符串 + unknown + 吞异常）。wonderful 取 dsh 的三域，用 Go 封闭 sum type 与版本化 schema 固化，并补上 pi 缺失的背压与 generation。

## 3. wonderful 的 SOTA 设计

```go
// sketch
type SessionEvent interface{ sessionEvent() } // durable, 0105 写入日志
type UserTurnAdded struct {
    ID  MessageId
    Gen Generation
}
type ToolCallRecorded struct {
    ID  ToolCallId
    Gen Generation
}
type ToolResultRecorded struct {
    ID      ToolCallId
    Gen     Generation
    IsError bool
}
type CompactionApplied struct {
    Summary   string
    FirstKept int
}
type Rewind struct{ To Generation }
type SessionTurnFinished struct {
    Gen    Generation
    Reason ExitReason
}

type AgentEvent interface{ agentEvent() } // live, 前端只订阅
type StepStarted struct{ Gen Generation }
type TextDelta struct {
    Gen  Generation
    Text string
}
type ToolStarted struct{ ID ToolCallId }
type ToolFinished struct {
    ID ToolCallId
    OK bool
}
type AgentTurnFinished struct {
    Gen    Generation
    Reason ExitReason
}
type ErrorEvent struct{ Code WFCode }

type CapabilityEvent interface{ capabilityEvent() } // seam, 不导入引擎
type FsRead struct{ Path string }
type ToolsPre struct{ Name string }
type TelemetrySpan struct{}
```

- **全 enum**：三域都是 Go 封闭 sum type（interface + 变体 struct），`switch` 必须穷尽；新增变体是破坏性变更，必须升 `wf.event.v1` 次版本。
- **generation 归属**：`TextDelta.Gen` 与 `AgentTurnFinished.Gen` 共享 0101 的 `Generation`；消费者丢弃 `Gen < current` 的 delta，杜绝陈旧流拼接。
- **背压**：`EventBus` 用有界带缓冲 `chan Envelope`（容量 `cap`）；慢消费者收到 `Lagged(n)` 计数而非阻塞引擎，前端可据此请求重放 SessionEvent 补齐。
- **稳定序列化**：只序列化 `AgentEvent` + 终态 `RunResult` 到 `wf.event.v1`，字段顺序与枚举标签固定，golden 测试锁定字节。
- **订阅者不拥有引擎**：frontends 只实现 `EventSink`；policy 通过 `CapabilityEvent` 挂到 seam，不 import `wf-engine`（依赖规则见 `docs/002-architecture.md:130`–`:132`）。

错误码（event 专属 `WF41xx`，避免与 message 的 `WF400x` 撞号）：`WF4101` schema 版本不匹配、`WF4102` 事件通道 lag 超阈值、`WF4103` 陈旧 generation delta。

## 4. 接口与契约

```go
// sketch
// EventSink implementations must be goroutine-safe.
type EventSink interface {
    OnAgent(ctx context.Context, ev AgentEvent) error
}

type EventBus struct {
    TX  chan Envelope
    Cap int
}

type Envelope interface{ envelope() }
type SessionEnvelope struct{ Event SessionEvent }
type AgentEnvelope struct{ Event AgentEvent }
type CapabilityEnvelope struct{ Event CapabilityEvent }
```

```toml
[plugins.core.events]
channel_capacity = 1024
schema = "wf.event.v1"
drop_policy = "lag-counter"     # 不阻塞引擎
```

契约：
1. 同一 `SessionEvent` 序列在任意订阅者处顺序一致；`AgentEvent` 不写入日志。
2. 每个 live delta 带 generation；`AgentTurnFinished` 的 generation 等于该 turn 所有 delta 的 generation。
3. `wf.event.v1` 的字节输出对同一输入确定，跨版本变更需升 schema id。
4. 订阅者返回 error 不影响引擎推进，只记 `WF4002` 指标。

## 5. 验证方法

L1 测 `switch` 穷尽与序列化 golden；L3 用 fake provider 发 1000 个 delta，断言前端收到的 generation 单调且 lag 计数正确；L4 启动真实二进制输出 `stream-json`，断言 NDJSON 每行字段与 `wf.event.v1` 一致、`run_result` 唯一且终止原因正确；L6 注入慢消费者与陈旧 delta，断言引擎不被阻塞且陈旧 delta 被丢弃；L5 replay 断言 `SessionEvent` 重放产出的 messages 与引擎实际发出的一致（0105）。

## 6. 测试方案

- **L1** `events::tests::all_three_domains_are_enums`、`events::tests::schema_v1_byte_stable`、`events::tests::stale_generation_delta_dropped`。
- **L2** `events::conformance::sink_is_passive`（sink 不修改引擎状态）。
- **L3** `integration::delta_generation_monotonic`、`integration::slow_consumer_yields_lag_not_block`。
- **L4** `e2e::stream_json_matches_wf_event_v1`、`e2e::interrupt_emits_turn_finished_interrupted`。
- **L5** `golden::agent_event_stream_v1`。
- **L6** `fault::schema_version_mismatch_is_wf4001`。
- **L7** `proptest::event_order_preserved_across_subscribers`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0104-01 | 三域事件均为 Go 封闭 sum type，新增变体导致穷尽性检查失败（`switch` 穷尽） | `events::tests::all_three_domains_are_enums` | ✅ |
| AC-0104-02 | 同一输入下 `wf.event.v1` 序列化字节与 golden 相等 | `events::tests::schema_v1_byte_stable`、`golden::agent_event_stream_v1` | ✅ |
| AC-0104-03 | 陈旧 generation delta 被丢弃，不进入新 turn | `events::tests::stale_generation_delta_dropped` | ✅ |
| AC-0104-04 | 慢消费者只产生 `Lagged(n)`，引擎吞吐下降 < 5% | `integration::slow_consumer_yields_lag_not_block` | ✅ |
| AC-0104-05 | interrupt 后发出 `AgentTurnFinished{Reason: ExitInterrupted}` 且无 orphan | `e2e::interrupt_emits_turn_finished_interrupted` | ✅ |

## 8. 为什么这是 SOTA

对应 D8.1（`docs/006-sota-scorecard.md:105`）与 D2.3（`:33`）。dsh 有三域划分但靠 TypeScript 声明合并与事件模式约定，pi 是字符串 + unknown + 吞异常。wonderful 把三域变成类型、把 schema 变成版本化字节契约、把背压变成有界 channel 与 lag 计数。SOTA 来自**类型化 + 版本化 + 有界**，而不是更多事件种类。

## 9. 溯源

- `[unverified]` `refs/deepseek-harness/docs/event-producer-consumer.md` — 锁定 checkout 中不存在；依据 `refs/deepseek-harness/docs/architecture.md:75` 的生成命令与 `refs/deepseek-harness/docs/cordis-tutorial/04-events.md:80`–`:92` 的派发模式表替代。
- `refs/deepseek-harness/docs/architecture.md:63`, `:65`, `:67`, `:68`, `:69`, `:106` — 三域划分与 durable/live 分界。
- `refs/deepseek-harness/docs/cordis-api/events.md:8`, `:31`, `:58`, `:81`, `:104` — 五种派发 API 签名。
- `refs/deepseek-harness/docs/cordis-tutorial/04-events.md:78`, `:80` — 订阅生命周期与模式表。
- `refs/deepseek-harness/docs/agent-lifecycle.md:90` — SDK 消费 `session/event`。
- `refs/pi/packages/coding-agent/src/core/event-bus.ts:1`, `:3`, `:4`, `:5`, `:19`, `:23` — 字符串通道、unknown 载荷、吞异常。
- `refs/pi/packages/agent/src/agent.ts:198` — 生命周期事件带 AbortSignal。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:327`, `:329` — 稳定序列化先例。
- `docs/006-sota-scorecard.md:33`, `:105` — D2.3 / D8.1。

## 10. 风险与回滚

风险：有界 channel 在突发大量 delta 时产生 lag，前端需实现重放补齐；缓解：`Lagged(n)` 显式暴露并让前端可请求 `SessionEvent` 重放。`wf.event.v1` 冻结后新增字段需升版本；缓解：未知字段忽略、已知字段缺失报错。回滚：可禁用具体 frontends 插件，但事件总线本身是内核；回滚需回退 schema id 并重新生成 golden。后续项：与 0701 的 `stream-json` 输出格式、0105 的日志重放对齐字段命名。
