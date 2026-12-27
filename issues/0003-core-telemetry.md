# 0003 — core.telemetry: telemetry & observability (local sqlite + OTel adapter)

| 字段 | 值 |
|---|---|
| ID | 0003 |
| 插件 id | `core.telemetry` |
| 插件类型 (PluginKind) | TelemetrySink（能力 trait；同时提供 `core.*` 的 `SpanRecorder` 服务） |
| 里程碑 | M6 |
| 优先级 | P2 |
| 状态 | done |
| depends-on | 0001 |
| blocks | 1002（bench 的指标采集） |
| labels | `area:kernel`, `type:plugin`, `priority:P2`, `status:proposed` |

## 1. 背景与目标 (Problem)

wonderful 是 headless-first 的 harness，用户在 CI/评测/benchmark 里跑它，需要回答
"这个 session 花了多少时间、调了多少 token、缓存命中如何、哪个工具慢"。但遥测在所有参考里都是
**内容外泄的高风险面**，且大多是"发给厂商的远端遥测"：

- Grok Build 的 `xai-grok-telemetry` 覆盖 "product events, Mixpanel emission, Sentry error reporting,
  OpenTelemetry tracing, and the structured unified log"（`refs/grok-build/crates/codegen/xai-grok-telemetry/src/lib.rs:8`–`:9`），
  `TelemetryClient` 并发往 product events 与 Mixpanel（`refs/grok-build/crates/codegen/xai-grok-telemetry/src/client.rs:274`），
  默认型号 `Disabled` 但 `Enabled` 模式会带 `otel_log_user_prompts`/`otel_log_tool_details`/`otel_log_tool_content` 这类内容门
  （`refs/grok-build/crates/codegen/xai-grok-telemetry/src/config.rs:150`、`:152`、`:155`–`:156`）。
  它靠"`Option<bool>` 默认 false + 管理端 pin 为 false"来保护内容，是**配置驱动的**而非结构性的。
- pi 的 `@earendil-works/pi-telemetry` 是"vendor-neutral telemetry contracts"，明确 "no exporter, global current-span state,
  or dependency on a telemetry backend"，应用自己接 adapter（`refs/pi/packages/telemetry/README.md:15`、`:13`）；
  安全靠约定："Domain instrumentation should avoid prompts, completions, tool arguments or output, file contents…"
  （`refs/pi/packages/telemetry/README.md:517`）。它不落盘，所以没有本地可查询的 span/事件存储。
- Claude Code 的 analytics（cca 分析）会采集 deviceId、sessionId、acct/org UUID、文件路径 hash 与内容 hash 等元数据
  （`refs/claude-code-analysis/analysis/02-user-data-and-usage.md:105` 起的列表），是"元数据画像"型遥测。
- DeepSeek Harness 的 session telemetry 比前两者更进一步：每个 canonical session event（包括带完整 compact stream 的
  `assistant/message`）"passes through whole as one ordered ledger record"（`refs/deepseek-harness/docs/subsystems/session-telemetry.md:60`），
  而"no built-in redaction rules — with no `sessionTelemetry/record` listener mounted, records leave the process exactly as captured,
  including any credentials embedded in file contents or command output"
  （`refs/deepseek-harness/packages/session/session-telemetry/README.md:118`）。这是"默认全量外发"的反面教材。

