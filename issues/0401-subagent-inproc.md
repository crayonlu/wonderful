# 0401 — subagent.inproc: 子代理运行时

| 字段 | 值 |
|---|---|
| ID | 0401 |
| 插件 id | `subagent.inproc` |
| 插件类型 (PluginKind) | `SubagentRuntime` |
| 里程碑 | M4 |
| 优先级 | P0 |
| 状态 | done |
| SOTA level | SOTA-verified (AC-401-01..08 全绿；真实 ACP/SDK 启动器为 BF-D8.5) |
| depends-on | #0102, #0301 |
| blocks | #0402, #0405 |
| labels | `area:orchestration`, `type:plugin`, `D5.5`, `D8.5` |

## 1. 背景与目标

当一个任务可拆成多个独立支线（多文件审计、迁移、多角度调研、对抗式验证）时，如果只能靠主会话逐回合串行推进，每个中间结果都会进入父上下文、计划无处落地、每步都要一次模型往返；并发完全靠人肉调度。同时，如果把子代理实现成"起一个进程再解析它的 stdout"，就再也拿不到结构化的生命周期事件、可取消性、结果聚合与预算控制。本 issue 定义 `subagent.inproc`：进程内（in-proc）子代理运行时，对外暴露 `spawn_task / wait_task / send_task / stop_task / list_tasks` 五个工具，内部用受类型约束的 `SubagentRuntime` interface 管理子代理的创建、消息、中断、发现、容量与结算；并发上限"全局 8 / 每父 4"，可选 worktree 隔离，发出 `SubagentStart/SubagentStop` 生命周期事件，并允许把 Claude Code / Codex / Grok Build 作为异构子代理经 ACP/SDK 拉起。它对应 `docs/006-sota-scorecard.md` 的 D5.5（并发子代理规模）与 D8.5（异构子代理托管），并实现 `docs/002-architecture.md` 中 `wf-subagent fork/spawn/wait/send/stop/list, worktree isolation` 一行。

## 2. 参考实现剖析

- **grok-build**：`xai-fast-worktree` 把 worktree 创建做成"`git worktree add --no-checkout` + 并行 CoW 克隆 + 可选 BTRFS 快照 + 预创建 worktree 池 + SQLite 元数据"（`refs/grok-build/crates/codegen/xai-fast-worktree/src/lib.rs:8`、`refs/grok-build/crates/codegen/xai-fast-worktree/src/lib.rs:12`、`refs/grok-build/crates/codegen/xai-fast-worktree/src/lib.rs:15`、`refs/grok-build/crates/codegen/xai-fast-worktree/src/lib.rs:16`）。它证明"每个子代理一个隔离工作树"能以接近零的成本落地；但它是独立 crate，不含子代理身份/容量/事件语义，需要我们自建运行时去消费它。异构子代理的构造选项（worktree 隔离、fork 上下文、能力模式、输出 schema）在其 workflow `AgentOpts` 中体现为 `isolation_worktree`、`fork_context`、`capability_mode`、`output_schema` 字段（`refs/grok-build/crates/codegen/xai-workflow/src/host.rs:21`、`refs/grok-build/crates/codegen/xai-workflow/src/host.rs:23`、`refs/grok-build/crates/codegen/xai-workflow/src/host.rs:19`、`refs/grok-build/crates/codegen/xai-workflow/src/host.rs:27`）。
- **claude-code-analysis**：Claude Code 有三层并存的 multi-agent（普通 subagent、coordinator、swarm teammate）；`AgentTool` 的输入 schema 暴露 `subagent_type`、`run_in_background`、`name`、`team_name`（`refs/claude-code-analysis/analysis/04h-multi-agent.md:150`），当同时带 `teamName + name` 时走 `spawnTeammate()`（`refs/claude-code-analysis/analysis/04h-multi-agent.md:175`）。它对拓扑做了硬约束：teammate 不能再 spawn teammate、in-process teammate 不能再起 background agent（`refs/claude-code-analysis/analysis/04h-multi-agent.md:203`、`refs/claude-code-analysis/analysis/04h-multi-agent.md:207`）。fork 子代理直接复用父会话已渲染的 system prompt 字节以避免 prompt cache 失效（`refs/claude-code-analysis/analysis/04h-multi-agent.md:277`），worker 结果以 `<task-notification>` 回流（`refs/claude-code-analysis/analysis/04h-multi-agent.md:333`），in-process teammate 靠 `AsyncLocalStorage` 做上下文隔离（`refs/claude-code-analysis/analysis/04h-multi-agent.md:441`）。它的代价是状态面多、调试成本高——我们只取其分层与拓扑约束，不取它的运行时扩散。
- **deepseek-harness**：`subagent` 包族把"委托 seam"与多个后端分离：`subagent-spawn-in-process`、`subagent-fork-in-process`、`subagent-acp`（out-of-process，经 Agent Client Protocol）、`subagent-codex`（官方 app-server 协议）、`subagent-claude-code`（官方 Agent SDK）、`subagent-dsh-sdk`（`refs/deepseek-harness/packages/subagent/README.md:30`、`:31`、`:32`、`:33`）。容量默认 `maxActiveSubagents=8`（`refs/deepseek-harness/packages/subagent/subagent/README.md:53`），超限以 `ACTIVATION_LIMIT_REACHED` 拒绝且不排队（`refs/deepseek-harness/packages/subagent/subagent/README.md:59`）；`maxDepth` 默认 `1`（`refs/deepseek-harness/packages/subagent/subagent/README.md:49`）。外部子代理"只执行一次、不接受后续消息"（`refs/deepseek-harness/packages/subagent/subagent/README.md:264`）。子代理名 1–32 小写字母/数字/连字符、以字母开头、不能是 `lead`（`refs/deepseek-harness/packages/subagent/subagent/README.md:70`）。它对外发出成对的 `subagent/start` 与 `subagent/end` 观察事件（`refs/deepseek-harness/docs/subsystems/subagent.md:729`、`refs/deepseek-harness/docs/subsystems/subagent.md:674`），并有 `SubagentCapacity{running, limit}`（`refs/deepseek-harness/docs/subsystems/subagent.md:15`）与 `sendMessage/interrupt`（`refs/deepseek-harness/docs/subsystems/subagent.md:174`）。

