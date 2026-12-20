# 0103 — provider.openai-chat: Provider 适配（wire 协议/SSE/重试/参数修复/模型目录）

| 字段 | 值 |
|---|---|
| ID | 0103 |
| 插件 id | `provider.openai-chat` |
| 插件类型 (PluginKind) | Provider |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | #0101 |
| blocks | #0102 |
| labels | `area:provider`, `type:plugin`, `D4.1` |

> **Reuse-first (2026-12-20)**: 不重写 wire 协议 / SSE / 重试 / usage 解析。`Provider` 只对现成 Go SDK（候选 `github.com/openai/openai-go` / `github.com/anthropics/anthropic-sdk-go`）做 <300 行薄适配；§2–§7 的细节是对该库行为的验收标准。见 `docs/009-engineering-standards.md`、`docs/012-library-decisions.md`。

## 1. 背景与目标

Provider 是唯一的网络出口，也是故障最集中的地方。可观察故障：SSE 半包或坏 UTF-8 导致整条流被丢弃；429 配额耗尽仍指数退避重试，用户等待数分钟；工具参数含裸控制字符或截断 JSON，模型反复收到同一错误；不同 wire 协议（chat-completions / responses / anthropic messages）各写一套适配，usage 字段口径不一致；模型目录随上游变化，已退役模型仍被选中。

目标：用一个 Provider seam 覆盖三种 wire 协议，把 SSE 分帧、重试分类、参数修复、usage 解析、模型目录快照收敛为共享实现。429/quota fail-fast，5xx/timeout 指数+抖动且上限；长度截断的参数拒绝并附 schema 示例，非长度问题补齐，缺失必填不补。覆盖 D4.1（`docs/006-sota-scorecard.md:58`）与 D5.3（`:69`）。

## 2. 参考实现剖析

- **pi**：`SseDecoder` 用流式 `TextDecoder` 处理半包与坏 UTF-8，只扫描新文本，长事件线性成本（`refs/pi/packages/ai/src/utils/sse.ts:8`–`:12`、`:24`–`:26`）；`end()` 冲刷无空行结尾的末事件（`:28`–`:37`）；行首冒号注释跳过、`data:` 多行用 `\n` 拼接（`:59`–`:82`）。重试分类集中在 `isRetryableProviderError()`（`refs/pi/packages/ai/src/utils/provider-retry.ts:33`），尊重 `x-should-retry`（`:34`–`:36`），429 默认可重试（`:42`）；`retry-after-ms` / `retry-after` 优先于退避（`:61`–`:72`）。配额类错误被单列为**不可重试**（`refs/pi/packages/ai/src/utils/retry.ts:7`–`:36`，含 `insufficient_quota`、billing、月额度等），退避公式为 `baseDelayMs * 2^(attempt-1)` 并封顶 60s（`:187`、`:193`、`:205`–`:208`）。参数修复 `repairJson()` 转义裸控制字符、在非法转义前补反斜杠（`refs/pi/packages/ai/src/utils/json-parse.ts:27`–`:33`、`:70`–`:82`）；`parseToolCallArguments()` 对完整参数**不做部分解析**：非法则 `arguments={}` 且 `argumentsError` 带上原文（`:106`–`:118`）；流式期间才用 `partial-json` 兜底（`:129`–`:145`）。usage 解析统一不同厂商放置位置：`prompt_tokens_details.cached_tokens` / DeepSeek 的 `prompt_cache_hit_tokens` / Kimi 的顶层 `cached_tokens`（`refs/pi/packages/ai/src/api/openai-completions.ts:1471`–`:1487`），`reasoning_tokens` 已含在 `completion_tokens` 中（`:1488`）；`Usage` 类型在 `refs/pi/packages/ai/src/types.ts:486`。wire 分发按 `model.api` 选 `getApiProvider()`（`refs/pi/packages/coding-agent/src/core/provider-composer.ts:787`–`:799`）；`ModelRegistry` 提供同步只读快照（`refs/pi/packages/coding-agent/src/core/model-registry.ts:48`、`:72`）；模型引用解析在收集候选后才选 provider，歧义直接报错而非退化为弱匹配（`refs/pi/packages/coding-agent/src/core/model-resolver.ts:94`、`:150`）。reasoning effort 映射由目录生成（`refs/pi/packages/ai/catalog/reasoning.ts:3`、`:10`）。

- **grok-build**：模型目录是编译期 `include_str!` 的 `default_models.json`（`refs/grok-build/crates/codegen/xai-grok-models/src/lib.rs:12`），运行时按 CLI → ENV → config.toml → remote settings → 默认值的顺序解析（`:3`–`:4`），缺失字段回落到 `default`（`:47`–`:68`）。这是"目录快照"的最小可行形态，但没有退役标记。