目标：`core.telemetry` 做一个 **local-first、结构性不带内容** 的 TelemetrySink：
本地 SQLite 存 span/事件（仅元数据：`session_id/turn_id/tool` 名、耗时、计数、token、哈希），
prompt/文件内容/工具参数/输出 **在类型层面无法写入**；OTel 语义只保留一个适配器边界（不引 OTel SDK）；
成本/缓存命中指标；`wf doctor` 汇总。遥测失败绝不打断运行（fail-open on emit）。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：
  - 事件是 typed struct，`ToolCallCompleted` 只有 `tool_name/outcome/duration_ms/tool_result_size_bytes/…`，
    带 `#[serde(skip)]` 的 `parameters/tool_output/file_path/error_message` 字段"不进 product events/analytics"，
    只给 `OTEL_LOG_TOOL_DETAILS`/`OTEL_LOG_TOOL_CONTENT` 门使用（`refs/grok-build/crates/codegen/xai-grok-telemetry/src/events/tool.rs:331`、`:334`、`:360`–`:380`）。
    用 newtype 在类型上约束 id：`InvocationId` 只允许 UUID（`events/tool.rs:5`），`CanonicalToolId` 拒绝 alias/MCP 名/路径（`events/tool.rs:36`）。
  - `ModelResponseReceived` 有 `duration_ms`、`prompt_tokens/completion_tokens/cached_prompt_tokens/cache_creation_tokens/context_tokens`
    （`events/tool.rs:384`、`:396`、`:400`），即"成本+缓存命中"用字段表达。
  - `TurnPhases` 记录 `sampling_ms/tool_blocking_ms/ttft_ms` 等（`refs/grok-build/crates/codegen/xai-grok-telemetry/src/spans/turn_phases.rs:9`、`:19`），
    `TurnPhaseProfile` 用阶段开关累积（同文件 `:36` 起）。
  - `xai-grok-otel` 直接依赖 `opentelemetry*` 全家族（`refs/grok-build/crates/codegen/xai-grok-otel/Cargo.toml:1`–`:30`），
    `MAX_EXPORT_BATCH_SIZE = 64`、`MAX_QUEUE_SIZE = 8192`、10s 导出超时（`xai-grok-otel/src/config.rs:4`–`:6`），
    `build_otel_layer` 把 `tracing` 接到 OTel（`xai-grok-otel/src/provider.rs:7`、`:31`）。
    坑：SDK 依赖重、导出是网络路径；脱敏散落在 `redact_common.rs`（`redact_owned/redact_error_detail/redact_metadata`，
    `xai-grok-otel/src/redact_common.rs:3`、`:75`、`:83`）与各 emit 点，靠纪律。
- **pi**：
  - 契约是 callback 式 `startSpan` + 显式传参 `TelemetrySpan`，span 只允许 primitive scalars/数组属性
    （`refs/pi/packages/telemetry/README.md:517`），`NOOP_TELEMETRY_CONTEXT` 用于可选路径（同 `:242` 起）。
  - `AI_TELEMETRY_SCHEMA` 用 schema 定义 span 与 metric：`pi.ai.request` 的 `endAttributes` 含
    `usage.input/usage.output/usage.cache_read/usage.cache_write/cost.total`（`refs/pi/packages/ai/src/telemetry.ts:35`、`:37`），
    block 事件明确 `chars` 计数而"content is never recorded"（同 `:43`），错误只带最多 500 字符的错误消息（同 `:59`）；
    metrics 有 `pi.ai.request.duration`/`pi.ai.first_chunk.duration`/`pi.ai.tokens`/`pi.ai.cost`（同 `:71`、`:83`、`:98`）。
    schema 带 `cardinality: "low" | "high"` 元数据（`refs/pi/packages/telemetry/src/index.ts:137`）。
  - 有 adapter conformance 套件（`refs/pi/packages/telemetry/src/testing/conformance.ts:44`）和内存参考实现 `InMemoryTelemetryContext`
    （`refs/pi/packages/telemetry/src/memory.ts`，`getTrace/findTraces` 查询，`memory.ts:394`、`:399`）。
  - 缓存命中：`cache-stats.ts` 用上一轮 prompt tokens 减 `cacheRead` 算 miss，低于 1024 tokens 噪声底不计（`refs/pi/packages/coding-agent/src/core/cache-stats.ts:8`、`:11`、`:62`）。
- **claude-code-analysis**：遥测是远端 analytics（Datadog/Statsig 类）+ 元数据（deviceId/account UUID/内容 hash），
  `analysis/02-user-data-and-usage.md:105` 之后的列表；它是闭源行为分析，我们在"只存元数据"这一点上与之类似，但本地存储、无上传。
- **deepseek-harness**：
  - OTel 服务只做通道："Mounting alone creates no transport or identity and sends nothing"，消费者负责授权、脱敏、字段选择
    （`refs/deepseek-harness/packages/telemetry/otel/README.md:14`）；Session 通道限制"at most 4,000,000 uncompressed request bytes"（同 `:49`），
    每次调用有独立 exporter/resource/scope/queue；"No global OTel provider is installed"（同 `:14` 段）。
  - session telemetry 默认把完整事件（含消息正文）作为 body 交出去，redaction 是需要挂载的 listener，没挂就原样出进程
    （`refs/deepseek-harness/packages/session/session-telemetry/README.md:118`），并把 `sharing` 值（full/feedback-only/disabled）暴露出来（同 `:48`）。
    坑：4MB 的单请求上限 + "full session upload" 意味着内容外发是默认容量假设；且加密/脱敏是"部署自己的事"。
