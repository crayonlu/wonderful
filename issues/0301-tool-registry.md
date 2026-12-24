# 0301 — tool.registry: 工具注册表与执行管线

| 字段 | 值 |
|---|---|
| ID | 0301 |
| 插件 id | `tool.registry` |
| 插件类型 (PluginKind) | `Tool`（注册表插件，聚合 `Tool` trait 实现） |
| 里程碑 | M3 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0102, #0104 |
| blocks | #0302, #0303, #0304, #0305, #0306, #0307, #0308 |
| labels | `area:tools`, `type:plugin`, `D2.5`, `D3.5` |

## 1. 背景与目标

工具调用是 harness 的事故高发区：模型给出拼错的工具名或半截 JSON 参数、多个工具并行完成顺序与调用顺序不同、某个工具 panic 后留下孤儿 `tool_call`、长输出绕过 shaping 冲爆上下文、secret 从某个工具的错误串里漏回模型。本 issue 定义 `tool.registry`：一次调用从 schema 校验、参数修复、并行分派、按调用序重排，到执行前权限检查、执行后统一 shaping/redaction/telemetry 的完整管线；并提供 `interface Tool` 的一致性测试套件。对应 `docs/006-sota-scorecard.md` 的 D2.5 与 D3.5，以及 `docs/002-architecture.md` 的危险对配对不变量。

## 2. 参考实现剖析

