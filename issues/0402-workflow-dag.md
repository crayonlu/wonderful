# 0402 — workflow.dag: 工作流引擎（受限 AST 的 DAG 扇出 + verifier）

| 字段 | 值 |
|---|---|
| ID | 0402 |
| 插件 id | `workflow.dag` |
| 插件类型 (PluginKind) | `WorkflowEngine` |
| 里程碑 | M4 |
| 优先级 | P1 |
| 状态 | done (2026-12-21) |
| depends-on | #0401 |
| blocks | — |
| labels | `area:orchestration`, `type:plugin`, `D2`, `D8` |

## 1. 背景与目标

扇出式任务（一次审计多个文件、并行调研多个子问题、对结论做对抗式验证）如果交给主会话逐回合编排，中间结果全部压进父上下文、计划不落盘、每步一次模型往返。业界做法是让模型写一段"编排脚本"由运行时执行——但这引入了运行时解释器的全部风险：脚本可以读时钟/随机数（破坏 resume 确定性）、可以写文件（绕过沙箱）、可以在宿主上 eval 元数据。本 issue 定义 `workflow.dag`：一个**受限 AST 的 DAG**，静态节点图（依赖 + 拓扑分层）、同层并行、只读 verifier 节点（强制 read-only，解析 verdict，无 verdict fail-closed）、状态 JSON 原子落盘 + 图哈希、resume 跳过已完成节点并拒绝被改过的图。它**不是** eval：脚本是受限 AST，不能触达插件 API 之外。这对应 `docs/001-design-philosophy.md` 中"workflow DSL 编译为受限 AST，不能 eval"和 `docs/002-architecture.md` 的 `wf-workflow DAG fan-out + verifier over a restricted AST`，是 D2（确定性）与 D8（互操作/可复现）的落点。

## 2. 参考实现剖析

