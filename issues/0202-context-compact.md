# 0202 — context.compact: L0 spill → L1 prune → L2 summary → L3 handoff

| 字段 | 值 |
|---|---|
| ID | 0202 |
| 插件 id | `context.compact` |
| 插件类型 (PluginKind) | ContextEngine（`Compactor` 契约） |
| 里程碑 | M2 |
| 优先级 | P0 |
| 状态 | in-progress |
| depends-on | 0201, 0105 |
| blocks | 0404 |
| labels | `area:context`, `type:plugin`, `type:compactor`, `sota:D1.3`, `sota:D1.4`, `sota:D3.4`, `sota:D4.3` |
| SOTA level | SOTA-design (AC-10 live/pi-go evidence: BF-0202-RECALL) |

## 1. 背景与目标

长会话下单一“摘要一次”会把上下文压成一个不透明字符串：前缀缓存失效、工具调用对可能被切散、失败时无路可退。目标是四层可独立降级、每一步**可按编号撤销**的压缩：

- **L0 spill**：大 tool 结果落盘，消息里只留头尾视图 + `recall` 路径，保证原始观测永远可重取。
- **L1 prune**：不调 LLM 的观测遮蔽，按固定批量推进前缀，保护最近回合与错误首行。
- **L2 摘要**：调 LLM 的滚动摘要；切点绝不落在 `tool_call`/`tool_result` 之间；`stop_reason=length` 视为失败。
- **L3 handoff**：宿主生成的 `<runtime-state>` + 用户可编辑的 handoff 文档，与模型摘要合并注入。

硬约束（docs/002 的不变量）：压缩后 `system` 字节逐个相同；首条 user 消息保留；`CompactionApplied{summary, first_kept}` 追加进日志且可 rewind；压缩后下一次请求不超窗口。

## 2. 参考实现剖析

- **pi（TS）**：四类压缩策略里的“摘要 + 切点”最完整。`CompactionSettings{enabled, reserveTokens:16384, keepRecentTokens:20000}`（`refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:120-130`）；`shouldCompact = contextTokens > window - reserveTokens`（`267-270`）；切点从新到旧累计估算直到 `keepRecentTokens`，**只在 user/assistant 处切，绝不在 toolResult**（`353-367, 448-504`），若切在带 tool_calls 的 assistant 上则其后续 tool 结果保证留在保留侧（`448-457`）；回合内可用 `TURN_PREFIX_SUMMARIZATION_PROMPT` 先摘要回合前缀（`930-946, 982-1023`）；`getSummarizationFailure` 对 `error` 与 `length` 都拒绝落盘（`586-593`）；摘要请求 `cacheRetention:"none"` 不写缓存（`627-634`），并带 `retryAssistantCall`（`618-641`）；`prepareCompaction` 在投影上计算、从上次保留边界起取输入（`862-927`）；结果 `CompactionResult{summary, firstKeptEntryId, tokensBefore, usage, details{readFiles, modifiedFiles}}`（`105-114, 1052-1059`）。无 L1 prune、无失败阶梯（摘要失败即抛错）。
- **grok-build（Rust）**：策略面最宽。`CompactionPolicy{auto_compact_threshold_percent:85, compact_model, memory_flush_enabled, wall_clock_budget_secs:300, two_pass_enabled}`（`refs/grok-build/crates/codegen/xai-grok-agent/src/compaction.rs:2-33`）；阈值判定 `exceeds_threshold(used, cw, pct)`（`refs/grok-build/crates/codegen/xai-grok-shell/src/session/compaction.rs:2095-2112`）；**两遍预计算**：usage 到 `threshold - 10%` 时后台把约 95% 前缀摘要成 NOTE₁ 并缓存，按前缀指纹（内容 hash）校验有效性（`compaction.rs:58-92, 179-206, 232-301`，`refs/grok-build/crates/codegen/xai-grok-shell/src/session/two_pass.rs:7-13`）；**输入阶梯** `Verbatim → VerbatimFitted → Lossy`：overflow 时逐级把输入 `fit_conversation_to_budget` 到预算（`compaction.rs:406-434, 1006, 1086-1091, 1196-1262`），`lossy_input_budget = 0.7×W − tools`（`406-408`），`SUMMARY_BUDGET_RESERVE_TOKENS = 32_768`（`58`）；失败按 `SuppressReason{CreditBlock, Size, Auth, Schema, Other}` 分级抑制自动压缩（`460-478`），确定性错误不再重试（`1243-1300` 区间 `deterministic` 分支），瞬时错误有界重试 `max_retries=3, retry_delay_secs=3`（`991-992`）；压缩落 `compaction_checkpoints/<uuid>.json`（`refs/grok-build/crates/codegen/xai-grok-shell/src/session/compaction.rs:2453-2490`）；分段落盘 `compaction/segment_NNN.md` + `INDEX.md`，带 `## Turn statistics` 与四档 detail，单段 5 MB 上限按整轮截断（`refs/grok-build/crates/codegen/xai-compaction-transcript/src/lib.rs:18-49, 442-511`）；fork 会话保留继承前缀（`compaction.rs:481-503, 1937-1950`）。**坑**：`two_pass_enabled` 默认 `false`（`compaction.rs:32`）；两遍首次仍须等 pass-2；Note₁ 靠指纹失效，改题/rewind 即作废。
- **claude-code-analysis**：`autoCompact` 有三级防空：`MAX_OUTPUT_TOKENS_FOR_SUMMARY=20_000`、`AUTOCOMPACT_BUFFER_TOKENS=13_000`（`refs/claude-code-analysis/src/services/compact/autoCompact.ts:30, 62`）、连续失败 3 次熔断 `MAX_CONSECUTIVE_AUTOCOMPACT_FAILURES`（同文件 `70, 262, 343`）；压缩前剔除图片与重复注入附件（`refs/claude-code-analysis/src/services/compact/compact.ts:145, 211`）；**PTL 防御**：摘要请求自身过长时 `truncateHeadForPTLRetry` 按 token 缺口或 20% 丢最旧分组，最多 `MAX_PTL_RETRIES=3`（同文件 `227, 243-291, 466-467`）；压缩后重注工作区文件/Plan/Skill/延期工具声明（`533-567`）。无 prune、无两遍预计算。
- **deepseek-harness**：本 issue 未取正面证据；不引用。

