# 0201 — context.tokens: token meter & usage accounting

| 字段 | 值 |
|---|---|
| ID | 0201 |
| 插件 id | `context.tokens` |
| 插件类型 (PluginKind) | TokenMeter（`token-meter`，与 `context-engine` 分开，见实现差异） |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | done (2026-12-21) |
| depends-on | 0103 |
| blocks | 0202 |
| labels | `area:context`, `type:plugin`, `type:token-meter`, `sota:D1.4`, `sota:D5.3` |

> **Reuse-first 结论（2026-12-21 修订）**：没有引入 `tiktoken-go`。BPE 表按模型族划分，无法覆盖 Anthropic/Bedrock/Google 的分词器，且中文仍需 provider usage 校准；因此估算器用 CJK-aware 加权字节 + provider usage 在线校准（见 `docs/012-library-decisions.md`）。计费口径从不使用估算值。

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

`internal/wfcontext/tokens`，提供 `wfcore.TokenMeter`。三份数据，职责互斥：

1. **`MeterState`（内存，每会话）**：`models: map[ModelKey]RatioModel`（最近 8 样本中位数 + EMA、裁剪到 `[0.05,1.0]`，overhead 上限 `0.5×W`）；`anchor{tokens, surface}` 记录 provider 实报总量与该次消息面价格；`projected()` = `anchor.tokens + (currentSurface - anchor.surface)`，压缩以负 delta 直接收缩，锚点保留；只有模型切换、rewind、reset 才 `Invalidate` 并置 `Stale`。
2. **会话账（内存）**：只累加 `MainLoop` 调用；`Side`（压缩摘要等）写入 `usage_daily.side_*`，不污染会话口径。
3. **`UsageLedger`（落 `~/.wonderful/usage.sqlite`）**：`usage_daily(day, model, main_input, main_output, cache_read, cache_write, reasoning, side_input, side_output, calls, cost_micros, cost_missing_calls)` + `cache_daily(day, model, calls, prompt_tokens, cached_tokens, misses, missed_tokens, cold, prefix_changed, compaction, model_switch, idle)`。`day` 由可注入时钟驱动；跨进程只追加/upsert。

实现落点：`Observe` 在每次 provider 调用结束后由引擎调用；`Projected` 在请求前调用并记录加权字节数，供下一次 `Observe` 校准。`UsageEvent` 没有落 session 日志——会话日志只存不可变 transcript 事实，用量属于账本；这样重放 transcript 不会被账本行污染。

错误码：`WF4110 BudgetExceeded`、`WF4111 MeterStale`（无可用锚点，例如换模型后；当前实现用 `Projection.Stale` 表达，保留码位给需要硬失败的调用方）、`WF4112 LedgerUnavailable`（账本读写失败，fail-closed）、`WF4113 InvalidConfig`。

**相对参考更严的点**：(a) `MissKind` 枚举 `{ColdStart, PrefixChanged, Compaction, ModelSwitch, Idle, Unknown}`，把 pi 的 `modelChanged/idleMs` 与“压缩后首轮”统一；(b) 账本 `partial` 语义与 grok 一致但**按 `(day, model)`** 粒度；(c) 面板百分比只读 `projected()`，计费只读账本，类型上分离；(d) 压缩用有符号 surface delta 收缩投影并保留 provider 锚点（deepseek 的模型，pi 在压缩后直接作废锚点），比“压缩后整体重估”少一次全量误差；(e) 结构 framing 与 JSON 密度单独计价（deepseek/Claude Code 的做法），校准只吸收剩余差异。

## 4. 接口与契约

```go
// internal/wfcore/capabilities.go (implemented contract)
type TokenMeter interface {
	CountText(text string) int
	Projected(msgs []message.Message, model string) Projection
	Warnings(p Projection) []UsageWarning // 70/90 水线，每次跨越只发一次
	Observe(ctx context.Context, o UsageObservation) error
	NoteCompaction()                  // 下一次 miss 归因 Compaction；锚点保留
	Budget(ctx context.Context) error // WF4110
	Invalidate(reason string)         // "model_switch" | "rewind" | "reset"
}

type Projection struct {
	Tokens       uint64 // anchor.tokens + 有符号 surface delta
	UsageTokens  uint64 // provider 实报的 anchor 总量（优先 totalTokens）
	SurfaceDelta int64  // 当前消息面价格 - 锚点时的消息面价格；压缩后为负
	Stale        bool   // 无可用锚点（换模型/rewind/reset）
	Window       uint64
}

// internal/wfcontext/tokens
type Usage struct {
	Prompt     uint64
	Completion uint64
	CacheRead  uint64
	CacheWrite uint64
	Reasoning  uint64
	CostMicros *uint64    // nil = missing
	CostSource CostSource // Provider | Catalog | Missing
}
```