- **grok-build**：workflow 引擎用 **Rhai 脚本**（`rhai 1.25`，`refs/grok-build/Cargo.toml:250`）。它显式关掉 `eval`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:127`）、限制 `max_operations`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:120`），并把 `timestamp()`/`sleep()`/`exit()` 设为不可用以保证确定性（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:128`）。脚本可调用宿主函数 `agent(prompt[,opts])`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:492`）、`parallel(items)`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:512`）、`complete(value)`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:739`）、`pause(kind,msg)`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:747`）、`budget()`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:776`）。`pause` 的 `PauseKind` 含 `User/BackOff/NoProgress/Verification/Infra`（`refs/grok-build/crates/codegen/xai-workflow/src/run.rs:8`、`:12`）。上限常量：`MAX_PARALLEL=1024`、`DEFAULT_AGENT_BUDGET=128`、`MAX_AGENT_BUDGET=1024`、`MAX_HOST_CALLS=10000`（`refs/grok-build/crates/codegen/xai-workflow/src/lib.rs:16`、`:17`、`:18`、`:19`）。resume 靠 **journal（append-only host-call 记录）**：每次宿主调用带 `req_hash`，`replay` 命中则跳过、不匹配则 `Divergence`（`refs/grok-build/crates/codegen/xai-workflow/src/journal.rs:174`、`refs/grok-build/crates/codegen/xai-workflow/src/journal.rs:43`），`record` 按 `MAX_JOURNAL_BYTES` 有界（`refs/grok-build/crates/codegen/xai-workflow/src/journal.rs:6`）。resume 复用"同一脚本 + args + agent_budget、从已提交 host-call 结果继续"（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:323`），且明确"resume 非恰好一次"（`:325`）。它有 `validate_script` 做 dry-run 校验（`refs/grok-build/crates/codegen/xai-workflow/src/validate.rs:35`）。
- **deepseek-harness**：`workflow` 是一个**脚本驱动**的扇出 seam，工作流体是 JavaScript（`agent(prompt, options)`、`parallel(thunks)`、`pipeline(items, ...stages)`、`phase`、`log`、`args`），meta 作为数据校验、**从不求值**，确定性限制"以 journaling 递延"（`refs/deepseek-harness/.agents/notes/archived/feature/2026-07-05-dynamic-workflows.md:18`）；journaling + resume 明确"重新引入 CC 的确定性禁令"（`refs/deepseek-harness/.agents/notes/archived/feature/2026-07-05-dynamic-workflows.md:55`）。其固定脚本 ralph 用 `RalphRoundReport{status: continue|complete|blocked}` 做语义校验（`refs/deepseek-harness/.agents/notes/archived/feature/2026-07-19-fresh-agent-ralph-workflow-tool.md:34`）。**重要事实**：在本仓库 pinned SHA 上 `packages/workflow/` 已被移除（`refs/deepseek-harness/docs/upgrade-guide/v0.3.0-rc.3/workflow-ralph-removal/guide.md:12`），故上述 dsh 细节只能依据归档设计注记，标 [unverified]（见 §9）。
- **claude-code-analysis**：Claude Code 的 dynamic workflows 同样是"模型写一段 JavaScript 编排脚本、运行时执行、脚本而非会话持有循环与分支"（转引自 dsh 注记 `refs/deepseek-harness/.agents/notes/archived/feature/2026-07-05-dynamic-workflows.md:10`）。

小结：三个参考都选择了"通用脚本 + 宿主函数沙箱 + journaling"，各自用 `eval` 关闭、确定性禁令、journal 哈希来兜底，但**语言本身仍是可执行的图灵完备脚本**。wonderful 走相反的极端：取消脚本语言，只保留一个**受限 AST 的 DAG**——无法表达循环/反射/IO，从而把确定性、可恢复、只读 verifier 从"运行时禁令"变成"语言不可表达"。

## 3. wonderful 的 SOTA 设计

- `WorkflowEngine` interface，`workflow.dag` 为其唯一内置实现。workflow 定义为**声明式 AST**（`WorkflowDef`），编译期/校验期转成 `Node` 的 DAG；不存在任何 `eval`/解释器入口。
- 节点图：`NodeId → Node`，边即依赖。构造时做拓扑排序并**分层**（layer = 最长依赖链深度）；同层节点并行执行，跨层按序。
- 节点种类：`Agent{kind, prompt: TemplateId, inputs}`、`Verifier{reads: [NodeId], schema}`、`Aggregate{reads: [NodeId]}`。`Verifier` **强制 read-only**：其子代理 kind 固定为 `explore`/只读工具集，禁止写工具，返回结构化 verdict。
- verifier verdict：`Verdict{pass: bool, gaps: [String], evidence: [String]}`。**无 verdict（缺失/无法解析/schema 不符）→ fail-closed**，整个 workflow 判定为未通过（`WF5205`），绝不默认 pass。
- 状态 JSON **原子落盘**（写临时文件 + `rename`），含 `graph_hash = SHA256(canonical(WorkflowDef))`、每节点 `status ∈ {pending,running,done,failed,skipped}` 与结果 digest。resume：读状态、校验 `graph_hash` 一致则跳过已完成节点、从首个未完成层继续；`graph_hash` 不一致 → `WF5204` 拒绝（图被改过，不可盲目续跑）。
- 脚本是**受限 AST**：无赋值、无循环、无字符串拼接执行、无反射；`TemplateId` 只能引用注册模板，变量只来自 `inputs` 与上游节点输出（强类型、schema 校验）。任何解析到非 AST 结构 → `WF5203`。
- **更强点**：grok/dsh 依赖"关 eval + 禁时钟 + journal 哈希"在**运行时**兜底；wonderful 让"读时钟/写文件/反射"在**语言层不可表达**，把 D2 的确定性从"测出来的"变成"构造上不可能违反的"；verifier 的 fail-closed 与 read-only 是类型约束而非注释。

## 4. 接口与契约

```go
// wf-workflow — sketch

type WorkflowDef struct {
	Name  string
	Nodes []Node
	Edges [][2]NodeID
}

type Node interface{ isNode() }

type AgentNode struct {
	ID     NodeID
	Kind   SubagentKind
	Prompt TemplateID
	Inputs []NodeID
}

func (AgentNode) isNode() {}

type VerifierNode struct { // 强制 read-only
	ID     NodeID
	Reads  []NodeID
	Schema JSONSchema
}

func (VerifierNode) isNode() {}

type AggregateNode struct {
	ID    NodeID
	Reads []NodeID
}

func (AggregateNode) isNode() {}

type Verdict struct {
	Pass     bool
	Gaps     []string
	Evidence []string
}

type RunState struct {
	GraphHash [32]byte
	Nodes     map[NodeID]NodeState // status + result digest；序列化时按 key 排序（BTreeMap 序）
}

