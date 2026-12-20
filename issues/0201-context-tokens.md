# 0201 — context.tokens: token meter & usage accounting

| 字段 | 值 |
|---|---|
| ID | 0201 |
| 插件 id | `context.tokens` |
| 插件类型 (PluginKind) | ContextEngine（`TokenMeter` 契约） |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0103 |
| blocks | 0202 |
| labels | `area:context`, `type:plugin`, `type:token-meter`, `sota:D1.4`, `sota:D5.3` |

> **Reuse-first (2026-12-20)**: token 估算用 `github.com/tiktoken-go/tokenizer`，不手写。见 `docs/012-library-decisions.md`。

## 1. 背景与目标

上下文窗口占用必须有一个**单一、可校准**的读数，否则 0202 的触发点、prune 起点、状态栏百分比、`/cost` 会各算各的。参考实现普遍用 `bytes/4` 粗估（grok `estimate_tokens` 明写 bytes/4，`refs/grok-build/crates/codegen/xai-token-estimation/src/lib.rs:3-21`；pi `estimateTokens` 用 `chars/4`，`refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:298-349`）。对中英混合文本（UTF-8 每汉字 3 字节）固定 `chars/4` 会系统性低估，所以目标：

- **依据**：以服务端 `usage` 为准校准本地估算器；流式结束即回填 `prompt/completion/cached/reasoning` 分量。
- **双口径**：`projected()`（下一次请求的预测占用，驱动触发）与 `usage()`（真实计费账本）分字段存放，**估算值永不出现在计费口径里**。
- **记账**：按 scope（`session` / `day`）累计；按模型拆分；带阈值事件（70% / 90% / 100%）。
- **缓存度量**：命中率按模型、按天持久化；泄漏（miss）成本可解释到“模型切换 / 空闲超 TTL / 压缩后首轮”。
- **预算**：spend / input / output cap，越界即停止发请求，但账照记。

## 2. 参考实现剖析

- **pi（TS）**：`Usage = {input, output, cacheRead, cacheWrite, cacheWrite1h?, reasoning?, imageOutput?, totalTokens, cost{...totalFromProvider?}}`，成本自带“是否 provider 实报”标志（`refs/pi/packages/ai/src/types.ts:485-517`）。`calculateContextTokens` 优先 `totalTokens`，退化按 `input+output+cacheRead+cacheWrite`（`refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:140-142`）；`estimateContextTokens` = 最后一条有效 assistant usage + 之后的 `estimateTokens` 尾巴（同文件 `196-224`），并在 `estimateProjectedContextTokens` 中检测“usage 早于最近一次 `context_edit`/`compaction` 即作废”（同文件 `227-264`）。缓存泄漏度量：`CacheMiss{missedTokens, missedCost, idleMs, modelChanged}`、噪声地板 1024 token、TTL 5 分钟（`refs/pi/packages/coding-agent/src/core/cache-stats.ts:8-11`）；`compaction`/`branch_summary` 条目重置 `prev`，模型切换**不**豁免（同文件 `124-128`）；sticky `reportedCache` 区分“从未上报缓存的 provider”与“真全 miss”（`16-22`, `62-67`）；`detectCacheMiss` 在 `message_end`（落盘前）调用（`173-183`）。交互层仅当 miss ≥ 20k token 或 ≥ $0.1 才提示（`refs/pi/packages/coding-agent/src/modes/interactive/interactive-mode.ts:4522-4533`），`/session` 聚合 `computeCacheWaste`（同文件 `7118`）。
- **grok-build（Rust）**：`xai-token-estimation` 是唯一估算源：`BYTES_PER_TOKEN=4`、`IMAGE_TOKEN_ESTIMATE=765`、`exceeds_threshold` 纯整数算术（`refs/grok-build/crates/codegen/xai-token-estimation/src/lib.rs:10-21, 71-80`）。`TokenUsage` 跨三种 wire 归一：`prompt_tokens` 恒为完整提示（含 cache read/write），`cached_prompt_tokens` 只是命中子集，“不要相减”（`refs/grok-build/crates/codegen/xai-grok-sampling-types/src/conversation.rs:771-787`）；缓存命中从 OpenAI `prompt_tokens_details.cached_tokens` 或 Messages `cache_read_input_tokens` 映射（同文件 `799-817`）。账本 `UsageLedger` 分 `totals`/`by_model`，`UsageTotals.cost_usd_ticks` 为 `Option`、缺失记 `cost_missing_calls` 并暴露 `cost_is_partial()`（`refs/grok-build/crates/codegen/xai-chat-state/src/usage.rs:31-71`）；`incomplete` 标志显式声明“账单可能少计”，读取侧 fail-closed —— `Err` 不得当成空账（`refs/grok-build/crates/codegen/xai-chat-state/src/handle.rs:488-499`）；辅助调用（压缩等）不走 `record_main_loop_call`（`usage.rs:1-4, 117-130`）。`get_estimated_total_tokens` 混合“上次精确计数 + 此后 tool result 的 bytes/4 估算”（`handle.rs:505-521`），是压缩与 preflight overflow 的统一输入（`refs/grok-build/crates/codegen/xai-grok-shell/src/session/compaction.rs:2151-2205`）。
- **claude-code-analysis**：`getTokenCountFromUsage` 含 cache 读写（`refs/claude-code-analysis/src/utils/tokens.ts:46-53`）；`tokenCountWithEstimation` 回退到“最后一条带 usage 的 assistant 记录（含同一 `message.id` 的并行拆分记录）+ 其后消息的粗估”（`226-264`）；粗估按文件类型换字节/词比（JSON 为 2，`refs/claude-code-analysis/src/services/tokenEstimation.ts:203-231`）。无持久化按天缓存账本 —— 这是我们可以超过的点。
- **deepseek-harness**：本 issue 未取正面证据；不引用。

