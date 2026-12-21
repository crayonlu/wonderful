# 0305 — tool.todo: Todo 状态机与 Plan 模式

| 字段 | 值 |
|---|---|
| ID | 0305 |
| 插件 id | `tool.todo` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P1 |
| 状态 | done |
| SOTA level | SOTA-verified (AC-305-01..07 全绿，含真实二进制 plan 门禁) |
| depends-on | #0301 |
| blocks | — |
| labels | `area:tools`, `type:plugin`, `D2` |

## 1. 背景与目标

长任务里模型常“做着做着忘了还剩什么”，或一上来在只读探索阶段就动文件把方案写死。两件事相关但不同：(1) todo 状态机——模型维护一份 `pending / in_progress / done` 列表，且同一会话内“整表替换”与“按 id 合并”两种更新都要可表达；(2) plan 模式——先在**只读**阶段探索，把方案写成 `plan.md`，经过审批关卡（状态机不可绕过）后才允许写操作。在 headless / CI 下没有任何人点“批准”，plan 不能让进程无限挂起：必须要求显式 `--approve`，否则默认停在 `planning / awaiting_approval` 且拒绝一切写操作。参考里 dsh 的 plan 是“软指导”并依赖独立的 sandbox/approval；grok 是 client 侧审批、工具本身不阻断；pi-go 先验用 `Gate + Guard` 在工具层强制。wonderful 选择强制门禁 + 显式审批，并把 headless 语义写死。目标维度：D2。

## 2. 参考实现剖析

- **deepseek-harness**：todo 是“整表替换、无 id、三态”的最小结构——`TodoItem{content, status: pending|in_progress|completed}`，注释明确“无 id/优先级/activeForm，last-write-wins”（`refs/deepseek-harness/docs/subsystems/todo.md:22`、`refs/deepseek-harness/docs/subsystems/todo.md:26`）；`todo/write` 是 log-only 的 `SessionEvent`（`refs/deepseek-harness/docs/subsystems/todo.md:32`），以及一个可选的“长期未更新 todo 提醒”（`refs/deepseek-harness/docs/subsystems/todo.md:34`）。plan 模式是**软指导**：`plan/policy-prompt` 只在活动时渲染一段 system prompt，而“限制”由 sandbox/approval 独立执行，不读 plan 状态（`refs/deepseek-harness/docs/subsystems/plan.md:5`）。`plan/mode` 是 per-agent 的 log-only 事件（`refs/deepseek-harness/docs/subsystems/plan.md:9`）；`exit_plan_mode` 进度式暴露、要求 plan 以 `#` 开头、通过 user-questions seam 呈现审批，未批准返回 `PLAN_REVISION_REQUESTED` 携带用户反馈（`refs/deepseek-harness/docs/subsystems/plan.md:33`）。这是“正反面都在此处”：结构干净，但依赖独立 sandbox 才能强制只读，工具层本身不阻断写。
- **grok-build**：`exit_plan_mode` 读磁盘上的 `plan.md`（不接受内容作为参数，避免“脑内计划”与文件不一致），发送 `PlanModeExited` 通知给 client，由 client 呈现审批——工具只说“我写完了，这是计划”，审批流在 client 侧（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/exit_plan_mode/mod.rs:1`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/exit_plan_mode/mod.rs:32`）。`enter_plan_mode` 是 agent 主动进入 plan（可带 `EnterPlanMode` 通知并 seed 空 plan 文件），`Read-only enforcement and plan-file gating stay in orchestration`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/enter_plan_mode/mod.rs:8`）。todo 工具是带 id + 优先级的状态（`TodoStatus` 为 `Pending/InProgress/Completed`，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/todo/mod.rs:123`），支持 `merge=false` 整表替换与按 id 合并（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/todo/mod.rs:37`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/todo/mod.rs:59`）。缺口：审批语义在 client，headless 没有定义。
- **claude-code-analysis**：`TodoWrite` 的 `todos` 也是三态 `pending/in_progress/completed`（`refs/claude-code-analysis/src/utils/todo/types.ts:5`），工具写入整个列表并在 `allDone` 时走完成逻辑（`refs/claude-code-analysis/src/tools/TodoWriteTool/TodoWriteTool.ts:69`）。plan 模式（enter/exit）存在但同样依赖交互式审批。
- **pi-go 先验**：`plan.Gate` 是显式状态机——`Off → Planning → AwaitingApproval → Approved/Rejected`，`Planning/AwaitingApproval/Rejected` 期间写工具被 `Guard` 拦截，`Exit` 回到 `Off`（`~/Code/pi-go/internal/plan/plan.go:13`、`~/Code/pi-go/internal/plan/plan.go:53`）；`Guard` 对写工具返回 `ErrPlanModeBlocked`（`~/Code/pi-go/internal/plan/tools.go:149`）；headless `--plan` 需显式 `--approve`（`~/Code/pi-go/docs/16-sota-acceptance.md:101` 的 AC-G-01 描述）。todo 支持 `merge=true/false` 与“仅一个 `in_progress` 时给 warning”（`~/Code/pi-go/internal/tools/todo.go:48`、`todo.go:91`）。