type WorkflowEngine interface {
	Validate(ctx context.Context, def WorkflowDef) (*Topology, error)                    // WF5201/WF5202/WF5203
	Run(ctx context.Context, def WorkflowDef, rt SubagentRuntime) (*RunOutcome, error)   // WF5205/WF5206
	Resume(ctx context.Context, path string, rt SubagentRuntime) (*RunOutcome, error)    // WF5204
}
```

```toml
[plugins.workflow.dag]
enable = true
max_nodes = 64
max_layer_width = 16        # 同层并发，受 #0401 配额二次约束
verifier_readonly = true     # 强制；不可关闭
fail_closed_no_verdict = true
state_dir = ".wf/workflows"
```

不变量：`validate` 对含环/未知依赖返回 `WF5201/WF5202`；`Verifier` 节点恒为只读；`resume` 仅当 `graph_hash` 一致才继续；状态写入要么整体成功要么保持上一个完整版本（无半写）；无 verdict 即判失败。

## 5. 验证方法

L1 校验拓扑分层与环检测；L3 用假 provider + 真 `SubagentRuntime` 跑分层 DAG，断言同层并发、跨层有序、verifier 只读；L5 golden 固定一份 `testdata/workflows/<name>.state.json` 与结果；L6 注入"verifier 返回非法/缺失 verdict"断言 `WF5205` fail-closed；L7 proptest 随机 DAG 断言 resume 后已完成节点不被重跑、被篡改图触发 `WF5204`；L8 统计同层并行的加速比。

## 6. 测试方案

- L1：`test_topological_layering`、`test_cycle_detected_wf5201`、`test_unknown_dependency_wf5202`、`test_non_ast_rejected_wf5203`。
- L2（WorkflowEngine conformance）：`test_workflow_engine_conformance_deterministic_resume`。
- L3：`test_same_layer_runs_concurrently`、`test_verifier_is_readonly`、`test_no_eval_surface`。
- L4：`test_binary_run_workflow_json`。
- L5：`test_golden_workflow_state_and_result`。
- L6：`test_verifier_missing_verdict_fail_closed`、`test_node_failure_marks_layer_failed`。
- L7：`proptest_resume_skips_done_and_rejects_tampered_graph`。
- L8：`bench_same_layer_parallel_speedup`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-402-01 | 有环/未知依赖在 `validate` 阶段被 `WF5201`/`WF5202` 拒绝 | `TestCycleIsWF5201`、`TestUnknownDependencyIsWF5202` | ✅ |
| AC-402-02 | 同层节点并行、跨层按拓扑序执行 | `TestSameLayerRunsConcurrently` | ✅ |
| AC-402-03 | `Verifier` 节点恒为只读（无写工具），且无 verdict 时 fail-closed `WF5205` | `TestVerifierReadOnlyAndFailClosed` | ✅ |
| AC-402-04 | 状态 JSON 原子落盘，`graph_hash` 一致才 resume，已完成后节点不重跑 | `TestResumeSkipsDoneAndRejectsTamperedGraph` | ✅ |
| AC-402-05 | 图被改过（`graph_hash` 不一致）resume 返回 `WF5204` | `TestResumeSkipsDoneAndRejectsTamperedGraph` | ✅ |
| AC-402-06 | 工作流无 `eval`/脚本执行入口，非 AST 结构返回 `WF5203` | `TestParseRejectsNonAST` | ✅ |
| AC-402-07 | 同一 `(def, args, binary)` 下两次运行状态与结果字节一致（golden） | `TestStateIsDeterministic` | ✅ |
| AC-402-08 | 同层并行带来可测加速比（落盘 `benchmarks/results/`） | `BenchmarkLayerParallel8`、`benchmarks/results/2026-12-21-workflow.json`（1.16ms/层，≈6.9×） | ✅ |

### 实现差异（2026-12-21）

- **单一 `Node` 结构 + 封闭 `NodeKind`**：Go 侧用 `Kind` 枚举表达 agent/verifier/aggregate，`Parse` 用 `DisallowUnknownFields` 与 kind 校验把非 AST 结构拒绝为 `WF5203`；没有接口 sum type，减少序列化分派。
- **Prompt 为字面量**：节点保存 prompt 文本，上游输出按 `## <node>` 确定性拼接；模板注册表（`TemplateId`）留到需要复用模板时再加。
- **状态目录**：`state_dir/<workflow-name>.json`，一个 workflow 一个文件；写入用临时文件 + `rename`。
- **Verifier**：强制 `KindExplore`（只读）；verdict 必须含显式 `pass` 布尔，缺失或无法解析即 `WF5205`，`pass=false` 记为未通过但不抛错。
- **并发**：`errgroup.SetLimit(MaxLayerWidth)`；同层失败即返回 `WF5206`，状态保留已完成的节点。
- **CLI**：暂未提供 `wf workflow` 子命令，引擎通过插件 `workflow.dag` 提供服务；记 `BF-0402-CLI`。

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D2 确定性 | grok 用 Rhai + 运行时禁 `timestamp/sleep/exit`（`refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:128`）+ journal 哈希兜底；dsh 的确定性靠 journaling 递延（`refs/deepseek-harness/.agents/notes/archived/feature/2026-07-05-dynamic-workflows.md:55`） | 无脚本语言 → 时钟/IO/反射语言层不可表达；resume 由 `graph_hash` 强约束 |
| D8 可复现/互操作 | grok resume 明确"非恰好一次"（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:325`） | 状态 JSON + 图哈希使 resume 可复现、被改图必拒；verifier fail-closed |

参考把确定性当"运行时禁令 + journal 补丁"，我们把确定性当"语言不可表达 + 图哈希"；D2 才从"测出来"升级为"构造保证"。

## 9. 溯源

- `refs/grok-build/Cargo.toml:250` — Rhai 依赖。
- `refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:127` — 关闭 `eval`。
- `refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:492` — `agent()` 宿主函数。
- `refs/grok-build/crates/codegen/xai-workflow/src/engine.rs:512` — `parallel()`。
- `refs/grok-build/crates/codegen/xai-workflow/src/run.rs:8` — `PauseKind` 含 Verification。
- `refs/grok-build/crates/codegen/xai-workflow/src/journal.rs:174` — journal replay。
- `refs/grok-build/crates/codegen/xai-workflow/src/journal.rs:43` — Divergence。
- `refs/grok-build/crates/codegen/xai-workflow/src/lib.rs:16` — `MAX_PARALLEL`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:323` — resume 复用已提交 host-call。
- `refs/deepseek-harness/.agents/notes/archived/feature/2026-07-05-dynamic-workflows.md:18` — 脚本契约、meta 作为数据。
- `refs/deepseek-harness/.agents/notes/archived/feature/2026-07-19-fresh-agent-ralph-workflow-tool.md:34` — verdict continue/complete/blocked 语义校验。
- `refs/deepseek-harness/docs/upgrade-guide/v0.3.0-rc.3/workflow-ralph-removal/guide.md:12` — `packages/workflow/` 在本 SHA 已移除。
- [unverified] — dsh `packages/workflow/` 的运行时实现：pinned SHA 上该目录已删除（见上条与 `refs/deepseek-harness/packages/` 目录清单）；仅能依据归档设计注记与 removal guide，未对活动实现核实。