**小结**：pi 提供正确的切点与摘要契约；grok 提供预计算、输入阶梯与抑制状态机；Claude Code 提供熔断与 PTL 兜底。我们要把三者合并，并补上它们都缺的“无 LLM 的 L1 prune + 6 级失败阶梯 + 重算可重放”。

## 3. wonderful 的 SOTA 设计

`internal/wfcontext/compact`，单一 `Compactor` 插件，内部四阶段流水线，每阶段产出可序列化的 `CompactStep`：

1. **L0 spill（事件驱动，不等压缩）**：tool result 超过 `spill_bytes`（默认 8 KB）时写入 `~/.wonderful/spill/<session>/<call_id>.txt`（sha256 去重），消息内替换为 `[spilled: N bytes, path; head/tail …]`；`recall` token 由 0308 实现读回。原始全文永远保留在日志里。
2. **L1 prune（不调 LLM）**：条件 `projected ≥ prune_start` 且可回收 ≥ `prune_min_reclaim`；保护最近 `prune_protect_turns` 回合、最近 `prune_protect_tokens` 与 `protected_tools` 的结果；按 `prune_batch` 整批推进（默认 20k token），两次 prune 之间前缀不变；骨架保留错误首行 200 字符。只改“模型视图”，日志与 UI 仍是全文。
3. **L2 摘要**：切点算法同 pi（从新累计到 `tail_keep`，绝不切 toolResult，切在带 tool_calls 的 assistant 时其全部结果在保留侧），另加 `tail_keep ≤ min(tail_max, 0.5×compact_at)` 防“压完立刻再压”；输入起点 = 上次 `first_kept`（不是 compaction 条目）；摘要 prompt 固定 Markdown 节（Goal/Constraints/Progress/Key Decisions/Next Steps/Critical Context + 追加“保留项清单”）；只接受 `stop_reason ∈ {stop, end_turn}`；摘要请求不写 prompt cache。
4. **L3 handoff**：压缩完成后在摘要之后插入宿主生成的 `<runtime-state>`（未完成 todo、本会话修改文件列表、后台任务/子 agent id、最近失败命令首行、当前 model/effort、指令文件 digest），并写 `handoffs/<n>.md` 供 `/handoff` 查看/编辑后生效。