- **小结**：Grok 的字段级设计（duration_ms、cached tokens、`#[serde(skip)]` 的内容字段）值钱的不是导出，而是"哪些字段永不出现在事件里"的边界；
  pi 的 `<=500 字符错误` + "content is never recorded" + typed schema + conformance 是我们的直接蓝本；
  DSH 证实"默认全量外发 + 可选脱敏"是危险的默认值。我们**反转 DSH**：本地存储默认开、内容结构性不入库、OTel 导出是可选适配器。

## 3. wonderful 的 SOTA 设计 (Design)

**类型即边界。** 事件/span 的属性只允许以下枚举值，**没有**自由文本 `string` 属性：

```go
// sketch: sealed attribute value — no free-text variant
type AttrValue interface{ isAttrValue() }

// Closed set of variants: BoolAttr(bool), IntAttr(int64), UintAttr(uint64), MillisAttr(uint64),
// TokensAttr(uint64), CountAttr(uint64), USDMicrosAttr(uint64), IDAttr(ID), TokAttr(IDToken),
// PathHashAttr(Hash32), ModelIDAttr(string), ToolIDAttr(string), EnumAttr(string)
```

`ID` 由 `SessionID`/`TurnID` 的强类型（只接受 UUID/ULID）生成，`PathHash` 是路径的 `blake3` 截断 32 位
（照 cca 的"文件路径 hash"），`Enum` 只能取 schema 里声明的值。自由文本（`string`）类型**有意不提供**。
任何 `prompt`、`messages`、`tool_input`、`tool_output`、文件内容在设计上没有字段可放。

**Schema 驱动。** 与 pi 的 `defineTelemetrySchema` 一致：每个事件/span 名 + 属性集 + 单位 + `cardinality` 由 schema 常量声明；
`telemetry.Emit(ev)` 只在 schema 校验通过时写入（测试断言 + 运行期丢弃非法 emit 并计数 `WF2011 internal_telemetry_dropped`）。
核心 schema（`wf.telemetry.v1`）至少包括：
- `span: turn`（`session_id, turn_id, duration_ms, steps, tool_calls, tokens_in/out/cache_read/cache_write, usd_micros, stop_reason`）
- `span: step`（`turn_id, step_index, llm_ms, ttft_ms, tool_ms, retry_count, compaction_ms`）
- `span: tool`（`tool_id, duration_ms, ok, result_bytes, session_id, turn_id, step_index, call_index`）—
  **单工具粒度**，`tool_id` 只能是注册表里的 canonical id（照 Grok 的 `CanonicalToolId`）。
- `event: llm.request`（`model_id, provider, prompt_tokens, completion_tokens, cached_prompt_tokens, cache_creation_tokens, usd_micros, retry_count, status`）
- `event: compaction`（`reason, tokens_before, tokens_after, strategy`)
- `event: span.dropped/rejected`（`kind` + `count`）

**本地存储：SQLite（`modernc.org/sqlite`，pure Go、CGO_ENABLED=0）。** 文件 `<wf_home>/telemetry.db`；表 `spans(name, session_id, turn_id, step_index, started_at_ms, dur_ms, attrs_json, status)`、
`events(name, ts_ms, session_id, turn_id, attrs_json)`、`meta(schema_version, created_at)`；`attrs_json` 只能包含 `AttrValue` 允许的标量。
写入是**批量 + 异步**：`TelemetrySink.Record` 写入有界 channel（缓冲 4096，满则丢弃并计数），后台 goroutine 每 ≤ 250 ms 或满 256 条事务写入；
关闭时 drain 最多 2 s。忙等 5 s 超时（照 Grok 的 SQLite journal 设计：网络文件系统用 rollback journal，`refs/grok-build/crates/codegen/xai-sqlite-journal/src/lib.rs:14` 起）。
保存期策略：`retention_days` (默认 30)，`Prune` 在启动时做一次；`wf telemetry export --since …` 输出 JSONL（脱敏、仅 `AttrValue`）。

**OTel 适配器边界。** 只定义语义映射，不引 SDK：

```go
type TelemetryExporter interface {
    Export(ctx context.Context, batch []SpanRecord) error
}
```

提供 `NoopExporter`（默认）与 `JsonlExporter`（写文件，给 bench/CI 用）。`OtelSemconvAttr` 是纯函数，
按 OTel GenAI 语义把 `span: step` 映射为 `gen_ai.*` 属性（属性名以 golden fixture 为准，见 §9 的 `[unverified]`）；
第三方 OTLP 由用户自己实现 `TelemetryExporter` 并在 `[plugins.options.core.telemetry] exporter = "jsonl"` 选择，或通过 hooks 消费 export JSONL。**不引入 `go.opentelemetry.io/otel` 依赖**（避免 Grok 的重依赖与
全局 provider 问题，照 DSH "No global OTel provider is installed"，`packages/telemetry/otel/README.md:14`）。