小结：dsh 的 todo 模型最简、grok 的 todo 支持 id 合并、pi-go 的 plan `Gate` 是最强的“命名状态机 + Guard”。dsh 的 plan 是软指导、grok 审批在 client、cca 也靠交互；只有 pi-go 先验把审批门禁放到工具层并写了 headless 规则。wonderful 采纳 pi-go 的 Gate+Guard 思路、grok 的 id 合并语义、dsh 的 log-only 事件持久化，并把 headless 必须 `--approve` 提升为 AC。

## 3. wonderful 的 SOTA 设计

- **todo 状态机**：`TodoStatus` 的 `TodoPending`/`TodoInProgress`/`TodoDone`（别名接受 `completed`）。`todo` 工具：`{todos:[{id, content, status}], merge: bool}`；`merge=false` 整表替换，`merge=true` 按 id 合并（可只给 `status` 更新已有项）；`id` 唯一性校验失败返回 `WF3501 DuplicateTodoId`。状态机约束：最多一条 `in_progress`（超出给 warning 不拒；对齐 pi-go `todo.go:91`）。每次写入 `todo/write` log-only SessionEvent（含完整替换列表），replay 投影恢复列表。
- **plan 审批门禁（硬）**：`plan.Gate` 状态机 `Off → Planning → AwaitingApproval → Approved/Rejected`，`Rejected` 经 `Revise` 回到 `Planning`；非法迁移返回 `WF3601 IllegalPlanTransition`；`Approved` 后写操作放行。`Guard` 在 #0301 的 `pre_execute` 阶段检查：`Planning/AwaitingApproval/Rejected` 时任何 `is_write` 工具（`write`/`edit`/`shell` 写命令/`web_fetch` 之外有副作用工具）返回 `WF3602 PlanModeBlocksWrite`；只读工具（`read`/`grep`/`glob`/`list_dir`）放行。**门禁不依赖模型遵守 prompt**，prompt 只是提示（对齐 pi-go `plan.go:13`）。
- **plan 文件**：`plan.md`（`# Plan` + `Status:` + `Goal:` + `Steps` + `Files to change` + `Risks` + `Open questions`）由 `tool.fs` 的 write 写入；`exit_plan_mode` 读磁盘 `plan.md` 并校验以 `#` 开头（对齐 grok `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/exit_plan_mode/mod.rs:1`、dsh `refs/deepseek-harness/docs/subsystems/plan.md:33`）；内容无效返回 `WF3603 PlanInvalid`。
- **审批通路**：`EnterPlanMode`/`ExitPlanMode` 两个工具把“请求审批”作为结构化事件发出；审批来源优先级 `--approve` CLI 标志 > 配置文件 `plan.approved = true` > 交互式 TTY 确认（未批准不自动批准）。**headless（非 TTY）且无 `--approve`**：停在 `AwaitingApproval`，写操作继续被 `WF3602` 拦截；`wf run --plan` 在此状态以显式 `RunResult{stop_reason:"plan_awaiting_approval"}`（仍 exit 0 但 `plan_approved=false`）结束，模型不能“假装批准”。这是对 pi-go 先验的强化：明确结构化 stop_reason。
- **事件化**：`PlanModeChanged{from,to,by}`、`TodoUpdated{count,in_progress}` 作为 `AgentEvent` + `SessionEvent` 双写，前端只消费事件；`wf plugins graph --json` 可见 `tool.todo` 启用与否。
- 错误码：`WF3501 DuplicateTodoId`、`WF3502 EmptyTodoContent`、`WF3601 IllegalPlanTransition`、`WF3602 PlanModeBlocksWrite`、`WF3603 PlanInvalid`、`WF3604 ApprovalRequired`。
- **更强点**：dsh 的 plan 是软指导（需另配 sandbox 才安全）；grok 审批在 client、headless 无定义；pi-go 有 Gate+Guard 但缺结构化 stop_reason。wonderful 把“门禁在工具层 + headless 显式审批 + 结构化未批准停止”同时做成 AC。