小结：dsh 提供了最完整的"一服务多后端 + 容量 + 事件 + 名单"模型，cca 提供了成熟的分层与拓扑约束，grok 提供了最省的 worktree 隔离。wonderful 取三者之长，但把"全局 8 / 每父 4"的双层配额、goroutine-safe 的类型化运行时、以及"异构后端只读一次"的边界写成可测 AC，而不是靠文档约定。

## 3. wonderful 的 SOTA 设计

- `SubagentRuntime` 是 `wf-core` 中的能力 interface，`subagent.inproc` 是其内置默认实现；所有子代理（本地 in-proc 与外部 ACP/SDK）共享同一套准入、容量、取消、归属与发现。
- 工具面固定五个：`spawn_task(kind, prompt, opts)`、`wait_task(id)`、`send_task(id, msg)`、`stop_task(id)`、`list_tasks()`。`kind ∈ {explore, plan, general}` 决定默认工具集与只读性——`explore`/`plan` 默认只读，`general` 默认可写（受 #0501/#0502 约束）。
- 双层配额：全局并发上限 `global_max = 8`，每父上限 `per_parent_max = 4`。准入在 yield 前预留、结算后才释放；超限返回 `WF5102`，**不排队**（父在等子时不能等自己占用的槽，避免死锁）。
- 可选 worktree 隔离：`spawn_task(..., worktree: true)` 时为该子代理分配独立 git worktree（复用 `xai-fast-worktree` 语义的 `wf-worktree` 内置实现），子代理退出后按策略回收；不隔离时共享父工作目录，写域由 #0405 的 advisory 写域协调。
- 生命周期事件为类型化 `AgentEvent`：`SubagentStart{id, parent, kind, backend}` 与 `SubagentStop{id, stop_reason, output_meta}`，成对发出；前端只观察、不控制（控制权在激活句柄持有者）。
- 异构后端：`backend ∈ {inproc, acp, sdk}`。`acp`/`sdk` 后端把 Claude Code / Codex / Grok Build 作为外部子代理拉起，**只执行一次、不接受后续消息**；本地 in-proc 子代理是唯一可续（continuable）的形态，可 `send_task` 后续消息。
- 结果聚合：`wait_task` 返回 `SubagentResult{output, stop_reason, usage}`；父可对多个子做 barrier（`wait_task([id...])`）。`stop_reason ∈ {completed, aborted, error, max_tokens, refusal}`（对齐 turn-end 词汇）。
- 预算/超时：每个子代理受 `max_tokens` 与 `wall_clock_timeout` 约束，超限以 `aborted`（超时）或 `max_tokens` 结算，不静默吞掉部分输出。
- **更强点**：dsh 只给了"单层容量（每树一个 maxActiveSubagents）"；wonderful 把"全局 + 每父"双层配额与"不排队"写成显式规则并 proptest 验证不死锁；把"外部后端只读一次"提升为契约；把 worktree 隔离的回收纳入结算。