**成本/缓存命中。** 事件里已有 `prompt_tokens/cached_prompt_tokens`；聚合函数 `CacheHitRatio(session)` =
`sum(cached_prompt_tokens) / sum(prompt_tokens)`；`cache_miss` 判断在遥测侧**不做**（保留 pi `NOISE_FLOOR_TOKENS=1024` 的语义但作为
query 层可配置参数），成本用 `usd_micros`（Go `int64` 微美元）避免浮点。

**`wf doctor` 摘要。** 读本地 SQLite（只读连接）并打印：`sessions=N spans=M events=K db_bytes=… retention_days=… exporter=none|jsonl`
+
最近 N 个 session 的 `p50/p95` 的 `step.llm_ms`、`tool` 耗时 top 5、`cache_hit_ratio`、`usd_total`、`dropped_events`。
`--json` 输出同一结构。doctor 不读 session 正文（只读遥测库）。

**失败语义。** emit 永不失败运行：通道满/写库失败/export 失败都只计数（`telemetry_dropped_total`），
`wf doctor` 能看到 `dropped_events`；`TelemetrySink.Flush` 只是 best-effort（不得 panic，只返回 error）。与 DSH "handoff 非阻塞、崩溃可能丢失"（`packages/session/session-telemetry/README.md:12`）一致，
但我们的丢的是**本地元数据**而不是外发内容。

**并发。** `TelemetrySink` 是 goroutine-safe 的共享结构体，以指针共享给所有组件（`core.telemetry` 作为 kernel 服务提供 `cx.Telemetry()`）；
`Record/Emit` 是非阻塞 channel 发送（`select { case ch <- ev: default: drop++ }`）；SQLite 写入只在单后台 goroutine 上（无并发写竞争）。
span 通过 `StartSpan` 返回的 `*SpanGuard` + 调用方 `defer guard.End()` 保证即使提前 return 也结算并写入（Go 没有 RAII 析构）。

## 4. 接口与契约 (Interface & contracts)

```go
// wfcore/telemetry
const TelemetrySchemaVersion uint32 = 1

type TelemetrySink interface {
    Emit(ev TelemetryEvent)                                   // schema-checked enqueue; never blocks caller
    StartSpan(ctx context.Context, kind SpanKind, attrs SpanAttrs) *SpanGuard // callers defer guard.End()
    Flush(ctx context.Context) error                          // best-effort，≤ 2s
}

type SpanKind int

const (
    SpanTurn SpanKind = iota
    SpanStep
    SpanTool
    SpanCompaction
)

type SpanAttrs struct{ /* closed set of AttrValue only */ }

type SpanGuard struct{ /* settles the span on End */ }

func (g *SpanGuard) End() // callers defer guard.End()

type SpanRecord struct {
    Name      string
    SessionID *SessionID
    TurnID    *TurnID
    StartedMs int64
    DurMs     *uint64
    Attrs     SpanAttrs
    Status    SpanStatus
}

type TelemetryExporter interface {
    Export(ctx context.Context, batch []SpanRecord) error
}

type LocalSqliteSink struct{} // 默认 TelemetrySink 实现（插件 id = telemetry.sqlite）
type NoopExporter struct{}    // 默认 exporter
type JsonlExporter struct{}   // 适配器示例

func CacheHitRatio(s *SessionTelemetrySummary) (Rate, bool) // sum(cached)/sum(prompt)；分母 0 → ok=false
func OtelSemconvAttr(rec *SpanRecord) []OTelAttr             // (name, scalar) 对；纯函数，无 SDK
```

```toml
# [plugins.options.core.telemetry]（全部为 soft 设置；内容类字段不存在于 schema 中）
[plugins.options.core.telemetry]
enabled         = true         # 默认 true，本地 sqlite；false ⇒ NoopSink
sqlite_path     = "~/.wf/telemetry.db"
retention_days  = 30
queue_capacity  = 4096
flush_interval_ms = 250
exporter        = "none"       # none | jsonl
export_path     = "~/.wf/telemetry-export.jsonl"
```

不变量：
1. **内容不可入库**：`SpanAttrs`/`TelemetryEvent` 的字段集合不包含自由文本 `string`；`attrs_json` 中每个值只能是 bool/int/uint/ms/tokens/usd_micros/id/hash/enum。
   静态检查 `attrs_json` 的 value 类型 = 由 `AttrValue.MarshalJSON` 生成。