## 10. 风险与回滚

风险：受限 AST 表达力弱于通用脚本，复杂编排（条件回溯、动态宽度）需拆成多个 workflow 或由 #0403 goal 承接；拓扑分层若层宽过大将触及 #0401 的每父配额，需在 `max_layer_width` 与运行时配额间协调。回滚方式：`disable = ["workflow.dag"]`，编排退化为人工调用 `subagent.inproc` 的 spawn/wait 组合（不再有 DAG 与 resume 状态）；不得以"内置一个 eval 解释器"作为回滚。后续项：若要更丰富的编排表达，只在 AST 上增加**受限控制节点**（如 `When`/`Map`，仍无反射与 IO），绝不引入通用脚本语言。


### 实现差异（2026-12-21）

- 节点用单一 `Node` 结构 + `Kind` 封闭枚举表达，等价于原设计的 sum type；`Parse` 用 `DisallowUnknownFields` 拒绝脚本字段，返回 `WF5203`。
- 状态文件按 workflow 名落在 `state_dir/<slug>.json`，原子 rename；`Resume` 显式传入定义并校验 `graph_hash`。
- 执行器通过 `Agent func(ctx, kind, name, prompt)` 注入，测试用假 agent；真实 `subagent.inproc` 适配器与 `wf workflow run` CLI 尚未接线，记 `BF-0402-CLI`。
- verifier 只接受严格 JSON verdict（`pass` 必须显式存在）；缺失/无法解析即 `WF5205`。
- 并行输入在每层开始前快照，goroutine 只写状态；`-race` 下无数据竞争。