**小结**：pi 的缓存泄漏分解（idle/modelChanged/成本）最完整，grok 的账本不变量（partial/incomplete、主循环与辅助调用分离）最严谨，Claude Code 只在内存里粗估。可取：三者格式归一 + 账本分区；要避免：估算值混入计费、把“未上报缓存”误报成 0% 命中。

## 3. wonderful 的 SOTA 设计

`internal/wfcontext/tokens`，实现 `ContextEngine` 契约的 `TokenMeter`。三份数据，职责互斥：

1. **`MeterState`（内存，每会话）**：`calibrated: RatioModel`（按 `ModelKey` 维护字节比与固定 overhead 的 EMA，参考 `~/Code/pi-go/docs/04-context-and-lifecycle-design.md` §2.1.1 的本地先验：最近 8 样本中位数 + EMA、裁剪到 `[0.05,1.0]`，overhead 上限 `0.5×W`）；`last_usage *UsageAnchor` 带 `leaf_id` 与 `anchor_seq`；`projected()` = 锚点有效时为 `anchor.prompt+output + est(messages[anchor:])`，锚点在最近一次 `CompactionApplied`/`ContextEdited`/`ModelSwitched` 之前则整体重估。
2. **`UsageEvent`（落 session 日志，append-only）**：每次模型调用一条，`kind: MainLoop | Side(SideKind)`，`SideKind ∈ {Compact, BranchSummary, Title, ...}`；只有 `MainLoop` 进入 `session` 账本与 `day` 汇总的“主要用量”，`Side` 单列一桶（同 grok `usage.rs:117-130` 的分离，但显式入账）。
3. **`UsageLedger`（落 `~/.wonderful/usage.sqlite`）**：`usage_daily(day, model, main_input, main_output, cache_read, cache_write, reasoning, side_input, side_output, calls, cost_micros, cost_missing_calls)` + `cache_daily(day, model, calls, prompt_tokens, cached_tokens)`。`day` 由 `clock` 驱动（可注入测试时钟）；跨进程只追加/upsert。

错误码：`WF41xx`（token 域）：`WF4101 BudgetExceeded`、`WF4102 MeterStale`（锚点位于压缩前）、`WF4103 LedgerUnavailable`（账本读写失败，fail-closed）。

**相对参考更严的点**：(a) `MissKind` 枚举 `{ColdStart, PrefixChanged, Compaction, ModelSwitch, Idle, Unknown}`，把 pi 的 `modelChanged/idleMs` 与“压缩后首轮”统一；(b) 账本 `partial` 语义与 grok 一致但**按 `(day, model)`** 粒度；(c) 面板百分比只读 `projected()`，计费只读 `UsageEvent`，类型上分离。

## 4. 接口与契约

```go
// wfcontext/tokens.go (sketch)
type Usage struct {
	Prompt     uint64
	Completion uint64
	CacheRead  uint64
	CacheWrite uint64
	Reasoning  uint64
	CostMicros *uint64    // nil = missing
	CostSource CostSource // Provider | Catalog | Missing
}

type CostSource string

const (
	CostSourceProvider CostSource = "provider"
	CostSourceCatalog  CostSource = "catalog"
	CostSourceMissing  CostSource = "missing"
)

// TokenMeter is goroutine-safe.
type TokenMeter interface {
	Observe(ctx context.Context, e UsageEvent) error                                    // 回填锚点 + 校准 ratio/overhead
	Projected(ctx context.Context, conv *Conversation, window uint64) (Projection, error) // {Tokens, UsageTokens, TrailingEst, Stale}
	Usage(ctx context.Context, scope Scope) (Usage, error)                              // ScopeSession | ScopeDay(LocalDate)
	CacheStats(ctx context.Context, by CacheBy) (CacheStats, error)                     // by Model | Day
	Budget(ctx context.Context, cap *BudgetCap) error                                   // WF4101
}
```