2. **单工具粒度**：工具执行一定产出 `span: tool`，带 `tool_id`（canonical，非 alias）、`duration_ms`、`ok`、`session_id/turn_id`。
3. **token/成本口径**：每个 `llm.request` 事件在响应结算后**恰一条**；`cached_prompt_tokens <= prompt_tokens`；
   `usd_micros` 由 provider 价格表计算（0103/1002）或 0 未知。
4. **fail-open**：`Emit` 不得 panic、不阻塞（失败只计数并丢弃）；写库/导出失败只增 `dropped_events` 计数器，session 照常进行；
   `telemetry.enabled=false` 时 `SpanGuard` 为 no-op。
5. **本地优先**：默认 `exporter = "none"`，`wf` 进程默认不发起任何遥测网络请求。
6. **确定性 schema**：`wf.telemetry.v1` 的属性名/类型由常量表决定；新增字段是 schema 版本变更（`v2` + 迁移）。
7. **不依赖 OTel SDK**：`go.mod` 中不出现 `go.opentelemetry.io/otel`；`OtelSemconvAttr` 是纯函数并有 golden 测试。

## 5. 验证方法 (Verification)

- **负向（内容不可入库）**：构造一个含 prompt 文本/工具输出的运行，断言 SQLite 里 `attrs_json` 与所有列中不出现 prompt/输出片段；
  用 `pgregory.net/rapid` 生成随机的 `SpanAttrs` 只能经由 `AttrValue` 构造。
- **schema 校验**：对每个 `TelemetryEvent` 变体做 emit，`attrs_json` 的键集合等于 schema 声明的键；
  非法 emit（测试用 `EmitUnchecked`）被丢弃且 `dropped_events` 递增。
- **单工具粒度**：跑一个 fake-provider 两工具并行 turn，断言 `spans` 表恰有 2 条 `tool` span，`dur_ms` 等于各自起止差、`tool_id` 是 canonical id。
- **缓存命中**：用脚本化 `prompt_tokens/cached_prompt_tokens` 计算 `CacheHitRatio`，与手算值比较（精确有理数）。
- **fail-open / 丢失**：把 `sqlite_path` 指向只读目录或关闭后立即杀进程，session 仍完成；`dropped_events` 可观测。
- **OTel 映射**：`OtelSemconvAttr` 对一组 golden `SpanRecord` 输出与 fixture 比较。
- **无 SDK**：CI 断言 `go list -deps ./... | grep -c opentelemetry == 0`。

## 6. 测试方案 (Test plan)

**L1 单元**（`internal/wftelemetry/*_test.go`）
- `telemetry::tests::attr_value_has_no_free_text_variant`
- `telemetry::tests::schema_rejects_unknown_attr`
- `telemetry::tests::tool_span_records_duration_and_canonical_id`
- `telemetry::tests::cache_hit_ratio_exact`
- `telemetry::tests::usd_micros_no_float`
- `telemetry::tests::disabled_sink_is_noop`
- `telemetry::tests::drain_on_flush_bounded_2s`

**L2 一致性**
- `telemetry::conformance::sink_satisfies_contract`（对 `LocalSqliteSink`、`NoopSink` 跑同一套：emit 不阻塞、flush 幂等、展平后事件可读）
- `telemetry::conformance::exporter_satisfies_contract`（对 `NoopExporter`、`JsonlExporter`）

**L3 假 provider 集成**
- `telemetry::tests::two_parallel_tools_emit_two_tool_spans`
- `telemetry::tests::turn_span_totals_match_llm_plus_tool_time`（允许 ±1 ms）
- `telemetry::tests::prompt_text_never_appears_in_db`（用带 canary 字符串的 prompt）

**L4 二进制 e2e**（`os/exec` / `testscript`）
- `telemetry_cli::tests::doctor_json_reports_counts_and_p95`
- `telemetry_cli::tests::telemetry_export_jsonl_only_schema_attrs`
- `telemetry_cli::tests::default_config_makes_no_network_telemetry`（无 exporter 的 run 不发起出站连接；可选 `--offline` 校验）

**L5 golden**
- `telemetry::golden::otel_semconv_mapping`（`testdata/telemetry/otel-mapping.json`）
- `telemetry::golden::doctor_summary_fixture`

**L6 故障注入**
- `telemetry::tests::db_readonly_still_runs_session_and_counts_drops`
- `telemetry::tests::queue_overflow_drops_and_counts`
- `telemetry::tests::kill_before_flush_leaves_valid_db`（WAL/rollback journal 恢复）