## 4. 接口与契约

```go
// wf-core/plan (sketch)
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoDone       TodoStatus = "done"
)

type TodoItem struct {
	ID      string
	Content string
	Status  TodoStatus
}

type PlanState string

const (
	PlanOff              PlanState = "off"
	PlanPlanning         PlanState = "planning"
	PlanAwaitingApproval PlanState = "awaiting_approval"
	PlanApproved         PlanState = "approved"
	PlanRejected         PlanState = "rejected"
)

// PlanGate method bodies omitted in this sketch.
type PlanGate struct{}

func (g *PlanGate) Enter(goal string) error                    // Off -> Planning
func (g *PlanGate) Submit() error                              // Planning -> AwaitingApproval
func (g *PlanGate) Approve(by ApprovalSource) error            // AwaitingApproval -> Approved
func (g *PlanGate) Reject(reason string) error                 // -> Rejected
func (g *PlanGate) Revise() error                              // Rejected -> Planning
func (g *PlanGate) Exit() error                                // any -> Off

type PlanGuard interface {
	CheckWrite(tool string) error // WF3602
}
```

```toml
[plugins.tool.todo]
max_in_progress = 1          # 警告阈值，不拒绝
[plugins.tool.todo.plan]
plan_file = "plan.md"
require_explicit_approve = true   # headless 无 --approve 则停在 AwaitingApproval
ttl_awaiting_secs = 0             # 0 = 不自动拒绝
```

不变量：`Planning/AwaitingApproval/Rejected` 下 `PlanGuard.CheckWrite` 对所有写工具返回 `WF3602` 错误；headless 无 `--approve` 的 run 结果 `plan_approved == false` 且 `stop_reason == "plan_awaiting_approval"`。

## 5. 验证方法

L1 状态机全迁移表 + 非法迁移；L2 conformance 断言“plan 未批准时 Guard 拦截写工具、放行只读工具”；L3 fake provider 脚本：模型在 plan 模式调用 `write` 断言收到 `WF3602` 且文件未变；L4 真实二进制 `wf run --plan --prompt ...` 无 `--approve` 断言 `plan_approved=false`、`stop_reason=plan_awaiting_approval`，加 `--approve` 断言执行通过；L5 会话 replay 恢复 plan/todo 状态；L6 注入无效 plan.md、重复 todo id。

## 6. 测试方案

- L1：`test_plan_state_machine_transitions`、`test_plan_illegal_transition_wf3601`、`test_todo_merge_by_id_and_replace`、`test_todo_duplicate_id_wf3501`、`test_todo_single_in_progress_warn`。
- L2：`test_plan_guard_blocks_write_allows_read`。
- L3：`test_fake_provider_plan_write_blocked_wf3602`、`test_fake_provider_exit_plan_mode_reads_disk_plan`。
- L4：`test_binary_run_plan_headless_requires_approve`、`test_binary_run_plan_with_approve_executes`。
- L5：`test_replay_restores_todo_and_plan_state`。
- L6：`test_exit_plan_mode_invalid_plan_wf3603`、`test_plan_awaiting_no_auto_approve`.
- L7：`proptest_plan_gate_never_reaches_approved_without_submit_and_approve`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-305-01 | plan 状态机 `Off→Planning→AwaitingApproval→Approved/Rejected→Planning/Off`，非法迁移返回 `WF3601` | `TestPlanStateMachineTransitions`、`TestPlanRejectRevise` | ✅ |
| AC-305-02 | plan 未批准时写工具被 Guard 拦 `WF3602`，只读工具放行 | `TestPlanGuardInstalledOnRegistry` | ✅ |
| AC-305-03 | headless 无 `--approve` 结束于 `plan_awaiting_approval`，`plan_approved=false`，不写工作区 | `TestRunPlanAwaitingApproval`、`TestBinaryRunPlanAwaitingApproval`、`TestRunPlanApproved`、`TestBinaryRunPlanApproved` | ✅ |
| AC-305-04 | `exit_plan_mode` 读磁盘 `plan.md` 且校验以 `#` 开头，无效返回 `WF3603` | `TestPlanFileValidationAndExitTool` | ✅ |
| AC-305-05 | todo 支持整表替换与按 id 合并，重复 id 返回 `WF3501`，`in_progress` 多项给 warning | `TestTodoMergeReplaceDuplicateAndWarning` | ✅ |
| AC-305-06 | replay 恢复 todo 与 plan 状态，任意历史无“跳过审批直达 approved” | `TestReplayRestoresTodoAndPlanState`、`TestProptestPlanGateNeverReachesApprovedWithoutSubmitAndApprove` | ✅ |
| AC-305-07 | plan/todo 状态以 wf.plan / wf.todo document 持久化，重开可恢复 | `TestDurableGatePersistsTransitions`、`TestDurableTodosPersist` | ✅ |