```toml
[plugins.options.context.tokens]
calibrate = true                # 用 usage 校准 ratio/overhead
default_ratio = 0.25            # tokens/weighted-byte，首个样本前
image_tokens = 765              # 与 grok 常量对齐
warn_pct = [70, 90]             # 发出 ContextUsageWarn 事件
cache_ttl_secs = 300            # miss 归因 Idle 的门限（pi CACHE_TTL_MS）
miss_noise_floor = 1024
context_window = 200000         # catalog 无条目时的窗口
count_tokens = "auto"           # Anthropic count_tokens；"off" 关闭
count_tokens_threshold_pct = 60 # 投影达到窗口百分比才请求精确计数
ledger = "~/.wonderful/usage.sqlite"   # "none" 关闭持久化

[plugins.options.context.tokens.budget]
max_spend_usd = 0.0             # 0 = 不设
max_session_input = 0
max_session_output = 0
```

不变量：
- **计费真值**：`Usage()` 与账本的每个分量只来自 `Observe`；估算器输出永不写入账本。
- **锚点有效性**：`Invalidate("model_switch"|"rewind"|"reset")` 后 `Projected().Stale = true` 且走全估；压缩通过 `SurfaceDelta` 负值收缩投影，锚点保持有效。
- **账本 fail-closed**：账本打开/读写失败返回 `WF4112`，CLI 输出 “usage unavailable”，不得显示 0。
- **Prompt 口径**：各 wire 映射后 `prompt` 恒为完整提示，`cache_read ≤ prompt`，不得相减（对齐 grok `conversation.rs:771-777`）。Anthropic/Bedrock 的 `input_tokens` 不含 cache，映射时相加；OpenAI/Google 已包含，不相加。

## 5. 验证方法

- **L1**：`Usage` 映射表（OpenAI chat / Responses / Anthropic Messages 三份 golden JSON → 同一 `TokenUsage`）。
- **L2**：`TokenMeter` 一致性套件：任意 usage 序列下 `usage()` 单调不减；`projected()` 在观察后立刻等于 `prompt+completion`；校准 ratio 收敛到注入的真实值 ±5%。
- **L3**：假 provider 返回带 429/5xx 的 usage，断言账本计数与 `cost_missing_calls`。
- **L4**：`wf run` 两次进程后 `usage.sqlite` 的 `usage_daily` 行累加正确；`wf usage --json` 输出与 sqlite 一致。
- **L6**：账本文件只读/损坏 → `WF4103` 且不影响发出请求的 `projected` 读数。

## 6. 测试方案

| 层 | 测试名 |
|---|---|
| L1 | `TestUsageMapsAcrossWires`、`TestAnthropicSSECacheReachesCanonicalUsage`、`TestRatioEmaConvergesWithinFivePercent` |
| L2 | `TestProjectedEqualsAnchorAfterObserve`、`TestCompactionRepricesWithoutDroppingAnchor`、`TestUsageIsNeverEstimated` |
| L3 | `TestBudgetRefusesNextRequest`、`TestBudgetStopsBeforeProviderCall`、`TestCacheMissClassification` |
| L4 | `TestUsageDailyAccumulatesAcrossProcesses`、`TestBinaryUsageJSONMatchesLedger` |
| L6 | `TestLedgerUnreadableReturnsWF4112`、`TestBinaryUsageUnavailableIsNotZero`、`TestLedgerDisabledIsNil` |
| L8 | `TestWarnThresholdsFireOncePerCrossing`（`observe_10k_messages_under_1ms` 计入 1002） |

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 三种 wire 的 usage JSON 映射为同一 `TokenUsage`；`prompt` 含 cache 读写子集且 `cache_read ≤ prompt` | `TestUsageMapsAcrossWires`、`TestAnthropicSSECacheReachesCanonicalUsage` | ✅ |
| AC-2 | 一次 `observe(MainLoop)` 后 `projected()` 等于 `anchor + (currentSurface - anchor.surface)`；消息面不变时等于 provider 总量；压缩后锚点保留且投影收缩；换模型/rewind 时 `stale=true` | `TestProjectedEqualsAnchorAfterObserve`、`TestCompactionRepricesWithoutDroppingAnchor` | ✅ |
| AC-3 | 估算器输出不进入 `usage()`：从未 `observe` 的会话 `usage()` 全零，`projected()>0` | `TestUsageIsNeverEstimated` | ✅ |
| AC-4 | 达到 `max_spend_usd` 或 token cap 后下一次请求返回 `WF4110` 且不再调用 provider，账本仍记录已发生调用 | `TestBudgetRefusesNextRequest`、`TestBudgetStopsBeforeProviderCall` | ✅ |
| AC-5 | cache miss 归因：idle ≥ TTL → `Idle`，模型切换 → `ModelSwitch`，压缩后首轮 → `Compaction`，无前置缓存信号 → 不计 | `TestCacheMissClassification` | ✅ |
| AC-6 | `cache_daily`/`usage_daily` 跨进程累加且按 `(day, model)` 可查 | `TestUsageDailyAccumulatesAcrossProcesses`、`TestBinaryUsageJSONMatchesLedger` | ✅ |
| AC-7 | 账本不可读时返回 `WF4112`，CLI 不显示 0 用量 | `TestLedgerUnreadableReturnsWF4112`、`TestBinaryUsageUnavailableIsNotZero` | ✅ |
| AC-8 | 70%/90% 水线各发一次 `ContextUsageWarn`（同回合不重复） | `TestWarnThresholdsFireOncePerCrossing` | ✅ |
| AC-9 | Anthropic wire 在投影达到阈值时调用 `count_tokens` 得到精确 prompt；该计数只做锚点、不进账；调用失败回退估算 | `TestAnthropicCountTokens`、`TestExactCountOnlyNearWindow`、`TestPrimeUsesExactCountWithoutBilling` | ✅ |