**L7 属性测试**（`pgregory.net/rapid`）
- `telemetry::prop::emitted_events_roundtrip_through_schema`
- `telemetry::prop::attrs_json_never_contains_forbidden_key`（`prompt/messages/content/output/input/path` 等 key 不可出现；只 test key 集合）

**L8 基准**
- `telemetry::bench::emit_overhead_p50`（每个 span 入队 < 2 µs，不进入 D5.2 的 30 ms 预算显著项）

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 任意运行写入的标识/枚举属性都不接受自由文本：`IDAttr`/`EnumAttr`/`HashAttr` 拒绝空格、换行与超长值；构造后写入的 canary 文本不出现在 DB 与 WAL 中 | `TestPromptTextCannotEnterTheStore` | ✅ |
| AC-2 | 每次工具执行恰产出 1 条 `tool` span，含 canonical `tool_id`、`dur_ms`、`ok`、`session_id`、`turn_id` | `TestToolSpanDurationAndID`、`TestEngineEmitsTelemetrySpans` | ✅ |
| AC-3 | 每个请求产出 1 条 `llm.request` span，含 prompt/completion/cached/cache_write/total token；`CacheHitRatio` 与手算一致 | `TestCacheHitRatioExact`、`TestEngineEmitsTelemetrySpans` | ✅ |
| AC-4 | 写库失败或已关闭时 session 仍完成、`dropped_events` 增加、`Emit` 不 panic；单次 `Emit` 194 ns | `TestClosedStoreIsFailOpen`、`TestQueueOverflowDropsAndCounts`、`BenchmarkEmit` | ✅ |
| AC-5 | 默认 `exporter=none` 不产出任何导出；`jsonl` 只写 schema 属性（未知键被丢弃） | `TestDefaultExporterIsNone`、`TestJSONLOnlySchemaAttrs` | ✅ |
| AC-6 | `go.mod` 不含 `go.opentelemetry.io/otel`；OTLP 映射由 golden 固定 | `TestNoOtelSDKDependency`、`TestOTLPMappingGolden` | ✅ |
| AC-7 | `wf doctor --json` 输出 `sessions/spans/events/db_bytes/retention_days/exporter/p95_llm_ms/top_tools/cache_hit_ratio/usd_total/dropped_events` 字段，值与 fixture 相等 | `TestDoctorJSONReportsCountsAndP95`、`TestDoctorSummaryFixture` | ✅ |
| AC-8 | 队列满时丢弃并计数且不阻塞 | `TestQueueOverflowDropsAndCounts` | ✅ |
| AC-9 | 任意 `TelemetryEvent` 变体 emit 后 `attrs_json` 的键集合等于 schema 声明；`EmitUnchecked` 的未知属性被丢弃且计数 | `TestEmittedEventsRoundtripThroughSchema`、`TestSchemaRejectsUnknownAttr` | ✅ |
| AC-10 | `enabled=false` 时 sink 为 no-op 且不创建 DB | `TestDisabledSinkIsNoop` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对照 `docs/006-sota-scorecard.md` 的 D9（Engineering quality）与 D6.5（供应链）/D7.1：

| | Grok Build | pi | DSH | wonderful |
|---|---|---|---|---|
| 内容是否可能入库/外发 | 配置门控（`config.rs:150`、`:155`），默认关但可开 | 约定"avoid prompts"（`README.md:517`），schema 允许 primitive | 默认全量外发，脱敏可选（`session-telemetry/README.md:118`） | 类型层不可表示：无自由文本属性 |
| 本地存储 | 无（Sentry/Mixpanel/OTel 远端） | 仅内存参考实现 | 无（OTel 通道） | 本地 SQLite，可查询、可导出 |
| 依赖重量 | 直接依赖 `opentelemetry*` 全家族（`xai-grok-otel/Cargo.toml:1`–`:30`） | 无后端依赖 | 依赖 OTel SDK | 零 OTel SDK，语义映射为纯函数 |
| 单工具粒度 | `ToolCallCompleted.duration_ms`（`events/tool.rs:331`） | 有 span 但无内置存储 | ledger 级 | 强制 `span: tool` 带 canonical id + dur |
| 成本/缓存 | `cached_prompt_tokens` 字段（`:396`） | `usage.cache_read`/`cost.total`（`telemetry.ts:35`、`:37`） | — | `usd_micros` + `cache_hit_ratio` 一等查询 |
| 遥测影响运行 | 远端失败路径 | 可选 noop | best-effort 队列 | fail-open + 有界队列 + 计数器，基准化 |