### 实现差异（deltas from spec）

1. `wf run --plan` 在启动时把 Gate 置为 `Planning` 并 seed `plan.md`；`--approve` 打开 `SetAutoApprove`，替代原先的 `WF_PLAN_APPROVE` 环境变量。
2. **plan.md 是 plan 模式唯一可写的目标**：`CheckTool` 对 `write`/`edit` 的目标路径与 `plan.md` 相同时放行，其余写工具仍返回 `WF3602`。否则模型无法把方案写进被审批的文件。
3. 未获批的提交是**终结性的**：`exit_plan_mode` 返回 `WF3604` 错误结果并带 `StopTurn=plan_awaiting_approval`，引擎在工具结果落盘后按该原因结束 turn；退出码为 0，`run_result.plan_approved=false`。
4. `wf run` 现在遵循配置里的 `[plugins]`（preset/enable/disable），缺省仍是 `headless` preset。

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D2 turn 语义 / plan 门禁 | dsh plan 是软指导、依赖独立 sandbox（`refs/deepseek-harness/docs/subsystems/plan.md:5`）；grok 审批在 client、headless 无定义（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/exit_plan_mode/mod.rs:1`）；pi-go 有 Gate+Guard 但无结构化 stop_reason（`~/Code/pi-go/internal/plan/plan.go:13`） | 工具层强门禁 + headless 显式审批 + 结构化 `plan_awaiting_approval` 为 AC |
| todo 状态机 | dsh 三态整表替换（`refs/deepseek-harness/docs/subsystems/todo.md:24`）；grok 有 id 合并（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/todo/mod.rs:123`） | 三态 + merge/replace + 重复 id 错误 + replay 投影合一 |

## 9. 溯源

- `refs/deepseek-harness/docs/subsystems/todo.md:22`、`refs/deepseek-harness/docs/subsystems/todo.md:26` — todo 三态最小结构；`refs/deepseek-harness/docs/subsystems/todo.md:32`、`refs/deepseek-harness/docs/subsystems/todo.md:34` — log-only 事件与提醒。
- `refs/deepseek-harness/docs/subsystems/plan.md:5`、`refs/deepseek-harness/docs/subsystems/plan.md:9`、`refs/deepseek-harness/docs/subsystems/plan.md:33` — plan 软指导、`plan/mode` 事件、`exit_plan_mode` 审批 seam。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/exit_plan_mode/mod.rs:1`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/exit_plan_mode/mod.rs:32` — 读盘 plan.md、client 审批。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/enter_plan_mode/mod.rs:8` — 只读门禁在 orchestration。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/todo/mod.rs:37`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/todo/mod.rs:123` — merge/replace 与 TodoStatus。
- `refs/claude-code-analysis/src/utils/todo/types.ts:5` — 三态枚举。
- `refs/claude-code-analysis/src/tools/TodoWriteTool/TodoWriteTool.ts:69` — allDone 完成逻辑。
- `~/Code/pi-go/internal/plan/plan.go:13`、`~/Code/pi-go/internal/plan/plan.go:53`、`~/Code/pi-go/internal/plan/tools.go:149` — 本地先验 Gate/Guard。
- `~/Code/pi-go/docs/16-sota-acceptance.md:101` — 本地先验 AC-G-01（headless --plan 需显式 --approve）。
- `~/Code/pi-go/internal/tools/todo.go:48`、`~/Code/pi-go/internal/tools/todo.go:91` — 本地先验 merge 与 in_progress 警告。
- [unverified] dsh `refs/deepseek-harness/docs/subsystems/todo.md:34` 所述“提醒间隔”的具体默认值未逐字核实，故本 issue 不引用该数值。

## 10. 风险与回滚

风险：硬门禁会把“模型已以为获批”当成未获批，需在 `WF3602` 消息里附当前 plan 状态与如何批准（`--approve` 或交互确认）。`plan.md` 与工作区文件可能不一致（用户手改 plan.md），以磁盘文件为审批对象（对齐 grok 读盘）。回滚：禁用 `tool.todo` 后 plan 门禁与 todo 工具都消失，`wf run --plan` 显式报依赖缺失而非静默放行写操作。后续项：plan 审批的多轮反馈（dsh `PLAN_REVISION_REQUESTED` 携带用户反馈）可增量加入。