### 实现差异（2026-12-21）

- **独立插件类型**：`context-engine` 已被 `context.compact` 占用且每种 kind 只能有一个实例，因此新增 `token-meter` kind（`context.tokens`）。`wfcore.TokenMeter` 是唯一契约。
- **锚点 = provider 总量 + 消息面价格**（借鉴 deepseek token-meter）：`Observe` 记录 `anchor{tokens, surface}`，之后 `Projected` 只按 `currentSurface - anchor.surface` 的有符号 delta 调整。压缩把 delta 变负，投影立刻收缩且不丢 provider 真值；换模型、rewind、reset 才 `Invalidate`。这比“锚点 + 尾部估算”更准，也避免了压缩后整体重估。
- **provider total 优先**：`Observe` 优先使用 `Usage.TotalTokens`（pi 的做法），缺失时退回 `prompt+completion`，reasoning/框架开销不会被漏掉。
- **Anthropic 精确计数**（借鉴 Claude Code）：`provider.goai` 对 `kind="anthropic"` 配置实现 `wfcore.TokenCounter`，调用 `POST /v1/messages/count_tokens`；引擎只在投影 ≥ `count_tokens_threshold_pct` 时请求一次，`Prime` 把它装成锚点。计数是权威但不计费，所以 `Usage()` 与账本保持为零；失败时静默回退估算。其他 wire 不暴露该端点。
- **结构开销与 JSON 密度**：每条消息 4 token role framing、每个 block 4 token 结构开销（deepseek 常量），tool call 的 JSON 参数按 2 bytes/token 计价（Claude Code 对 JSON 的取值）。校准比值仍吸收 provider 的实际框架差异。
- **校准输入来自投影**：`Observe` 不携带消息，引擎在请求前调用 `Projected` 记录加权字节数，`Observe` 用它做 ratio/overhead 校准；跳过投影的调用不校准，但仍入账。
- **成本缺失显式化**：goai 不返回成本，`CostMicros=nil`、`cost_missing_calls` 累加，`wf usage` 显示 `n/a` 与 `partial=yes`。设置 `max_spend_usd` 但没有成本来源时 `Budget` 返回 `WF4112`，避免把“未知”当“0 花费”。
- **ColdStart 不计**：首轮没有前置缓存信号，无法区分“冷缓存”和“provider 不上报缓存”，因此按 AC-5 不计；`MissColdStart` 保留在枚举中供后续 provider 显式上报时使用。
- **账本写入失败不丢响应**：引擎把 `Observe` 的错误转成 `ErrorEvent`，turn 继续；`wf usage` 仍 fail-closed。
- **`wf usage`**：新增 `usage` 子命令（`--json`、`--day`、`--model`），与 sqlite 行一一对应。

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

## 11. 实现差异与遗留（真实模型 dogfooding 补充）

1. **cache 语义按响应算术归一，不只看 wire 家族**：Anthropic/Bedrock 明确把 cache 放在 input 之外；但 OpenAI 兼容网关不一定遵循 OpenAI 的“包含”约定——qiniu（`api.qnaigc.com`）的 `prompt_tokens` 是未缓存部分，`total = prompt + cached + completion`。`NormalizeUsageForWire` 现在检测 `cached > prompt` 或 `total >= prompt+cached+output` 并补齐 input，避免 hit% > 100% 的失真账本（`TestUsageMapsAcrossWires` 覆盖包含/互斥两种形状）。
2. **`wf usage` 对旧口径行标注 `n/a`**：历史记录里可能出现 cached > prompt，CLI 不再打印不可能的命中率。