```toml
[context.tokens]
calibrate = true                # 用 usage 校准 bytes/token 与 overhead
default_ratio = 0.25            # tokens/byte，首个样本前
image_tokens = 765              # 与 grok 常量对齐
warn_pct = [70, 90]             # 发出 ContextUsageWarn 事件
cache_ttl_secs = 300            # miss 归因 Idle 的门限（pi CACHE_TTL_MS）
miss_noise_floor = 1024
[budget]
max_spend_usd = 0.0             # 0 = 不设
max_session_input = 0
```

不变量：
- **计费真值**：`usage(scope)` 的每个分量只来自 `UsageEvent`；估算器输出永不写入账本。
- **锚点有效性**：`anchor.leaf_id` 不在当前分支或早于最近 `CompactionApplied` ⇒ `projected.stale = true` 且走全估。
- **账本 fail-closed**：`UsageLedger` 读失败返回 `WF4103`，UI 显示 “usage unavailable”，不得显示 0。
- **Prompt 口径**：各 provider 映射后 `prompt` 恒为完整提示，`cache_read ≤ prompt`，不得相减（对齐 grok `conversation.rs:771-777`）。

## 5. 验证方法

- **L1**：`Usage` 映射表（OpenAI chat / Responses / Anthropic Messages 三份 golden JSON → 同一 `TokenUsage`）。
- **L2**：`TokenMeter` 一致性套件：任意 usage 序列下 `usage()` 单调不减；`projected()` 在观察后立刻等于 `prompt+completion`；校准 ratio 收敛到注入的真实值 ±5%。
- **L3**：假 provider 返回带 429/5xx 的 usage，断言账本计数与 `cost_missing_calls`。
- **L4**：`wf run` 两次进程后 `usage.sqlite` 的 `usage_daily` 行累加正确；`wf usage --json` 输出与 sqlite 一致。
- **L6**：账本文件只读/损坏 → `WF4103` 且不影响发出请求的 `projected` 读数。

## 6. 测试方案

| 层 | 测试名 |
|---|---|
| L1 | `tokens::map::openai_chat_usage_normalizes_cache_subset`、`tokens::map::anthropic_cache_read_write`、`tokens::calibrate::ratio_ema_converges_within_five_pct` |
| L2 | `tokens::conformance::projected_equals_anchor_after_observe`、`tokens::conformance::stale_after_compaction_forces_reestimate`、`tokens::conformance::usage_monotonic_and_never_estimated` |
| L3 | `tokens::it::budget_cap_stops_before_next_call_and_still_records`、`tokens::it::cache_miss_classified_by_idle_model_compaction` |
| L4 | `tokens::e2e::usage_daily_accumulates_across_processes` |
| L6 | `tokens::fault::ledger_unreadable_returns_wf4103_not_zero` |
| L8 | `bench::tokens::observe_10k_messages_under_1ms`（计入 1002） |

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 三种 wire 的 usage JSON 映射为同一 `TokenUsage`；`prompt` 含 cache 读写子集且 `cache_read ≤ prompt` | `tokens::map::openai_chat_usage_normalizes_cache_subset` | ⬜ |
| AC-2 | 一次 `observe(MainLoop)` 后 `projected()` 等于 `prompt+completion+est(tail)`；锚点早于最近 `CompactionApplied` 时 `stale=true` | `tokens::conformance::projected_equals_anchor_after_observe` | ⬜ |
| AC-3 | 估算器输出不进入 `usage()`：从未 `observe` 的会话 `usage()` 全零，`projected()>0` | `tokens::conformance::usage_monotonic_and_never_estimated` | ⬜ |
| AC-4 | 达到 `max_spend_usd` 或 token cap 后下一次请求返回 `WF4101` 且不再调用 provider，账本仍记录已发生调用 | `tokens::it::budget_cap_stops_before_next_call_and_still_records` | ⬜ |
| AC-5 | cache miss 归因：idle ≥ TTL → `Idle`，模型切换 → `ModelSwitch`，压缩后首轮 → `Compaction`，无前置缓存信号 → 不计 | `tokens::it::cache_miss_classified_by_idle_model_compaction` | ⬜ |
| AC-6 | `cache_daily`/`usage_daily` 跨进程累加且按 `(day, model)` 可查 | `tokens::e2e::usage_daily_accumulates_across_processes` | ⬜ |
| AC-7 | 账本不可读时返回 `WF4103`，CLI 不显示 0 用量 | `tokens::fault::ledger_unreadable_returns_wf4103_not_zero` | ⬜ |
| AC-8 | 70%/90% 水线各发一次 `ContextUsageWarn`（同回合不重复） | `tokens::it::warn_thresholds_fire_once_per_crossing` | ⬜ |