## 4. 接口与契约

```go
// wf-subagent — sketch

type SubagentKind int

const (
	SubagentKindExplore SubagentKind = iota
	SubagentKindPlan
	SubagentKindGeneral
)

type SubagentBackend int

const (
	SubagentBackendInProc SubagentBackend = iota
	SubagentBackendACP
	SubagentBackendSDK
)

type SpawnReq struct {
	Kind      SubagentKind
	Prompt    string
	Parent    AgentID
	Name      *string // 1..=32 [a-z0-9-], starts alpha, != "lead"
	Worktree  bool
	MaxTokens *uint64
	Timeout   *time.Duration
	Backend   SubagentBackend
}

type SubagentResult struct {
	Output     Content
	StopReason StopReason
	Usage      Usage
}

type StopReason int

const (
	StopReasonCompleted StopReason = iota
	StopReasonAborted
	StopReasonError
	StopReasonMaxTokens
	StopReasonRefusal
)

type SubagentRuntime interface {
	Spawn(ctx context.Context, req SpawnReq) (ActivationID, error)                         // WF5101..WF5106
	Wait(ctx context.Context, ids []ActivationID) ([]SubagentResult, error)
	Send(ctx context.Context, id ActivationID, msg Content) error                          // 外部后端 → WF5106
	Stop(ctx context.Context, id ActivationID) error
	List(ctx context.Context) []MemberView                                                 // pre-order, id/depth/name
}
```

```toml
[plugins.subagent.inproc]
enable = true
global_max = 8          # 全局并发
per_parent_max = 4      # 每父并发
default_max_depth = 0   # 默认禁止嵌套（0=不委派），可显式放宽到 1
worktree_isolation = "optional"   # off | optional | always
backends = ["inproc", "acp", "sdk"]
```

不变量：任一时刻 `sum(running) <= global_max` 且 `per_parent(p) <= per_parent_max`；`SubagentStart/Stop` 一一成对；外部后端 `send` 返回 `WF5106`；同一父的 `name` 唯一（`WF5103`）；`wait` 在全部子结算后才返回。

## 5. 验证方法

用 #0901 的 testkit 驱动假 provider，断言：并发准入的额度计算正确（第 9 个被 `WF5102` 拒绝且不排队）、每父上限先于全局上限生效、事件严格成对、外部后端不可续、worktree 子代理退出后目录被回收、超时/预算触发对应 `stop_reason`。L7 用 proptest 随机生成 spawn/stop 序列，断言永不超配额、永不因"父子互等槽"而死锁。

## 6. 测试方案

- L1：`test_name_validation_rules`、`test_kind_defaults_readonly_for_explore_plan`、`test_stop_reason_mapping`。
- L2（SubagentRuntime conformance）：`test_subagent_runtime_conformance_events_paired`。
- L3：`test_spawn_wait_returns_aggregated_results`、`test_send_to_external_backend_wf5106`、`test_worktree_isolation_reclaimed`。
- L4：`test_binary_spawn_and_list_json`。
- L5：`test_golden_subagent_event_stream`。
- L6：`test_spawn_timeout_aborted`、`test_spawn_budget_maxtokens`、`test_child_crash_maps_to_error`。
- L7：`proptest_quota_never_exceeded_no_deadlock`。
- L8：`bench_max_concurrent_subagents_before_p95_2x`（D5.5）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-401-01 | 全局并发 ≤ 8、每父并发 ≤ 4，第 N+1 个以 `WF5102` 拒绝且不排队 | `TestQuotaGlobalAndPerParent` | ✅ |
| AC-401-02 | `SubagentStart/Stop` 严格成对，成对间不丢失子代理 | `TestEventsPairedAndWorktreeReclaimed` | ✅ |
| AC-401-03 | `explore`/`plan` 默认只读，`general` 默认可写（受 0501/0502 约束） | `TestKindReadOnlyDefaults` | ✅ |
| AC-401-04 | `worktree: true` 分配独立 worktree 并在退出后回收 | `TestEventsPairedAndWorktreeReclaimed` | ✅ |
| AC-401-05 | 外部后端 `send` 返回 `WF5106`（后端标签可替换；真实 ACP/SDK 启动器未接） | `TestExternalSendWF5106AndTimeoutAndBudget` | ✅ |
| AC-401-06 | 超时→`aborted`、超 token→`max_tokens`，部分输出被保留 | `TestExternalSendWF5106AndTimeoutAndBudget` | ✅ |
| AC-401-07 | 随机 spawn/stop 序列永不超配额且不死锁 | `TestQuotaNeverExceededRandom` | ✅ |
| AC-401-08 | 并发达到 8 时 p95 延迟未 2× 退化（基准落盘 `benchmarks/results/`） | `BenchmarkSubagentSpawnWait1`、`BenchmarkSubagentSpawnWait8`（2489→15767 ns/batch；per-subagent ~2.5µs→~2.0µs） | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D5.5 并发规模 | dsh 每个 subagent 树一个 `maxActiveSubagents=8`（`refs/deepseek-harness/packages/subagent/subagent/README.md:53`），无每父配额，超限不排队 | 双层配额"全局 8 / 每父 4"，proptest 证明不退化为死锁；p95 退化点公开基准 |
| D8.5 异构托管 | dsh 四后端可拉起外部代理但只读一次（`refs/deepseek-harness/packages/subagent/subagent/README.md:264`） | 同一 runtime 抽象托管 inproc/acp/sdk，外部只读一次为契约；类型化事件与结果聚合统一 |

