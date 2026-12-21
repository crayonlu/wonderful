# 0701 — interop.headless: Headless 契约（plain/json/stream-json/退出码/RunResult）

| 字段 | 值 |
|---|---|
| ID | 0701 |
| 插件 id | `interop.headless` |
| 插件类型 (PluginKind) | Interop (headless frontend) |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| SOTA level | SOTA-verified (AC-0701-1..7 全绿，含真实二进制 e2e) |
| depends-on | #0104 |
| blocks | #0702, #0801, #0802 |
| labels | `area:interop`, `type:plugin`, `d8` |

## 1. 背景与目标

wonderful 是 headless-first 的 harness：脚本、CI、SDK、另一个 agent 都是第一等调用者。这类调用者只消费一种东西——**确定性的、机器可读的输出契约**。当前四个参考产品的 headless 都是交互模式的薄包装：输出格式靠 CLI flag 拼凑、终止原因埋在各家自定义字段里、退出码只区分"成功 / 出错 / 被信号打断"，导致上层的编排器必须逐家适配、无法可靠判断"这一回合是正常结束、被预算掐断，还是撞了 turn 上限"。

`interop.headless` 的目标：把 headless 契约做成**唯一、类型化、版本化**的产品面——三种输出格式（`plain` / `json` / `stream-json`），`stream-json` 是 `wf.event.v1` 的稳定 NDJSON 序列化，并以一个终态 `RunResult`（含 `stop_reason` 枚举与 `exit_code`）收尾；全部可用 `jq` 机械断言。它回答"grok `-p`、`pi rpc` 是怎么做的、我们如何做得更严格"。

## 2. 参考实现剖析

- **grok-build**：输出格式是一个 `clap` 枚举 `OutputFormat { Plain, Json, StreamingJson, StreamingMessagesJson }`，`streaming-json` 是"one ACP session update per line"、`streaming-messages-json` 是 Anthropic Messages 线格式（`refs/grok-build/crates/codegen/xai-grok-pager/src/headless/cli.rs:9`，变体见 `:11` `:14`）。`json` 模式在结束时打印一个对象：`text` / `stopReason` / `sessionId` / `requestId`，并附带 `usage`（`refs/grok-build/crates/codegen/xai-grok-pager/src/headless.rs:275`）。终止原因由 ACP `StopReason` 映射为 snake_case 线短语 `end_turn/max_tokens/max_turn_requests/refusal/cancelled`，未知值降级为 `end_turn`（`refs/grok-build/crates/codegen/xai-grok-pager/src/headless.rs:378`）。三种格式的收尾分别是：Plain 打一个换行、Json 打 pretty 结果对象、Streaming* 让 reducer flush 出终态行（`refs/grok-build/crates/codegen/xai-grok-pager/src/headless.rs:301`）；撞 max-turns 时额外打 `Max turns reached` 标记（`:338`）。CLI flag 文档见 `--output-format plain,json,streaming-json,streaming-messages-json`（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:30`）。退出码只分 0/1/130/143（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:561`），信号路径走 `force_exit(code)` → `std::process::exit`（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/signal_handler.rs:186`、`:230`）。
- **pi**：`rpc-entry.ts` 只是把进程切到 `main(["--mode","rpc",...])`（`refs/pi/packages/coding-agent/src/rpc-entry.ts:11`）。RPC 协议是 JSON lines：命令走 stdin、响应与事件走 stdout（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:4`），命令集含 `prompt/steer/follow_up/abort`（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:21`）。单发模式 `pi -p` 用 `text`、`pi --mode json` 用事件流（`refs/pi/packages/coding-agent/src/modes/print-mode.ts:1`）；JSON 事件去掉累计的 `partial` 快照，只留 delta 与 `message_start/message_end`（`refs/pi/packages/coding-agent/src/modes/json-event.ts:18`）。信号退出码 `SIGHUP=129`，其余 `143`（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-mode.ts:380`）。
- **claude-code-analysis**：其 headless 是对交互式 query engine 的薄包装（见 `docs/000-vision.md` 的动机段），没有独立的、版本化的输出 schema 契约。
- **deepseek-harness**：把"事件"作为 SDK 通知推送（`session.event`），但属于其插件总线的副产物，并非一个稳定的、可独立版本化的 headless 输出格式；其可借鉴点是"每个事件一条 line"的新行分帧。

小结：参考都实现了"某种"机器可读输出，但**格式不统一、终止原因散落在私有字段、退出码粒度不足以区分预算/turn 上限**。wonderful 要把这三者一次性收敛成一个版本化契约。

## 3. wonderful 的 SOTA 设计