- **claude-code-analysis**：工具参数先做 Zod schema 校验，失败回 text 给模型纠正（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:289`–`:292`），错误结果被标准化包装（`:330`）。闭源第三方分析，仅作行为对照。

- **deepseek-harness**：Provider 是可替换插件，模型选择作为 durable projection 折叠进 session（`refs/deepseek-harness/docs/subsystems/core.md:210`–`:216`），reasoning effort 由 adapter 自管（`:205`–`:206`）。可借鉴"选择可重放"，但 adapter 自由度过大会让重试/usage 口径漂移。

小结：pi 的实现最完整但散落在多个 utils；grok 的目录快照编译期固定但不表达退役。wonderful 把两者合并：一个 seam、一个分类函数、一个带快照日期/退役位的目录。

## 3. wonderful 的 SOTA 设计

```go
// sketch
type WireProtocol int
const (
    OpenAiChat WireProtocol = iota
    OpenAiResponses
    AnthropicMessages
)

type Provider interface {
    Plugin
    Stream(ctx context.Context, req LlmRequest, cx *ProviderCtx) (LlmStream, error)
    Protocol() WireProtocol
}

type RetryClass interface{ retryClass() }
type FailFast struct{}
type RetryAfter struct{ Delay time.Duration }
type Backoff struct{ Attempt uint32 }
type Fatal struct{}

// ClassifyRetry is the single classification function shared by all callers.
func ClassifyRetry(err *ProviderError) RetryClass