**后台预计算（可选 `precompute=true`）**：空闲回合且 `projected ≥ compact_at − precompute_lead` 时后台对“按当前切点将被裁掉的前缀”做 pass-1 摘要，缓存键 = `sha256(前缀消息的规范化序列化)`；若实际触发时前缀仍是该键的严格前缀，则复用并只增量处理尾部；否则丢弃。缓存不落会话可见条目。

**失败阶梯（6 级，D4.3）**：

| 级 | 动作 | 触发 |
|---|---|---|
| 1 | 原样重试摘要（瞬时可重试错误，有界 2 次） | 网络/5xx/流中断 |
| 2 | 输入中的 tool 结果只留首 100 行 + 尾 100 行（错误结果留全文），重试 | 输入过长（400/context_length） |
| 3 | 摘要区间从最旧端裁 25% → 50% → 75%，切点右移重试 | 第 2 级仍过长 |
| 4 | 按比例缩放 tool 响应内容（0.85/0.7/0.5/0.35）重试 | 第 3 级仍过长 |
| 5 | 无 LLM 抽取式摘要：标题路径 + 用户消息原文（截断 500 字符）+ 修改文件 + todo + 最近 3 条错误 | 所有 LLM 级失败 |
| 6 | 仅 L1 prune，不落 compaction；回合提示“上下文已压缩，请重试”，下回合再试 | 第 5 级也失败或 `length` 截断 |

任何一级都不落半截摘要。另设 `consecutive_failures ≥ 3` 熔断（学 Claude Code）与时段抑制（信用/配额错误 fail-fast，不重试）。

**事件与 rewind**：`CompactionApplied{summary, first_kept, tokens_before, tokens_after, trigger: Auto|Manual|Overflow, mode: Summary|PruneOnly, details, usage}` 追加进 `SessionEvent`；投影重建规则：`[system, first_user_head, summary, runtime_state, tail(first_kept..)]`。rewind 到压缩前分支时该事件不在路径上，摘要自动消失；rewind 到压缩后沿用它。`CompactStep` 记 `step_id`，`/rewind --steps` 可按步撤销。

**错误码**（`WF42xx`）：`WF4201 CompactionInputTooLong`、`WF4202 SummaryTruncated`、`WF4203 LadderExhausted`、`WF4204 CutPointInvalid`（无合法切点）、`WF4205 CompactionCancelled`。

## 4. 接口与契约

```go
// wfcontext/compact.go (sketch)
// Compactor is goroutine-safe.
type Compactor interface {
	Plan(ctx context.Context, proj *Conversation, m TokenMeter, cfg *CompactCfg) (CompactionPlan, error)
	Summarize(ctx context.Context, plan *CompactionPlan, prev *string, cx *CancelToken) (SummaryOut, error)
	Apply(ctx context.Context, proj Conversation, plan CompactionPlan, s SummaryOut) (CompactionEvent, Conversation)
	Precompute(ctx context.Context, proj *Conversation, m TokenMeter) (*PreparedJob, error) // 后台，无副作用；nil = 无
}

type CompactionPlan struct {
	FirstKept    EntryId
	SplitTurn    bool
	TailBudget   uint64
	PrefixDigest [32]byte
	Prune        []PruneOp
}
```

```toml
[context.compact]
tail_keep = 20000            # 或 tail_ratio=0.10, clamp(tail_min=8192, tail_max=48000)
reserve_tokens = 16384
compact_ratio = 0.85
max_trigger_tokens = 480000  # 0 = 关闭上限（1M 窗口保护）
prune_start_ratio = 0.60
prune_protect_tokens = 40960
prune_protect_turns = 2
prune_min_reclaim = 20480
prune_batch = 20480
protected_tools = ["todo", "ask", "memory", "subagent"]
spill_bytes = 8192
precompute = true
precompute_lead_tokens = 60000
max_consecutive_failures = 3
summary_timeout_secs = 300
max_summary_tokens = 8192
```