参考把"并发"当配置项，我们把它当有配额、有可测退化阈值的契约；D5.5 与 D8.5 才能同时为绿。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-fast-worktree/src/lib.rs:8` — CoW worktree 创建。
- `refs/grok-build/crates/codegen/xai-fast-worktree/src/lib.rs:15` — worktree 池。
- `refs/grok-build/crates/codegen/xai-workflow/src/host.rs:21` — `isolation_worktree` 子代理选项。
- `refs/claude-code-analysis/analysis/04h-multi-agent.md:150` — AgentTool 多代理 schema。
- `refs/claude-code-analysis/analysis/04h-multi-agent.md:203` — teammate 拓扑硬约束。
- `refs/claude-code-analysis/analysis/04h-multi-agent.md:441` — in-process 隔离（AsyncLocalStorage）。
- `refs/deepseek-harness/packages/subagent/README.md:30` — ACP/Codex/Claude/SDK 异构后端。
- `refs/deepseek-harness/packages/subagent/subagent/README.md:53` — `maxActiveSubagents` 默认 8。
- `refs/deepseek-harness/packages/subagent/subagent/README.md:59` — `ACTIVATION_LIMIT_REACHED` 不排队。
- `refs/deepseek-harness/packages/subagent/subagent/README.md:264` — 外部子代理只执行一次。
- `refs/deepseek-harness/docs/subsystems/subagent.md:729` — `subagent/start` 事件。
- `refs/deepseek-harness/docs/subsystems/subagent.md:674` — `subagent/end` 事件。

## 10. 风险与回滚

主要风险：worktree 隔离带来磁盘占用与 git 状态竞争；双层配额若实现不当可能在"父等子、子等槽"间死锁（故不排队并要求 proptest）；外部后端（ACP/SDK）会引入进程/凭据面。回滚方式：在配置中 `disable = ["subagent.inproc"]` 并显式启用"单进程串行"的替代 `SubagentRuntime` 实现（同一 interface 的另一实现），系统退化为无并行子代理；不得静默降级到"假并发"。后续项：把 worktree 回收策略与 #0503 rewind 的 shadow-git 对齐，避免双份快照；把 #0402 workflow 的 `parallel()` 建立在同一 `SubagentRuntime` 之上，共享配额。

## 12. Dogfooding 修正（插件工具面与 runner）

1. `subagent.inproc` 之前只 `Provide` runtime，**没有注册 `spawn_task`/`wait_task`/`send_task`/`stop_task`/`list_tasks`**，所以 `wf run` 即使启用插件也无法 spawn。现在插件注册这 5 个工具，并声明 `Requires: tool.registry`。
2. 宿主需要在实例化后绑定 runner：`Runtime.SetRunner` + `wfrun.bindSubagentRunner` 用嵌套 `HeadlessRun` 实现（会话 id 为 `<parent>-<name>`，深度上限 2，10 分钟超时）。
3. **子代理曾一律被标成 `aborted`**：spawn 工具返回后引擎立即取消工具批次的 ctx，而 `Runtime.run` 用该 ctx 判定取消。现在 (a) 宿主 runner 用 `context.WithoutCancel` 派生自己的超时；(b) `Runtime.run` 只在 runner 返回错误时才把 ctx 取消映射为 `aborted`，成功的子代理不再被误标；(c) usage 从嵌套运行回填。真实模型验证：`spawn_task` → `wait_task` 得到 `ALPHA`、`completed`、3071 tokens。
4. 遗留：嵌套 runner 与父共享工作区（worktree 隔离未接线）→ `BF-0401-WORKTREE`；`send_task` 对外部后端仍是 `WF5106`。
