# 0807 — core.turn-driver: 常驻 Session Runtime 与 TurnDriver 显式 seam

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0807 |
| 插件 id | `core.turn-driver` |
| 插件类型 (PluginKind) | Core Turn Driver (explicit seam) |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0806 |
| blocks | 0813, 0817 |
| labels | `type:plugin`, `area:runtime`, `priority:P0` |
| 复用 (reuse) | 复用 `wfrun` 既有建图与 turn 逻辑、`wfcore.TurnEngine` 自带 Steer/FollowUp/Interrupt、现有 `wfcontrol` seam |

## 1. 背景与目标

C/S server 要持有一个活着的 session 反复对话、在 turn 运行中插话（steer）、打断（interrupt）和手动压缩，
但现在 `wfrun.Run` 是「建图 → 跑一轮 → 关图」的一次性函数，且 `TurnCtx.Chain` 写死 `"run"`。同时 `wf.control.v1` 的
`turn.steer`、`turn.interrupt`、`context.compact` 三个 op 因拿不到同进程活引擎一直返回 `WF8103`。
本 issue 在 core 里显式拆出可常驻复用的 `TurnDriver` seam，让 server 只面对接口、不碰引擎内部。

## 2. 参考实现剖析

- **grok-build**：leader 持有常驻 `Agent`（MvpAgent），客户端 ACP 请求被路由到常驻 actor 管理 turn 与状态（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:7`）。
- **pi**：`RpcCommand` 把 `prompt`（带 `streamingBehavior`）、`steer`、`follow_up`、`abort` 分成一等命令，并支持 `get_state`（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:22`–`:30`）。
- **claude-code-analysis**：`QueryEngine` 是无 UI 可实例化对象（`refs/claude-code-analysis/analysis/01-architecture-overview.md:239`），支持多轮与中断。
- **deepseek-harness**：`session/wait` 区分「根会话保持空闲」与 descendant 状态（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`），`session/query` 返回队列回执 `{kind:"prompt"}`（`:65`）。

小结：常驻 session runtime 应具备每会话串行队列、明确的空闲/运行状态、跨 turn 稳定的 `ChainID` 和显式 `TurnDriver` 接口。

## 3. wonderful 的 SOTA 设计

1. **Runtime 生命周期拆分**：
   - `OpenRuntime(ctx context.Context, req wfcli.HeadlessRequest) (TurnDriver, error)`：经 Scope 解析配置与 SessionID（0806）、一次性建图
     `InstantiateContext`、绑定 durable Session/Conversation、引擎、`Compactor`、hooks、`wfplan.Gate`，生成稳定 `ChainID`。
   - 方法：`SubmitPrompt(ctx, prompt, sink)`（若正在跑则入队 FIFO，绝不打断当前 turn）、`Steer`（`engine.Steer(ChainID, ...)`）、
     `FollowUp`、`Interrupt`（`engine.Interrupt(ChainID, ...)` 幂等）、`Compact(instructions)`（调 `wfcore.Compactor` 真实压缩并广播事件）、
     `PlanGate()`、`State()`、`Close()`（取消当前 turn 并幂等 Shutdown 图）。
2. **`wfrun.Run` 薄封装**：改为 `OpenRuntime` + 一次 `SubmitPrompt` + `defer Close()`；`HeadlessRequest` 的 `Plan`、`Resend`、`PdfPages`、`ApprovalSink` 等行为原样保留，字节级 replay 测试继续通过。
3. **接通 `wf.control.v1` 三个 WF8103 op**：`Runtime` 暴露把 `ControlCtx.Turn` / `ControlCtx.Compact` 指向该运行实例的绑定函数；
   server 在 `TurnDriver` 上做 `_com.wonderful/op/call` 时注入这些 seam，`turn.steer`、`turn.interrupt`、`context.compact` 变为真实执行；
   一次性 `wf op call`（无 Runtime）仍返回 `WF8103`。
4. **事件流**：`SubmitPrompt` 支持挂接多路 `EventSink`（fanout），供 server 的 `EventHub`（0810）消费。

## 4. 接口与契约

```go
type RuntimeState string
const (
    RuntimeIdle        RuntimeState = "idle"
    RuntimeRunning     RuntimeState = "running"
    RuntimeNeedsInput  RuntimeState = "needs_input"
    RuntimeClosed      RuntimeState = "closed"
)
type TurnDriver interface {
    SessionID() string
    ChainID() string
    State() RuntimeState
    SubmitPrompt(ctx context.Context, prompt string, sink wfcore.EventSink) (wfcli.HeadlessResponse, error)
    Steer(ctx context.Context, text string) error
    FollowUp(ctx context.Context, text string) error
    Interrupt(ctx context.Context) error
    Compact(ctx context.Context, instructions string) error
    Close() error
}
func OpenRuntime(ctx context.Context, req wfcli.HeadlessRequest) (TurnDriver, error)
```

不变量：(1) 同一 `TurnDriver` 的并发 `SubmitPrompt` 严格串行；(2) `Steer`/`FollowUp` 的消息在后续 provider 请求中可见且 `ChainID` 不变；
(3) `Close()` 幂等释放资源；(4) 新建 Runtime 不调用 `os.Setenv`。

## 5. 验证方法

1. fake provider 脚本驱动同一 `Runtime` 连跑 3 轮：断言第 2、3 轮请求包含第 1 轮 assistant/tool 历史且只建一次图。
2. Steer/Interrupt：慢流式输出期间调 `Steer("改用中文")` → 后续请求包含该 steer 消息；调 `Interrupt` → 以 `ExitInterrupted` 结束并回到 `RuntimeIdle`。
3. 对绑定 Runtime 的 `ControlCtx` 调 `turn.steer`/`turn.interrupt`/`context.compact`，断言不返回 `WF8103` 且生效。
4. 回归：`tests/wfrun` 全套通过。

## 6. 测试方案

- **L1 单测**：`TestRuntimeStateTransitions`、`TestRuntimePromptQueueSerializes`。
- **L3 集成**：`TestRuntimeReusesGraphAcrossThreeTurns`、`TestRuntimeSteerReachesNextRequest`、`TestRuntimeInterruptLeavesIdle`。
- **L2 控制面**：`TestRuntimeBacksControlTurnAndCompactSeams`。
- **L6 故障注入**：`TestRuntimeCloseDuringPromptIsIdempotent`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0807-1 | 一次建图支持 ≥3 轮连续对话且历史完整，`wfrun.Run` 薄封装保持原测试全绿 | `TestRuntimeReusesGraphAcrossThreeTurns` | ⬜ |
| AC-0807-2 | 运行中 `Steer` 到达后续请求、`Interrupt` 回到 idle，`ChainID` 稳定不变 | `TestRuntimeSteerReachesNextRequest`、`TestRuntimeInterruptLeavesIdle` | ⬜ |
| AC-0807-3 | `turn.steer`/`turn.interrupt`/`context.compact` 在绑定 Runtime 时真实执行而非 `WF8103` | `TestRuntimeBacksControlTurnAndCompactSeams` | ⬜ |
| AC-0807-4 | 并发 prompt 串行执行，`Close` 在 turn 中调用幂等且无数据竞争 | `TestRuntimePromptQueueSerializes`、`TestRuntimeCloseDuringPromptIsIdempotent` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader | wonderful（本 issue） |
|---|---|---|
| Turn 连续性 | 常驻 actor（`leader/mod.rs:7`） | 显式 `TurnDriver` + 稳定 `ChainID` 贯穿 Steer/Interrupt |
| 控制面诚实性 | 命令直接挂 actor | 接通原 WF8103 的 3 个 control op；无 Runtime 时仍诚实报 WF8103 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:7` — leader 常驻 agent。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:22` — pi prompt/steer/follow_up/abort 分类。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:25` — abort 命令。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — session 空闲与 parked 语义。
- `internal/wfcore/capabilities.go:51`（本仓库 TurnEngine 接口）。
- ADR 0010。

## 10. 风险与回滚

- 风险：抽取 `wfrun.Run` 时漏掉 `SetAgent`、`checkpoint`、compaction 后状态更新 → 完整抽为 Runtime 私有方法，用现有 replay 字节相等测试兜底。
- 回滚：`TurnDriver` 是新增接口，`wfrun.Run` 一旦回归直接回退实现。