不变量（property test / rapid，见 0901）：
- `apply` 后 `conv.system` 与压缩前逐字节相同；`tail(first_kept..)` 是原消息的后缀；`summary` 紧随首条 user 之后。
- 任何合法输出中不存在无匹配 `ToolResult` 的 `ToolCall` 落在被裁区间；跨边界的 `tool_call` 对整体落在保留侧。
- `plan` 对同一 `(conv, meter, cfg, prev)` 纯函数、`apply` 纯函数；`summarize` 是唯一有 I/O 的步骤且可取消（取消不落事件）。
- 压缩后 `meter.projected` 记录 `tokens_after < tokens_before`，且 `tokens_after ≤ window`（否则 L0/L1 循环直到满足或返回 `WF4203`）。

## 5. 验证方法

- **假 provider**（0901）录制引擎“实际发出的 messages”：压缩后下一条请求断言 `messages[0]` 与压缩前相同字节，第一轮被裁内容不再出现，摘要文本在请求中；为每个阶梯级注入对应故障（400 context_length / 摘要 length 截断 / 超时 / 取消）。
- **L5 golden replay**：固定会话 fixture 重放得同一 `CompactionEvent` 与同一请求序列。
- **L6 故障注入**：摘要服务在 1–6 级分别失败，断言走了预期级且最终落/不落合法事件。
- **L7 property test（rapid）**：随机历史 + 随机触发点下验证三条不变量。
- **bench**：脚本化“查事实”探针题（D1.4 召回）在压缩前后的答案是同一套，对比 pi-go 同场景。

## 6. 测试方案

| 层 | 测试名 |
|---|---|
| L1 | `compact::cut::never_splits_tool_pair`、`compact::cut::split_turn_emits_prefix_summary`、`compact::ladder::levels_1_to_6_selected_by_injected_fault`、`compact::apply::system_bytes_unchanged_after_apply` |
| L2 | `compact::conformance::apply_preserves_prefix_and_tail_suffix`、`compact::conformance::summary_after_first_user_head` |
| L3 | `compact::it::fake_provider_sees_summary_and_not_pruned_prefix`、`compact::it::precompute_cache_hit_skips_summary_call`、`compact::it::summary_length_stop_is_rejected` |
| L4 | `compact::e2e::wf_run_compacts_and_resumes_with_same_prefix` |
| L5 | `compact::golden::fixed_session_replays_identical_compaction_event` |
| L6 | `compact::fault::ladder_exhausted_falls_back_to_prune_only`、`compact::fault::cancel_during_summary_leaves_log_untouched`、`compact::fault::three_consecutive_failures_trip_breaker` |
| L7 | `compact::prop::random_history_no_orphan_and_prefix_stable`、`compact::prop::tail_keep_never_exceeds_half_compact_at` |
| L8 | `bench::compact::probe_fact_recall_vs_pi_go`（计入 1002） |

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 任意历史下切点不落在 `tool_call` 与其 `tool_result` 之间；无 orphan `ToolCall` | `TestCutPointNeverSplitsToolPair` | ✅ |
| AC-2 | 压缩后下一次请求 `messages[0]` 与压缩前逐字节相等；首条 user 保留；摘要紧随其后 | `TestApplyKeepsHeadSummaryTail`、`TestRunCompactsAndKeepsPrefix` | ✅ |
| AC-3 | 6 级阶梯每级有注入测试：第 1–4 级重试成功落事件，第 5 级落抽取式摘要，第 6 级只 prune 且不落 compaction | `TestLadderLevels`（level1..6） | ✅ |
| AC-4 | `stop_reason=length` 的摘要被拒绝，日志无 `CompactionApplied`，返回 `WF4202` | `TestSummaryLengthIsRejected` | ✅ |
| AC-5 | 预计算命中后实际 `Compact` 不再调用摘要模型（摘要调用计数不增） | `TestPrecomputeSkipsSummaryCall` | ✅ |
| AC-6 | 压缩后 `tokens_after < tokens_before` 且 `tokens_after ≤ window`；否则继续 L0/L1 或 `WF4203` | `TestCompactProducesEvent`、`TestLadderLevels/level6_prune_only` | ✅ |
| AC-7 | 取消摘要不追加任何事件，日志字节不变 | `TestCancelLeavesNoEvent` | ✅ |
| AC-8 | 连续失败 3 次后该会话不再自动触发压缩 | `TestBreakerTripsAfterThreeFailures` | ✅ |
| AC-9 | 固定会话 replay 得到同一 `CompactionEvent` 与同一请求序列（D1.1） | `TestCompactionIsDeterministic`、`TestCompactionProjectionAndReopen` | ✅ |
| AC-10 | 探针题召回 ≥ pi-go 同场景，且请求 ≤ 窗口（D1.4） | `TestLiveProbeRecallAfterCompaction`（live，默认 skip；BF-0202-RECALL） | ⬜ |