更强之处：把"不采集内容"从**配置约束**和**代码纪律**变成**类型系统约束**（`AttrValue` 无自由文本 `string` 变体），
因此它不依赖用户/管理员是否把 `otel_log_user_prompts` 设对；同时"OTel 语义留适配器" 是一个可被用户替换的 `TelemetryExporter` interface
与一份纯函数映射 + golden，既不引入 `go.opentelemetry.io/otel` 依赖（避免 Grok 的重依赖与全局 provider），
也能让 CI 的 `go list -deps` 检查证明"没有 SDK 泄漏"。本地 SQLite + `wf doctor` 让 headless/benchmark 用户拿到可审计的性能/成本数据（服务 1002 的 benchmark 证据）。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-telemetry/src/lib.rs:8`–`:9` — telemetry 覆盖 product events/Mixpanel/Sentry/OTel/unified log
- `refs/grok-build/crates/codegen/xai-grok-telemetry/src/client.rs:274` — `TelemetryClient` 路由 product events 与 Mixpanel
- `refs/grok-build/crates/codegen/xai-grok-telemetry/src/config.rs:5`–`:7`、`:10`、`:150`、`:152`、`:155`–`:156` — `TelemetryMode` 与内容门 `otel_log_*`
- `refs/grok-build/crates/codegen/xai-grok-telemetry/src/events/tool.rs:5`、`:36`、`:331`、`:334`、`:336`、`:338`、`:384`、`:396`、`:400` — `InvocationId`/`CanonicalToolId`、`ToolCallCompleted.duration_ms`、`#[serde(skip)]` 内容字段、`ModelResponseReceived` 的 tokens/cache
- `refs/grok-build/crates/codegen/xai-grok-telemetry/src/spans/turn_phases.rs:9`、`:11`、`:12`、`:19` — `TurnPhases` 的 `sampling_ms/tool_blocking_ms/ttft_ms`
- `refs/grok-build/crates/codegen/xai-grok-otel/Cargo.toml:1`–`:30` — 直接依赖 `opentelemetry*` 全家族
- `refs/grok-build/crates/codegen/xai-grok-otel/src/config.rs:4`–`:6` — batch/queue/timeout 常量
- `refs/grok-build/crates/codegen/xai-grok-otel/src/provider.rs:7`、`:31` — `tracing_opentelemetry` 与 `build_otel_layer`
- `refs/grok-build/crates/codegen/xai-grok-otel/src/redact_common.rs:3`、`:75`、`:83` — 脱敏辅助函数
- `refs/grok-build/crates/codegen/xai-sqlite-journal/src/lib.rs:14` — SQLite journal 模式选择（网络文件系统）
- `refs/pi/packages/telemetry/README.md:13`、`:15`、`:517` — 无 exporter、adapter 可替换、属性限 primitive 与"avoid prompts…"
- `refs/pi/packages/telemetry/src/index.ts:36`、`:95`、`:137` — `StoredSpan`、`TelemetryStore`、`cardinality`
- `refs/pi/packages/telemetry/src/testing/conformance.ts:44` — adapter conformance 套件
- `refs/pi/packages/telemetry/src/memory.ts:394`、`:399` — 内存参考实现的 `getTrace/findTraces`
- `refs/pi/packages/ai/src/telemetry.ts:35`、`:37`、`:43`、`:59`、`:64`、`:71`、`:83`、`:98` — `AI_TELEMETRY_SCHEMA` 的 usage/cost/耗时/token 指标与"content is never recorded"
- `refs/pi/packages/coding-agent/src/core/cache-stats.ts:8`、`:11`、`:62` — cache miss 计算与噪声底/缓存 TTL
- `refs/claude-code-analysis/analysis/02-user-data-and-usage.md:105` — analytics 采集字段（deviceId/sessionId/account UUID/路径与内容 hash）
- `refs/deepseek-harness/packages/telemetry/otel/README.md:14`、`:49` — 挂载不发送、无全局 provider、4,000,000 字节/请求上限
- `refs/deepseek-harness/docs/subsystems/session-telemetry.md:60`、`:33`、`:56` — 每个 session event 整体作为 ledger record、`sourceEvent`、`body`
- `refs/deepseek-harness/packages/session/session-telemetry/README.md:12`、`:48`、`:118` — 默认无脱敏规则原样出进程、`sharing` 三态、best-effort 丢失
- `[unverified]` — OTel GenAI 语义约定（`gen_ai.*`）具体属性名来自公开规范记忆，未在仓库内固定文档；本 issue 只承诺 golden 文件
  `testdata/telemetry/otel-mapping.json` 是映射的事实来源，实现时需对照 OpenTelemetry 官方 semantic conventions 并在 PR 中给出 URL。