## 8. 为什么这是 SOTA

| 维度（docs/006） | 参考基线 | 本 issue |
|---|---|---|
| D1.4（压缩预算不超窗口） | pi 单口径 `estimateContextTokens`；Claude Code 仅内存粗估 | 校准后 `projected()` 作为 0202 唯一触发输入 |
| D5.3（token overhead） | grok 常量 `IMAGE_TOKEN_ESTIMATE` / bytes4 | 同常量 + 实测校准 ratio，中英文都不过低估 |
| 账本 | grok `UsageLedger` partial/incomplete 语义最完整，但不持久化 | 持久化到 sqlite，按天/模型/主循环 vs 辅助分离 |
| 缓存度量 | pi 有 `computeCacheWaste` 但仅会话内；pi-go（本地先验）已做 `cache_daily` | 会话内 + 按天/模型落盘，并带六类 `MissKind` |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-token-estimation/src/lib.rs:10-21` — `BYTES_PER_TOKEN=4`、`IMAGE_TOKEN_ESTIMATE=765`。
- `refs/grok-build/crates/codegen/xai-token-estimation/src/lib.rs:71-80` — `exceeds_threshold` 整数算术。
- `refs/grok-build/crates/codegen/xai-grok-sampling-types/src/conversation.rs:771-817` — `TokenUsage` 归一与 cache 映射。
- `refs/grok-build/crates/codegen/xai-chat-state/src/usage.rs:31-71, 117-130, 142-144` — `UsageLedger`/`partial`/主循环分离。
- `refs/grok-build/crates/codegen/xai-chat-state/src/handle.rs:488-521` — `Err` 不可当空账、`estimated_total` 混合口径。
- `refs/pi/packages/ai/src/types.ts:485-517` — pi `Usage`。
- `refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:140-142, 196-264, 298-349` — `calculateContextTokens`、`estimateContextTokens`、`estimateProjectedContextTokens`、`estimateTokens`。
- `refs/pi/packages/coding-agent/src/core/cache-stats.ts:8-22, 62-67, 124-128, 173-183` — miss 检测、sticky `reportedCache`、压缩重置。
- `refs/pi/packages/coding-agent/src/modes/interactive/interactive-mode.ts:4522-4533, 7118` — miss 提示阈值与聚合。
- `refs/claude-code-analysis/src/utils/tokens.ts:46-53, 226-264` — usage 计数与粗估回退。
- `refs/claude-code-analysis/src/services/tokenEstimation.ts:203-231` — bytes/token 粗估与文件类型比。
- 本地先验（非 refs）：`~/Code/pi-go/docs/04-context-and-lifecycle-design.md` §2.1.1（校准 ratio/overhead 公式）；`~/Code/pi-go/docs/16-sota-acceptance.md` AC-G-16（`cache_daily` 持久化口径）。
- `[unverified]` pi-go `internal/telemetry` 的 `cache_daily` 表具体列（本次只读 docs，未读 Go 源码）。
- `[unverified]` deepseek-harness 的 usage 处理：未找到对应模块，不作断言。

## 10. 风险与回滚

- **校准漂移**：ratio 被异常样本拉偏 → 已裁剪到 `[0.05,1.0]` 并用 8 样本中位数；`calibrate=false` 回退到固定 `default_ratio`。
- **账本写放大**：每次调用一次 upsert；WAL 模式 + 批量提交（每回合一次）。
- **隐私**：账本只存计数与模型 id，不存 prompt/响应文本；与 0504 脱敏互不依赖。
- **回滚**：`context.tokens` 是内置插件，`disable=["context.tokens"]` 时 0202 回退为纯保守估算（`projected` 全估）并在 `wf doctor` 报 `WF41xx` 警告；不删已写的 sqlite。
- **后续**：按项目/subagent 维度的成本归因（依赖 0401 的 subagent id），留给 1002 bench 的分模型对比。