### 实现差异（deltas from spec）

1. **L0 在压缩时执行，不是事件驱动**：`Compact` 先用 `tool.output` 的 spill 服务把超过 `spill_bytes` 的 tool result 换成头尾视图（复用 0308 的 `recall` token），再规划切点。0308 已经承担 fs/shell 的实时落盘；本 issue 只保证“压缩时模型视图有界”。
2. **预计算缓存键是前缀消息的规范化 digest**，命中时 `summarize` 直接返回缓存、不产生模型调用（AC-5 用调用计数证明）。
3. **`length` 截断直接返回 `WF4202`**，不落到 level 5/6：它意味着摘要预算不足，应由调用方调整 `max_summary_tokens`，静默降级会掩盖配置问题。其他 LLM 失败走 level 5 抽取式摘要。
4. **新增配置 `disable_extractive_fallback`**：关闭 level 5，让第 6 级（仅 prune、不落 compaction）可被确定性测试。
5. **handoff 文档**：`handoff_dir` 非空时写 `handoff-<n>.md`；默认关闭，`/handoff` 的编辑回灌留给 0802。
6. **token 计量是本地估算**（4 字节/token），0201 落地后替换；阈值参数与 0201 的校准无关。
7. 摘要请求走 `provider.goai`，`summary_model` 缺省用 provider 的 `default_model`；`context.compact` 把 `provider.goai` 作为硬依赖以获得确定初始化顺序。

## 8. 为什么这是 SOTA

| 维度 | 参考 | 本 issue |
|---|---|---|
| D1.3 前缀稳定 | Grok/pi 压缩后重发整段 prompt，无字节相等契约 | 测试化不变量 + 重注 `<runtime-state>` 不碰 system |
| D1.4 压缩召回 | pi：`stop_reason=length` 已拒绝但无阶梯；Grok：三档输入阶梯；Claude Code：3 次熔断 | 6 级阶梯 + 熔断 + prune-only 兜底 |
| D3.4 四层 | pi-go（本地先验）证明四层可行 | L0 spill 对齐 0308 `recall`；L1 prune 对齐 grok 批量推进；L2 同 pi；L3 handoff 可编辑 |
| D4.3 失败阶梯 | 参考至多 3 档（Grok Verbatim/Fitted/Lossy）或 1 档（Claude PTL） | 6 档 + 半截摘要永不落盘 |

## 9. 溯源 (Sources & traceability)