- 三种格式共享同一个内部事件流：`plain` 只输出最终文本；`json` 输出单个终态对象；`stream-json` 输出 `wf.event.v1` 的 NDJSON，每行一个 `AgentEvent`，最后一行为 `run_result`。
- `wf.event.v1` 每行固定带 `schema`、`seq`、`type`，`seq` 从 0 单调递增，便于 consumer 检测丢行；未知 `type` 必须被 consumer 忽略而非崩溃（前向兼容）。
- 终态 `RunResult` 携带 `stop_reason` 枚举（`stop/interrupted/error/budget_exceeded/max_turns`）与 `exit_code`；退出码由 `stop_reason` **单点映射**，禁止各调用点自行决定。
- 相对参考更强：grok 的 `stopReason` 混入 ACP 语义（`refusal` 等）且退出码不细分；wonderful 用固定五值枚举 + 明确退出码表，脚本无需解析 provider 私有字段。
- 错误码：契约层错误统一 `WF8xxx`（interop），例如 `WF8001` 未知输出格式、`WF8002` 事件序列化失败。

## 4. 接口与契约

```go
// package headless (wf-interop/headless)

type OutputFormat string

const (
	OutputFormatPlain      OutputFormat = "plain"
	OutputFormatJSON       OutputFormat = "json"
	OutputFormatStreamJSON OutputFormat = "stream-json"
)

type StopReason string

const (
	StopReasonStop           StopReason = "stop"
	StopReasonInterrupted    StopReason = "interrupted"
	StopReasonError          StopReason = "error"
	StopReasonBudgetExceeded StopReason = "budget_exceeded"
	StopReasonMaxTurns       StopReason = "max_turns"
)

type RunResult struct {
	Schema     string     `json:"schema"` // "wf.event.v1"
	SessionID  string     `json:"session_id"`
	StopReason StopReason `json:"stop_reason"`
	ExitCode   int        `json:"exit_code"`
	Text       string     `json:"text"`
	Usage      Usage      `json:"usage"` // input/output/cached tokens
}

// ExitCode 单点映射，见下表
func ExitCode(reason StopReason) int
```

| `stop_reason` | `exit_code` | 含义 |
|---|---|---|
| `stop` | 0 | 正常完成 |
| `error` | 1 | provider/tool/内部错误 |
| `budget_exceeded` | 2 | 预算上限触发（见 #0103/#0402） |
| `max_turns` | 3 | 撞 agentic turn 上限 |
| `plan_awaiting_approval` | 0 | plan 已提交、等待审批（见 #0305） |
| `interrupted` | 130 | 被 SIGINT / 用户中断 |

```text
# stream-json（wf.event.v1）每行一个事件，最后一行为 run_result
{"schema":"wf.event.v1","seq":0,"type":"step_started","gen":0}
{"schema":"wf.event.v1","seq":1,"type":"text_delta","gen":0,"text":"..."}
{"schema":"wf.event.v1","seq":2,"type":"tool_started","id":"t1","name":"shell"}
{"schema":"wf.event.v1","seq":3,"type":"run_result","stop_reason":"stop","exit_code":0,"session_id":"...","usage":{...}}
```

```sh
wf run --prompt "..." --output-format stream-json > run.ndjson
jq -e 'select(.type=="run_result") | .stop_reason=="stop" and .exit_code==0' run.ndjson
```

## 5. 验证方法

用 `wf-testkit`（#0901）的假 provider 起一个真实 `wf` 二进制，抓取 NDJSON，断言：(1) 每行可 `jq` 解析、`seq` 连续；(2) 最后一行恒为 `run_result` 且字段齐全；(3) 同一场景下 `plain/json/stream-json` 三种格式的最终 `text` 一致；(4) 进程退出码等于 `run_result.exit_code`。预算耗尽、turn 上限、SIGINT 三类终态分别由测试注入对应条件并断言 `stop_reason` 与退出码。

## 6. 测试方案