type ArgRepair interface{ argRepair() }
type Ok struct{ Value JsonValue }
type Repaired struct{ Value JsonValue }          // 控制字符 / 非法转义 / 截断但非长度
type RejectedLength struct{ SchemaExample string }
type MissingRequired struct{ Fields []string }   // 绝不补值
```

数据流：字节流 → `SseDecoder`（增量 UTF-8、CR/LF/CRLF、半包、坏帧跳过并计数）→ 按 wire 协议解析为 `StreamChunk` → `usage` 汇总到统一 `Usage` → 工具参数经 `RepairArguments()` 分类 → 交付给 0101 的 `ToolCall`。失败 ladder：`ClassifyRetry()` 对 429 + quota/billing 关键字返回 `FailFast`（对齐 pi 的不可重试名单），对 429 带 `Retry-After` 返回 `RetryAfter`，对 5xx/timeout 返回 `Backoff`（指数 + 抖动，默认上限 5 次 / 60s）。所有重试消耗同一 `Generation`，避免旧 delta 混入（0101/0104）。

模型目录：`ModelCatalogSnapshot{Date date; Models []ModelSpec}`，`ModelSpec` 含 `RetiredAt *date` 与 `ReasoningEfforts`。快照编入二进制并可 `wf models --json` 导出；选中已退役模型返回 `WF2xxx` 并给出替代建议。相对参考更强：pi 的目录是运行时刷新且可歧义，grok 的目录无退役位；wonderful 的目录是静态、可审计、可重放的一部分。

错误码：`WF2001` 配额 fail-fast、`WF2002` 重试耗尽、`WF2003` 参数长度截断、`WF2004` 坏 SSE 帧超限、`WF2005` 已退役模型。

## 4. 接口与契约

```toml
[plugins.provider.openai-chat]
protocol = "openai-chat"
max_retries = 5
base_delay_ms = 500
max_delay_ms = 60000
jitter = true
sse_max_bad_frames = 3
catalog = "builtin-2026-12-20"
```

契约：
1. 三种 wire 协议共享同一个 `Provider` interface 与同一套 `SseDecoder` / `ClassifyRetry()` / `RepairArguments()`。
2. 429 + quota/billing 关键字 ⇒ 零重试；5xx/timeout ⇒ 指数+抖动，次数与上限可配置。
3. 参数修复：长度截断 ⇒ `RejectedLength` 并附 schema 示例；控制字符/非法转义 ⇒ `Repaired`；缺失必填 ⇒ `MissingRequired`（不补值）。
4. usage 解析对三种协议返回同一 `Usage` 结构，`cache_read` / `cache_write` / `reasoning` 口径一致。

## 5. 验证方法

L3 fake provider 脚本按节注入：半包、CRLF、坏 UTF-8、429+quota、5xx、timeout、截断 JSON、非法转义、缺必填字段；断言引擎实际发出的请求次数与内容。L6 注入坏帧超限与重试耗尽。L1 单测 `SseDecoder` 与 `RepairArguments()` 的分支表。L5 golden 固定 usage 解析结果与目录快照 JSON。

## 6. 测试方案

- **L1** `provider::tests::sse_partial_frame_and_bad_utf8`、`provider::tests::classify_retry_quota_fail_fast`、`provider::tests::repair_arguments_control_chars`、`provider::tests::repair_arguments_length_rejected_with_schema_example`、`provider::tests::usage_consistent_across_protocols`。
- **L2** `provider::conformance::provider_contract`（generic over `Provider` interface）。
- **L3** `integration::three_wire_protocols_same_request_shape`、`integration::retry_after_header_respected`、`integration::bad_frame_below_threshold_skipped`。
- **L4** `e2e::stream_json_usage_matches_usage_event`。
- **L6** `fault::retry_exhaustion_yields_wf2002`、`fault::retired_model_is_wf2005`。
- **L5** `golden::model_catalog_snapshot_2026_12_20`。
- **L8** `bench::provider_request_overhead`（与 1002 共享）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0103-01 | 半包/坏 UTF-8 输入下 SSE 分帧结果与整块输入一致，坏帧超阈值返回 `WF2004` | `provider::tests::sse_partial_frame_and_bad_utf8` | ⬜ |
| AC-0103-02 | 429+quota 请求次数为 1；5xx/timeout 退避带抖动且不超过 5 次 | `provider::tests::classify_retry_quota_fail_fast`、`fault::retry_exhaustion_yields_wf2002` | ⬜ |
| AC-0103-03 | 长度截断拒绝并附 schema 示例；控制字符/非法转义补齐；缺失必填不补 | `provider::tests::repair_arguments_length_rejected_with_schema_example` | ⬜ |
| AC-0103-04 | 三种 wire 协议解析出的 `Usage` 逐字段相等 | `provider::tests::usage_consistent_across_protocols` | ⬜ |
| AC-0103-05 | 模型目录快照含日期与退役标记，退役模型选择返回 `WF2005` | `fault::retired_model_is_wf2005`、`golden::model_catalog_snapshot_2026_12_20` | ⬜ |

## 8. 为什么这是 SOTA

对应 D4.1（`docs/006-sota-scorecard.md:58`）与 D5.3（`:69`）。pi 的重试/参数修复/usage 分散在多个 utils 且目录可运行时刷新；grok 的目录固定但无退役语义。wonderful 用单一 interface 与单一 `ClassifyRetry()` 消除口径漂移，并把参数修复按"长度 vs 非长度 vs 缺失"三类给出确定行为，把目录快照变成可重放输入。SOTA 来自**一个 seam、一个分类函数、一个快照**，而不是更多 provider。

## 9. 溯源

- `refs/pi/packages/ai/src/utils/sse.ts:8`, `:13`, `:24`, `:28`, `:59`, `:72` — 增量 UTF-8 分帧与末事件冲刷。
- `refs/pi/packages/ai/src/utils/provider-retry.ts:33`, `:34`, `:42`, `:61` — 重试分类与 Retry-After。
- `refs/pi/packages/ai/src/utils/retry.ts:7`, `:18`, `:187`, `:193`, `:205` — 不可重试名单与退避公式。
- `refs/pi/packages/ai/src/utils/json-parse.ts:33`, `:106`, `:117`, `:129`, `:142` — 参数修复与流式兜底。
- `refs/pi/packages/ai/src/api/openai-completions.ts:1471`, `:1473`, `:1487`, `:1488` — usage 多口径归一。
- `refs/pi/packages/ai/src/types.ts:486` — `Usage` 结构。
- `refs/pi/packages/coding-agent/src/core/provider-composer.ts:787`, `:795`, `:798` — wire 分发 seam。
- `refs/pi/packages/coding-agent/src/core/model-registry.ts:48`, `:72` — 同步目录快照。
- `refs/pi/packages/coding-agent/src/core/model-resolver.ts:94`, `:150` — 歧义即报错。
- `refs/pi/packages/ai/catalog/reasoning.ts:3`, `:10` — reasoning effort 映射。
- `refs/pi/packages/ai/catalog/generate.ts:144`、`refs/pi/packages/ai/catalog/define.ts:97`, `:120` — 快照日期与退役跳过。
- `refs/grok-build/crates/codegen/xai-grok-models/src/lib.rs:3`, `:12`, `:52` — 编译期目录与解析顺序。
- `refs/deepseek-harness/docs/subsystems/core.md:210` — 模型选择作为 durable projection。
- `docs/006-sota-scorecard.md:58`, `:69` — D4.1 / D5.3。

## 10. 风险与回滚

风险：把 quota 关键字写死可能误伤普通 429（如临时限流）；缓解：关键字表与状态码共同判定，`x-should-retry: true` 可覆盖（对齐 pi 的 `:34`–`:36`）。修复控制字符可能改变模型意图；缓解：所有 `Repaired` 结果记入 telemetry 并在 debug 输出原文。目录快照退役后老会话重放可能失败；缓解：重放使用会话头记录的快照版本（0105），不读取当前目录。回滚：可通过 `[plugins] disable = ["provider.openai-chat"]` 关闭，但需保留另一个 Provider 才能运行。后续项：responses 与 anthropic 两个实现共用本 issue 的 seam，需分别过 L2 conformance。