- **deepseek-harness**：`ctx.tools.execute()` 拥有原始批次解析、调度、取消与 Session 的 call/result 日志；根注册表只决定一次调用能运行哪些条目，见 `refs/deepseek-harness/docs/tool-execution-pipeline.md:6`。管线顺序是 `tools/pre-execute` → 单调 guard → `ctx.approval` → `tools/execute` → `tools/post-execute` → `finalizeContent` → `tools/result`，三段 waterfall 都可变换调用，见 `refs/deepseek-harness/docs/tool-execution-pipeline.md:11`、`refs/deepseek-harness/docs/tool-execution-pipeline.md:22`、`refs/deepseek-harness/docs/tool-execution-pipeline.md:24`。拒绝时跳过工具主体但仍有单一模型可见结果，见 `refs/deepseek-harness/docs/tool-execution-pipeline.md:13`、`refs/deepseek-harness/docs/tool-execution-pipeline.md:27`；最终结果是"冻结的权威结果"，见 `refs/deepseek-harness/docs/tool-execution-pipeline.md:25`、`refs/deepseek-harness/docs/tool-execution-pipeline.md:65`。工具 schema 由生成器启动每个插件读取 `ctx.tools.getAll()` 得到，因为 schema 可能依赖运行时枚举与配置，且有完整性守卫防止新工具漏文档，见 `refs/deepseek-harness/docs/tool-catalog.md:4`、`refs/deepseek-harness/docs/tool-catalog.md:8`、`refs/deepseek-harness/docs/tool-catalog.md:10`。PTC 子调用在提交顺序内进入共享守卫管线，并发安全主体可重叠，见 `refs/deepseek-harness/docs/tool-catalog.md:25`；读前写策略是 `fs/*` 事件门而非 schema 变更，见 `refs/deepseek-harness/docs/tool-catalog.md:35`；结果超限可落盘 spill，见 `refs/deepseek-harness/docs/tool-catalog.md:38`。`knownNames` 用于区分"配置名拼错"与"已知但被隐藏"，见 `refs/deepseek-harness/docs/subsystems/system-prompt.md:32`、`refs/deepseek-harness/docs/subsystems/system-prompt.md:41`。
- **claude-code-analysis**：`Tool` 是运行时协议对象，除 `call()` 外还声明 `inputSchema`、`outputSchema`、并发/只读/破坏性标记、权限检查与语义校验，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:75`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:99`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:107`。`buildTool()` 默认值 fail-closed：并发默认不安全、默认非只读、默认非破坏性，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:109`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:120`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:112`。工具池合并时内建工具优先于 MCP 同名工具，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:201`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:208`。`partitionToolCalls()` 按 `isConcurrencySafe()` 分批：连续安全调用并发，不安全调用单独串行，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:217`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:240`；并发批次的 `contextModifier` 延后到批次收口后应用以避免竞态，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:259`。StreamingToolExecutor 用 `queued → executing → completed → yielded` 状态机边收边跑，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:270`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:271`。执行主干先 `inputSchema.safeParse`，失败把错误交回模型纠正，再做 `validateInput()` 语义校验，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:287`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:289`。具体工具还能给出 `did you mean ...?` 建议，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:358`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:360`。
- **pi**：无额外直接引用；其 spill/recall 与缩放降级由 #0308 / #0207 承接，本 issue 只定义统一出口的调用顺序。
- **grok-build / wonderful 内部**：`docs/003-plugin-abi.md:82` 到 `docs/003-plugin-abi.md:89` 要求每个 capability interface 随附泛型一致性套件，`Tool` 的一致性覆盖 schema 合法性、并发安全标记、输出 shaping 与 redaction。

小结：dsh 的管线顺序与"冻结结果"、cca 的 fail-closed 默认与分批调度、pi 的降级策略都值得复用；但它们都没有把"结果按调用序重排"和"错误也必须有 ToolResult"提升为跨实现的 conformance AC。wonderful 用 interface + 泛型测试把这两条做成硬契约。

## 3. wonderful 的 SOTA 设计

- `interface Tool` 声明 `Schema()`（JSON Schema draft 2020-12）、`Invoke()`、`ParallelSafety(args)`、`RequiresCapability()`、`IsReadOnly()`。注册表插件在启动时校验所有启用工具的 schema 与 capability 声明；未声明的能力在 `CapabilityHandle` 边界拿不到。
- 执行管线固定为：`parse_batch → schema_validate → repair(#0103) → resolve_name(含 typo 建议) → partition → pre_execute(approval/sandbox) → invoke → post_execute(shaping/redaction/telemetry) → emit_result`。任一阶段失败都产生一个 `ToolResult{IsError: true}`，绝不留下孤儿调用。
- 参数修复只调用 #0103 的共享函数，并记录 `RepairApplied{Tool, BeforeDigest, AfterDigest}`；修复后仍需通过同一 schema 校验，禁止隐式改值。
- 并行分派以调用序号为键：连续 `ParallelSafe` 调用进 goroutine 批次（`sync.WaitGroup`），`Sequential` 独占一批；所有结果写入 `[]*ToolResult[call_index]`，收口后按 0..n 顺序投影。取消只终止进行中的批次，已完成的调用仍落结果。
- 执行前检查 #0501 approval 与 #0502 sandbox；拒绝返回 `WF6001` 对应的结构化 ToolResult，不跳过记录。执行后统一出口做 spill/head-tail shaping（#0308）、单点 redaction（#0504）与 telemetry span；panic 经 `recover` 捕获为 `WF3004`。
- 错误码：`WF3001` schema 非法、`WF3002` 未知工具（附 typo 建议）、`WF3003` 并发标记不一致、`WF3004` 工具 panic、`WF6001` 审批拒绝、`WF3005` 出口 shaping 失败。
- **更强点**：cca 的并发安全默认是约定，dsh 的管线可被各插件改写；wonderful 的结果顺序、配对与出口顺序是 `interface Tool` 一致性套件的必测项，任何实现都不可绕过。

## 4. 接口与契约

```go
// wf-core/tool (sketch)
type ParallelSafety int

const (
	ParallelSafe ParallelSafety = iota
	ParallelUnsafe
)

// Tool implementations must be goroutine-safe.
type Tool interface {
	Plugin // embedded capability interface
	Schema() JsonSchema                                 // WF3001
	ParallelSafety(args json.RawMessage) ParallelSafety // WF3003
	RequiresCapability() CapabilityMask
	IsReadOnly() bool
	Invoke(ctx context.Context, args json.RawMessage, cx *ToolCtx) (ToolOutput, error)
}

type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Args  json.RawMessage `json:"args"`
	Index int             `json:"index"`
}

type ToolResult struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Output  json.RawMessage `json:"output"`
	IsError bool            `json:"is_error"`
}

// ToolRegistry implementations must be goroutine-safe.
type ToolRegistry interface {
	ExecuteBatch(ctx context.Context, calls []ToolCall) ([]ToolResult, error) // call-index ordered
	KnownNames() []string                                                     // WF3002 suggestions
}
```

```toml
[plugins.tool.registry]
enable = true
schema_draft = "2020-12"
max_parallel_calls = 8
repair_plugin = "provider.goai"   # #0103
shape_plugin = "tool.output"             # #0308
redact_plugin = "redact.default"         # #0504
approval_plugin = "approval.ask"          # #0501
```

不变量：一次批次中每个 `ToolCall(id)` 恰好对应一个 `ToolResult(id)`（错误亦然）；`ExecuteBatch()` 返回切片的索引等于 `call.index`；拒绝/取消后配对仍成立；输出在出口之后才允许进入 `AgentEvent` 的 `ToolFinished` 事件。

## 5. 验证方法

L2 泛型一致性套件对**每个** `Tool` 实现跑同一组断言：schema 合法、并发标记与实际副作用一致、输出经 shaping、secret 不泄漏。L3 fake provider 脚本发出混合批次（安全/不安全/未知工具/畸形参数），断言请求与结果的顺序、配对、typo 建议与 repair 事件。L4 用真实 `wf` 二进制 + `stream-json` 断言事件顺序与退出码。L6 注入工具 panic、审批拒绝、超时、磁盘满，断言仍产出结构化结果。L7 对随机批次生成断言无孤儿、顺序不变量。L8 测并行分派吞吐与 p95。

## 6. 测试方案

- L1：`test_tool_schema_json_schema_valid`、`test_unknown_tool_typo_suggestion`、`test_args_repair_hook_wired`。
- L2：`tool_conformance_suite_trait_tool`、`test_parallel_safety_flag_conformance`、`test_tool_output_shaping_and_redaction`。
- L3：`test_fake_provider_tool_batch_roundtrip`、`test_results_reordered_to_call_index`、`test_denied_call_still_yields_tool_result`。
- L4：`test_binary_stream_json_tool_pairing`。
- L5：`test_golden_tool_result_bytes`。
- L6：`test_tool_panic_yields_error_result`、`test_approval_denial_wf6001`、`test_tool_timeout_cancels_batch`。
- L7：`proptest_no_orphan_tool_calls`、`proptest_result_order_equals_call_order`。
- L8：`bench_parallel_tool_dispatch`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-301-01 | 所有启用工具的 schema 通过 draft 2020-12 校验，非法返回 `WF3001` | `TestToolSchemaJsonSchemaValid` | ✅ |
| AC-301-02 | 混合批次中连续安全工具并发执行，结果按下标 0..n 返回 | `TestResultsReorderedToCallIndex` | ✅ |
| AC-301-03 | 并发安全标记与实际副作用一致性通过泛型套件 | `TestParallelSafetyFlagConformance` | ✅ |
| AC-301-04 | 畸形参数调用 #0103 修复函数并记录事件，修复后仍过 schema | `TestArgsRepairHookWired` | ✅ |
| AC-301-05 | 审批拒绝/工具 panic/超时均产出带 id 的 `ToolResult{IsError: true}`，无孤儿 | `TestDeniedCallStillYieldsResult`、`TestToolPanicYieldsErrorResult` | ✅ |
| AC-301-06 | 出口统一执行 shaping + redaction + telemetry，顺序不可被插件改写 | `TestShapingAndRedaction`、`TestRegistryShapeAfterRedaction`（`tests/wfoutput`） | ✅ |
| AC-301-07 | 未知工具返回 `WF3002` 并给出 typo 建议（与 knownNames 区分） | `TestUnknownToolTypoSuggestion` | ✅ |
| AC-301-08 | 随机批次下配对与顺序不变量为零违例 | `TestProptestNoOrphanToolCalls` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D2.5 并行与顺序 | cca 按安全标记分批但结果顺序靠运行时约定（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:217`）；dsh 允许 waterfall 变换调用（`refs/deepseek-harness/docs/tool-execution-pipeline.md:11`） | 结果按 call index 重排是返回类型层面的 AC |
| D3.5 schema 与一致性 | cca 的 fail-closed 默认写在 `buildTool()`（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:109`）；dsh 的生成目录只覆盖已发布工具（`refs/deepseek-harness/docs/tool-catalog.md:8`） | 每个 `Tool` 实现必须通过同一泛型 conformance 套件 |

把"并行快"和"顺序确定"同时做成可测性质，是 D2.5/D3.5 同时为绿的关键。

## 9. 溯源

- `refs/deepseek-harness/docs/tool-execution-pipeline.md:6` — execute 拥有批次、调度、取消与日志。
- `refs/deepseek-harness/docs/tool-execution-pipeline.md:11` — waterfall 顺序。
- `refs/deepseek-harness/docs/tool-execution-pipeline.md:65` — 冻结的最终结果。
- `refs/deepseek-harness/docs/tool-catalog.md:4` — 模型可见 schema 由启动插件生成。
- `refs/deepseek-harness/docs/tool-catalog.md:25` — 提交顺序内的并发子调用。
- `refs/deepseek-harness/docs/subsystems/system-prompt.md:32` — knownNames 区分 typo 与隐藏。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:75` — Tool 协议对象。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:109` — fail-closed 默认值。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:217` — 按并发安全性分批。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:287` — schema 校验与错误回灌。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:358` — did-you-mean 建议。
- `docs/003-plugin-abi.md:82` — interface 随附 conformance 套件（本仓库内部规范）。

## 10. 风险与回滚

统一出口会给简单工具增加固定开销；用 `bench_parallel_tool_dispatch` 守住 p95，并允许只读工具声明 `ParallelSafe` 提高并发。typo 建议若过宽会误导模型：只用编辑距离阈值 + `knownNames`，不猜未知域。回滚：禁用 `tool.registry` 会使依赖它的 #0302–#0308 全部显式不可用（启动报错，不静默 fallback）；也可仅关闭并行（将 `max_parallel_calls = 1`）保留串行管线。后续项：StreamingToolExecutor 风格的边收边跑可作为独立优化 issue，但必须复用同一出口与顺序不变量。

## 11. 对比补强（2026-12-25）：进度帧、follow-ups、reminders

对照 grok-build 的 `xai-tool-protocol/src/frames.rs:116`（`tool_call_progress` 帧 + `follow_ups`/`reminders`）：我们的长任务在执行期间对前端完全不可见，工具也无法给下一次请求排队一条消息。

- **进度帧**：`wfcore.ToolProgress` + `ProgressSink`，工具通过 `wfcore.ReportToolProgress(ctx, kind, payload)` 发帧；`WithToolProgress` 是纯 ctx seam，没有监听者时是 no-op。registry 通过 `ProgressRegistry`（可选接口，`ExecuteBatchWithProgress`）驱动，引擎转成 `ToolProgressed` 事件（`wf.event.v1` 的 `tool_progress`）。进度**不进模型上下文**，只有最终结果进。
- **follow-ups**：`wfcore.ToolResult.FollowUps` 在工具结果之后、下一次请求之前插入；由 `wfcore.FollowUpLogger` 与结果写进同一个 durable entry，保证 replay == sent。
- **reminders**：`ToolResult.Reminders` 以 `[reminder] ...` 追加到模型可见内容。
- **首个真实发射者**：`run_shell` 从 collector 流式发出 `output_chunk`（250 ms / 2 KB 尾部节流）。

测试：`TestToolProgressReachesSinkNotContext`、`TestToolFollowUpsRideAfterResult`、`TestToolReminderAppendedToContent`、`TestFollowUpsPersistWithResults`、`TestRunShellEmitsProgressFrames`、`TestRunShellWithoutSinkStillRuns`。