- L1 单测：`stop_reason_exit_code_exhaustive`（枚举全覆盖，未知不可构造）、`wf_event_v1_serde_roundtrip`、`unknown_event_type_is_ignored`。
- L3 假 provider 集成：`stream_json_emits_run_result_last`、`plain_mode_prints_only_final_text`、`json_mode_emits_single_object`。
- L4 二进制 e2e（`os/exec`）：`exit_code_maps_each_stop_reason`、`budget_exceeded_sets_exit_2`、`max_turns_sets_exit_3`、`sigint_sets_exit_130`。
- L5 golden-replay：`stream_json_fixture_byte_equal`（`testdata/interop/*.ndjson`，归一化会话 id/耗时后逐字节比对）。
- L7 property：`stream_json_seq_is_dense_and_monotonic`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0701-1 | `--output-format` 只接受 `plain/json/stream-json` 三值，其它值返回 `WF8001` 且退出码非 0 | `TestRunRejectsUnknownFormat`、`TestParseOutputFormatRejectsUnknown` | ✅ |
| AC-0701-2 | `stream-json` 每行符合 `wf.event.v1`、`seq` 从 0 连续递增且无洞 | `TestStreamJSONSeqDenseAndRunResultLast` | ✅ |
| AC-0701-3 | 任何格式的进程退出码 == 终态 `run_result.exit_code` | `TestRunMaxTurnsExitCode`、`TestFormatsAgreeOnTextAndUsage` | ✅ |
| AC-0701-4 | 六种 `stop_reason` 各自映射到固定退出码 0/1/2/3/130（`plan_awaiting_approval`→0） | `TestStopReasonExitCodeExhaustive`、`TestBinaryRunPlanAwaitingApproval` | ✅ |
| AC-0701-5 | 同一场景三格式最终 `text` 与 `usage` 一致（usage 现由 `TurnOutcome.Usage` 汇总） | `TestFormatsAgreeOnTextAndUsage`、`TestRunExecutesOneTurn` | ✅ |
| AC-0701-6 | `jq -e 'select(.type=="run_result")|.stop_reason=="stop"'` 在正常场景返回 0 | `TestStreamJSONSeqDenseAndRunResultLast`（run_result 字段断言） | ✅ |
| AC-0701-7 | 真实 `wf` 二进制接真实 provider 后：进程退出码 == `run_result.exit_code`、`stream-json` 逐行合法、`usage` 非零 | `TestBinaryRunJSONUsage`、`TestBinaryRunQuotaExitCode`、`TestBinaryRunMaxTurnsExit3`、`TestBinaryAskNonTTYDoesNotBlock` | ✅ |

### 实现差异（deltas from spec）

1. `wf run` 已接真实图：`internal/wfrun` 启动 `headless` preset（engine/provider/session/credentials/工具），把 prompt 追加到 durable conversation，跑一个 turn，并把 `TurnOutcome.Usage` 写入 `run_result.usage`。
2. 新增 `--retries`（默认 2），透传 `TurnCtx.Retries`；free 模型限流时可由调用方放大预算。
3. `engine.default` 的 `MaxTurns` 现在同时约束总请求数（工具循环也受限），原先只约束外层 follow-up 轮次。
4. 真实二进制测试覆盖 stop/error/max_turns 三种退出码；`interrupted`（130）由 `TestStopReasonExitCodeExhaustive` 的映射测试覆盖，进程级 SIGINT 未在此 issue 断言。
5. `--session-id` 同时作为 durable session 根 id 与 `run_result.session_id`，同一 id 的多次运行会续跑同一对话。

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D8.1（格式三态 + 版本化 schema `wf.event.v1`）与 D8.2（稳定退出码 + 终态 `RunResult` 的 `stop_reason`）。参考里只有 grok 提供可脚本化的 headless，且其退出码仅 0/1/130/143、`stopReason` 混用 ACP 语义；wonderful 把"终止原因"提升为**协议级枚举**并单点映射退出码，是唯一让编排器无需解析 provider 私有字段即可分辨 stop/error/budget/max_turns/interrupted 的实现。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/headless/cli.rs:9` — `OutputFormat` 四变体枚举。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/headless.rs:275` — `json` 终态对象字段（text/stopReason/sessionId/requestId/usage）。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/headless.rs:378` — `StopReason` → wire token 映射。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/headless.rs:301` — 三格式收尾（Plain/Json/Streaming）分支。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:30` — `--output-format` 取值文档。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:561` — 退出码表（0/1/130/143）。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/signal_handler.rs:186` — `force_exit` 信号退出。
- `refs/pi/packages/coding-agent/src/rpc-entry.ts:11` — RPC entrypoint。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:4` — JSON lines over stdin/stdout。
- `refs/pi/packages/coding-agent/src/modes/print-mode.ts:1` — `-p` text / `--mode json`。
- `refs/pi/packages/coding-agent/src/modes/json-event.ts:18` — JSON 事件形状。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-mode.ts:380` — 信号退出码 129/143。
- `docs/002-architecture.md:93` — `stream-json` 为 `AgentEvent` + 终态 `RunResult`、schema `wf.event.v1`。

## 10. 风险与回滚

- 风险：`wf.event.v1` 一旦被外部脚本依赖，字段变更即破坏兼容。缓解：schema 版本号硬编码在每行 `schema` 字段，破坏性变更升 `wf.event.v2`，旧版保留至下个大版本。
- 风险：退出码细分可能与既有 CI 脚本"非 0 即失败"假设冲突。缓解：所有非 `stop` 均非 0，保持该假设成立；新增 `2/3` 是对 `1` 的细化，不改变失败语义。
- 回滚：`interop.headless` 是插件，config `disable=["interop.headless"]` 即关闭该输出面（仅剩默认 plain）；引擎与事件流不受影响。后续项：`--include-partial-messages` 等细粒度 delta 开关交由 #0104 事件总线提供。