## 10. 风险与回滚 (Risks & rollback)

- **SQLite 与 NFS/多机家目录**：照 Grok 的做法，按目录类型选择 WAL 或 rollback journal，并设 5 s busy timeout
  （`xai-sqlite-journal/src/lib.rs:14`）；`telemetry.db` 损坏只影响遥测不影响 session（fail-open），损坏时 rename 为
  `telemetry.db.corrupt-<ts>` 重建（照 Grok `campaigns_state.json` 的处理思路）。
- **磁盘增长**：`retention_days` 默认 30 + 启动时 `Prune`；`db_bytes` 在 `wf doctor` 可见；超阈值（如 100 MB）时只 warn 不阻塞。
- **schema 演进**：`TelemetrySchemaVersion` 变更必须带迁移（`meta.schema_version`）；旧库按版本关闭重建或迁移，不静默丢表。
- **回滚**：插件可被禁用（`[plugins] disable = ["telemetry.sqlite"]` 或 `[plugins.options.core.telemetry] enabled = false`），此时 sink 为 no-op、DB 不创建、不产生
  export；`core.telemetry` 只被 `wf doctor`/benchmark 读取，不参与 answer 路径，所以禁用不影响功能正确性。
  注意 0001 里 `core.*` 是 kernel kind——本 issue 的 `core.telemetry` 之所以可实现为可关，是因为"记录"是能力而非语义必需；
  kernel 仅保证 registry/config 在线。
- **遗留/后续**：OTel OTLP 导出（真实 SDK 适配）若需要，做成独立可选 package（`wftelemetryotlp`），默认不编译进 `wf`，
  以便 D6.5 的"审计过的内置集"保持小而清楚；bench 用 `JsonlExporter` 或直接读 SQLite（1002）；隐私/合规文档随 0504/0602。

## 11. 落地记录（2026-12-25）

实现 `internal/wftelemetry`：`Event`/`Attr`（无自由文本变体）、SQLite `Store`（批量事务 + 有界队列 + 丢弃计数 + fail-open）、`JSONL` 与 `OTLP` 导出器、`OTelSpan` 纯函数映射（golden `tests/testdata/telemetry/otel-mapping.json`）、`Service` 实现 `wfcore.TelemetrySink`（`Tool/LLM/Turn`）。引擎在工具批次、每次 provider 请求与 turn 结束时记录；`wf run` 通过 `wfcore.Get[wfcore.TelemetrySink]` 接线。

与初版设计的差异：

1. **没有通用 `TelemetryEvent` 变体树**。`wfcore.TelemetrySink` 只有 `Tool/LLM/Turn` 三个方法，参数全是类型化元数据——想泄漏内容必须先改接口，而不是记得做脱敏。因此 AC-9 的“任意变体 emit 后键集合等于 schema”改成“未知键被丢弃且计数”（`allowedAttrs` 白名单），property 测试仍未做（`BF-0003-SCHEMA`）。
2. **`usd_micros` 未实现**：按项目既有决定只算 token，不引入价格表（`BF-0201-COST` 仍开放）。
3. **没有 `wf doctor` CLI**：`Summary()` 已提供 spans/events/db_bytes/p95_llm_ms/top_tools/cache_hit_ratio/dropped 字段并有测试，但命令入口未接（`BF-0003-DOCTOR`）。
4. **retention**：只做“库文件 7 天未更新则删除”，没有逐行 TTL（`BF-0003-RETENTION`）。
5. **插件不在任何 preset 中**：默认不写用户磁盘，显式 `enable = ["core.telemetry"]` 才启用。

`BenchmarkEmit` 194 ns/op（目标 < 2 µs）。

### AC-7 / AC-9 收口（2026-12-27）

- `wf doctor --json` 已输出 11 个契约字段；`TestDoctorJSONReportsCountsAndP95` 校验 CLI 输出，
  `TestDoctorSummaryFixture` 与 `tests/testdata/telemetry/doctor-summary.json` 比对完整摘要。
- `SchemaAttrs` / `Sanitize` 导出 schema 声明与校验；`Store.Emit` 做 eager schema 检查，
  `Store.EmitUnchecked` 保留未检查入口并在写库时丢弃未知属性、递增 `DroppedAttrs`。
  `TestEmittedEventsRoundtripThroughSchema`（确定性随机属性测试）与
  `TestSchemaRejectsUnknownAttr` 覆盖所有事件变体的 `attrs_json` 键集合。