- `refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:105-130` — `CompactionResult`、`DEFAULT_COMPACTION_SETTINGS`。
- `refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:267-270, 353-367, 448-504` — `shouldCompact`、切点规则、`findCutPoint`。
- `refs/pi/packages/coding-agent/src/core/compaction/compaction.ts:586-593, 618-641, 930-946, 1052-1059` — 失败判定、重试、回合前缀、结果。
- `refs/pi/packages/coding-agent/src/core/agent-session.ts:883-895, 3345-3375` — 阈值触发与 overflow 触发。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/compaction.rs:2-33` — `CompactionPolicy` 默认值。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/session/compaction.rs:58-92, 179-301` — 预计算、指纹、`PrefireOutcome`。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/session/compaction.rs:406-434, 991-1006, 1086-1091, 1196-1262` — 输入阶梯与预算。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/session/compaction.rs:460-478, 2095-2112, 2453-2490` — 抑制原因、阈值判定、checkpoint 落盘。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/session/two_pass.rs:7-13` — 两遍分割。
- `refs/grok-build/crates/codegen/xai-compaction-transcript/src/lib.rs:18-49, 442-511` — 分段落盘与 5 MB 截断。
- `refs/claude-code-analysis/src/services/compact/autoCompact.ts:30, 62, 70, 262, 343` — 预算、缓冲、熔断。
- `refs/claude-code-analysis/src/services/compact/compact.ts:145, 211, 227, 243-291, 533-567` — 剔除附件、PTL 截断、压缩后重注。
- 本地先验（非 refs）：`~/Code/pi-go/docs/04-context-and-lifecycle-design.md` §2.1.2–§2.1.8（阈值参数、L0–L3、预计算、6 级阶梯、`first_kept` 边界）；`~/Code/pi-go/docs/16-sota-acceptance.md` AC-A1–A8（`first_kept` 裁剪边界、前缀稳定、预计算缓存）。
- `[unverified]` grok `memory_flush_enabled` 的实际执行路径（只读到字段定义 `compaction.rs:10-13`，未追到 flush 调用）。
- `[unverified]` Claude Code 压缩摘要的完整 prompt 文本（未在分析镜像中定位到模板文件）。

## 10. 风险与回滚

- **摘要模型不可用/昂贵**：`compact_model` 可指定更便宜模型；L1 prune 是默认先手（不花 token）；`precompute=false` 关闭后台开销。
- **重复压缩死循环**：`tail_keep ≤ 0.5×compact_at` 强制，property test 守护；熔断 3 次后本会话退回 prune-only。
- **切点在回合中**：退回“仅摘要到切点之前”的 `CutPointInvalid` → 走 L1；不强制切 turn prefix。
- **状态污染**：所有压缩都是追加事件，不删除原始消息；rewind 到压缩前即恢复原视图。
- **回滚**：`disable=["context.compact"]` 时 engine 在超窗时只返回 `WF4203` 并停止（不静默截断）；已写 spill 文件保留。
- **后续**：0404 跨会话 continuation 会消费 L3 handoff 并做 resume 打分；分段落盘（grok 的 `compaction/segment_NNN.md`）留作可选导出，不在 M2 阻塞项。

## 12. Dogfooding 修正（触发阈值用投影占用）

compactor 只用 `Estimator{}` 数**消息**，不含 system prompt 与工具 schema（真实请求里约 4.3k tokens）。在小窗口配置下 provider 报 5685 tokens，触发判定只看到 367，compaction 永远不触发。现在 `Compactor.SetProjection` 优先使用 `TokenMeter.Projected` 的总占用（含 anchor），逐消息估算仍用于规划。`TestTriggerUsesProjectedOccupancy` 固定行为；真实模型下 3000 token 窗口的第二轮产生了 compaction 条目，输入从 6508 降到 5297。

## 13. 对比补强（2026-12-24）：压缩后重新注入在飞状态

对照 grok-build 的 `xai-grok-compaction/src/reminder.rs`：压缩后必须把“仍在进行的工作”重新告诉模型——运行中的后台任务、TODO 列表、运行中的 subagent，否则模型会重复派发或永不轮询。

新增 `wfcore.RuntimeState`（`Jobs`/`Todos`/`Subagents`）与 `Compactor.SetRuntimeState`；`BuildRuntimeState` 只在非空时渲染 `background_jobs_running` / `subagents_running` / `todos_open` 三个段落。`wf run` 从实时服务接线：`wfshell.Service.Jobs()`（`JobInfo` 新增 `Command` 字段，提醒里写明跑的是什么而不只是 id）、`wfplan.TodoService.Items()`、`wfsubagent.Runtime.List()`。

测试：`TestRuntimeStateIncludesLiveWork`、`TestRuntimeStateOmitsEmptySections`、`TestCompactorImplementsRuntimeStateSeam`。
