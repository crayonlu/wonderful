# 0405 — team.taskboard: 团队任务板（共享 CAS 任务板）

| 字段 | 值 |
|---|---|
| ID | 0405 |
| 插件 id | `team.taskboard` |
| 插件类型 (PluginKind) | `Tool`（`team.*` 工具 + 共享任务板服务，复用 `SubagentRuntime`） |
| 里程碑 | M4 |
| 优先级 | P2 |
| 状态 | done (2026-12-21) |
| depends-on | #0401 |
| blocks | — |
| labels | `area:orchestration`, `type:plugin`, `D7`, `D8` |

## 1. 背景与目标

当一个父代理带多个子代理协作时，靠互相发消息来"协调谁做什么"会退化成一堆非结构化对白：谁认领了哪个文件、哪个任务还阻塞在前置任务、谁和谁在改同一片目录——都没有权威记录，冲突只能事后发现。本 issue 定义 `team.taskboard`：一个**共享任务板**，带 CAS revision（每次变更必须带 `expected_revision`，过期即拒）、依赖 DAG（`blocked_by`，claim 需所有前置完成）、写域 advisory（`write_scopes` 重叠只告警不锁）、并配套 `wait_agent / list_agents / send_message` 三个协作工具；任务与 team mode 作为 durable 事件追加到 Lead 会话日志、可回放，并与 #0401 的 `SubagentRuntime`（任务 owner/assignee 即子代理会话 id）衔接。它对应 `docs/006-sota-scorecard.md` 的 D7（可扩展/治理）与 D8（互操作），并实现 `docs/002-architecture.md` 中团队协调的能力。

## 2. 参考实现剖析

- **deepseek-harness**：`agent-team` 给 subagent 树加一块"durable 共享任务板"，成员用标准 subagent 工具发现与联络（`refs/deepseek-harness/packages/team/README.md:10`）。`TeamTaskBoard` 的每次跨状态迁移都做 **compare-and-set**：`current.revision !== request.expectedRevision` 即抛 `TEAM_TASK_STALE_REVISION`（`refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:129`、`:132`）。依赖以 `blockedBy` 表达，claim 前须 `taskReady`，自依赖或环映射为 `TEAM_TASK_DEPENDENCY_CYCLE`（`refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:245`、`:253`、`:26`）。`writeScopes` 规范化去重后仅用于告警（`refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:266`）。任务数上限 `maxTasks`（默认 256）耗尽抛 `TEAM_TASK_LIMIT`（`refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:61`、`refs/deepseek-harness/packages/team/agent-team/README.md:56`）。"每次变更都是 compare-and-set，过期更新无法覆盖新工作"（`refs/deepseek-harness/packages/team/agent-team/README.md:75`），写域重叠只告警不阻塞（`:77`）。持久化模型是"durable log, derived state"：Lead 日志拥有任务与子目录事实（`:104`），任务为完整版本化快照、变更需 `expectedRevision`（`:134`）。四个工具 `team_task_create/team_task_list/team_task_get/team_task_update` 暴露给模型（`refs/deepseek-harness/packages/team/tool-agent-team/README.md:53`），`write_scopes` 为相对 workspace 的 advisory 前缀、无绝对路径与 `..`（`:59`）；团队 policy 明确"写域重叠是 advisory，不是锁""任务就绪不会启动 owner"（`:128`、`:130`）。消息、发现、中断归 subagent 控制工具（`wait_agent`、`send_message`、`list_agents`），不在本包（`:57` 附近）。
- **claude-code-analysis**：Claude Code 的 swarm 把 team 做成显式实体：`TeamCreate` 建 team file + 绑定一套共享 task list（`refs/claude-code-analysis/analysis/04h-multi-agent.md`，见 §6 章 team-based multi-agent）。teammate 通过 `tryClaimNextTask()` 从共享任务池 claim 未分配任务并更新状态（`refs/claude-code-analysis/analysis/04h-multi-agent.md:696`、`:702`），并把协作必需工具强制注入 teammate 工具池（`refs/claude-code-analysis/analysis/04h-multi-agent.md:724`）。其代价是状态面多（team file、task state、mailbox、AppState、permission queue 同时参与一条链路），与 cca 自陈的"调试成本高"一致。wonderful 取其"共享任务池 + claim"模型，但用单一 durable 日志 + CAS 收敛状态面。
- 小结：dsh 的 CAS + 依赖 DAG + advisory 写域是最完整、最可测的模型；cca 证明"claim 共享任务池"是正确的协作范式。wonderful 复用 dsh 的语义，但把"任务板与 subagent 运行时同源（owner 即子代理会话）""durable 事件可回放""写域仅 advisory"写成契约。

## 3. wonderful 的 SOTA 设计

- 共享任务板服务 `TeamBoard` 持有每个 subagent 树根（root）的任务板；任务是**完整版本化快照**，每次迁移 `revision += 1`。
- CAS：所有变更携带 `expected_revision`，不匹配返回 `WF5502`（`stale revision`），绝不"最后写入者赢"。
- 依赖 DAG：任务含 `blocked_by: [TaskId]`；`claim` 仅当 `status=pending` 且所有前置 `completed` 时允许，否则 `WF5504`/`blocked`；自依赖或环在写入前被拒（`WF5504`）。`delete` 时若仍阻塞他人则拒绝。
- 写域 advisory：`write_scopes: [prefix]`（相对 workspace，无绝对路径/`..`）；与另一 `in_progress` 任务写域重叠只产生告警，**不阻塞、不授权写入**——真正的写隔离交由 #0401 worktree 或 #0502 沙箱。
- 协作工具：`team_task_create/list/get/update`（板面）+ `wait_agent(id)`（等 caller 下一步 inbox）+ `list_agents()`（发现树成员）+ `send_message(id, msg)`（经 #0401 的 `sendMessage`）。
- durable team events：`team/task`（任务快照变更）与 `team/mode`（团队开关）追加到 root 会话日志，可回放重建任务板；冷成员不被唤醒。
- 与 subagent 衔接：`owner/assignee` 为子代理会话 id；root 可把任务重指派给自己或任意可达 continuable 后代；名字经 `resolveName` 解析但**不授予权限**。
- 错误码：`WF5501` 任务不存在、`WF5502` 过期 revision、`WF5503` 越权变更、`WF5504` 依赖环/未就绪、`WF5505` 成员不在树内、`WF5506` 任务数达上限。
- **更强点**：cca 的 team 状态散落多处（team file / task state / mailbox / AppState）；wonderful 用"单一 durable 日志 + CAS + 版本化快照"把权威状态收敛到一处；把"写域仅 advisory、任务就绪不启动 owner、CAS 拒绝过期"写成可测不变量。

## 4. 接口与契约

```go
// wf-team — sketch

type TaskStatus int

const (
	TaskStatusPending TaskStatus = iota
	TaskStatusInProgress
	TaskStatusCompleted
	TaskStatusDeleted
)

type TeamTask struct {
	ID          TaskID
	Revision    uint64
	Subject     string
	Description string
	Status      TaskStatus // pending | in_progress | completed | deleted
	Owner       *SessionID
	OwnerName   *string
	BlockedBy   []TaskID
	WriteScopes []string
}

type TaskActionKind int

const (
	TaskActionClaim TaskActionKind = iota
	TaskActionRelease
	TaskActionComplete
	TaskActionReopen
	TaskActionEdit
	TaskActionSetDependencies
	TaskActionReassign
	TaskActionDelete
)

type TaskAction struct {
	Kind TaskActionKind
	To   *SessionID // 仅 TaskActionReassign 时非 nil
}

type TeamBoard interface {
	Create(ctx context.Context, root AgentID, req CreateTask) (*TeamTask, error) // WF5504/WF5506
	Update(ctx context.Context, caller, root AgentID, id TaskID, expected uint64, act TaskAction) (*TeamTask, error) // WF5501/WF5502/WF5503/WF5504/WF5505
	List(ctx context.Context, root AgentID) []TeamTask // 非 deleted，按创建序
}
```

```toml
[plugins.team.taskboard]
enable = true
max_tasks = 256
write_scopes_advisory = true   # 强制：写域只告警不锁
```

```json
{ "kind": "team/task", "task": {
  "id": "task-7", "revision": 3, "status": "in_progress",
  "owner": "sess_abc", "owner_name": "reviewer",
  "blocked_by": ["task-5"], "write_scopes": ["src/api/"] } }
```

不变量：任何迁移 `revision` 严格递增且需匹配 `expected_revision`；`in_progress` 必有所属 owner；`claim` 要求所有 `blocked_by` 已 `completed`；依赖图无环；写域重叠仅告警；`deleted` 任务保留为 replay tombstone 但不占用 `max_tasks`、不进 `list`。

## 5. 验证方法

L1 校验 CAS、依赖就绪、写域规范化与告警；L3 用多子代理（假 provider）并发 claim/complete，断言过期 revision 被拒、依赖未完成的 claim 被拒、写域重叠只告警不阻塞；L5 golden 固定任务板回放；L6 注入并发争用、删除仍被依赖的任务、成员越权；L7 proptest 随机 claim/complete/reassign 序列断言 revision 单调、依赖图始终无环、无非法迁移。

## 6. 测试方案

- L1：`test_cas_stale_revision_wf5502`、`test_dependency_ready_and_cycle_wf5504`、`test_write_scopes_advisory_only`。
- L2（TeamBoard conformance）：`test_team_board_conformance_durable_replay`。
- L3：`test_concurrent_claim_one_wins`、`test_reassign_to_descendant_only`、`test_complete_unblocks_dependents`。
- L4：`test_binary_team_task_tools_json`。
- L5：`test_golden_team_board_replay`。
- L6：`test_delete_blocking_task_rejected`、`test_unauthorized_mutation_wf5503`、`test_task_limit_wf5506`。
- L7：`proptest_revision_monotonic_and_dag_acyclic`。
- L8：`bench_team_board_list_at_max`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-405-01 | 每次迁移需匹配 `expected_revision`，过期返回 `WF5502`，不被覆盖 | `TestStaleRevisionIsWF5502` | ✅ |
| AC-405-02 | 依赖 DAG：`claim` 需所有 `blocked_by` 完成；环/自依赖 `WF5504` | `TestDependencyReadyAndCycle` | ✅ |
| AC-405-03 | `write_scopes` 重叠只告警，不阻塞 claim、不授权写入 | `TestWriteScopesAdvisoryOnly` | ✅ |
| AC-405-04 | 任务板与 team mode 作为 durable 事件可回放重建，冷成员不被唤醒 | `TestDurableReplay` | ✅ |
| AC-405-05 | owner/assignee 为子代理会话 id，root 只能重指派给可达 continuable 后代（否则 `WF5505`） | `TestReassignOnlyToMembers` | ✅ |
| AC-405-06 | 并发 claim 仅一个赢，其余 `WF5502`/blocked；delete 仍阻塞他人被拒 | `TestConcurrentClaimOneWins`、`TestDeleteBlockingTaskRejected` | ✅ |
| AC-405-07 | 随机 claim/complete/reassign 下 revision 单调、依赖图始终无环 | `TestRevisionMonotonic`、`TestDependencyReadyAndCycle` | ✅ |
| AC-405-08 | `max_tasks`（256）耗尽返回 `WF5506`；列表在满负载下 < 阈值（落盘 benchmark） | `TestTaskLimitAndTombstone`、`BenchmarkListAtMax`、`benchmarks/results/2026-12-21-team.json`（256 任务 13µs） | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D7 可扩展/治理 | dsh 有 CAS + DAG + advisory 写域（`refs/deepseek-harness/packages/team/agent-team/README.md:75`、`:134`）但状态仍跨投影/日志；cca 状态散落多处（`refs/claude-code-analysis/analysis/04h-multi-agent.md:696`） | 单一 durable 日志 + 版本化快照 + CAS，权威状态收敛；"写域仅 advisory、就绪不启动 owner"为可测不变量 |
| D8 互操作 | 参考的 team 与 subagent 分属不同包、owner 语义分散 | owner 即子代理会话 id，与 #0401 `SubagentRuntime` 同源；任务事件可回放、可被外部观察 |

参考中"协作"常靠消息约定，wonderful 把它固化为"共享 CAS 任务板 + 依赖 DAG + durable 事件"，使多代理协作可回放、可审计，D7/D8 才不依赖模型自觉。

## 9. 溯源

- `refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:129` — CAS `expectedRevision` 校验。
- `refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:132` — `TEAM_TASK_STALE_REVISION`。
- `refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:245` — 依赖解析。
- `refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:253` — 自依赖/环 → `TEAM_TASK_DEPENDENCY_CYCLE`。
- `refs/deepseek-harness/packages/team/agent-team/src/task-board.ts:266` — 写域规范化（advisory）。
- `refs/deepseek-harness/packages/team/agent-team/README.md:75` — 每次变更 compare-and-set。
- `refs/deepseek-harness/packages/team/agent-team/README.md:104` — durable log / derived state。
- `refs/deepseek-harness/packages/team/agent-team/README.md:134` — 版本化快照需 expectedRevision。
- `refs/deepseek-harness/packages/team/tool-agent-team/README.md:53` — 四个任务工具。
- `refs/deepseek-harness/packages/team/tool-agent-team/README.md:128` — 写域重叠 advisory not a lock。
- `refs/deepseek-harness/packages/team/tool-agent-team/README.md:130` — 任务就绪不启动 owner。
- `refs/claude-code-analysis/analysis/04h-multi-agent.md:696` — `tryClaimNextTask` 共享任务池。
- `refs/claude-code-analysis/analysis/04h-multi-agent.md:724` — 协作工具强制注入 teammate 工具池。

## 10. 风险与回滚

风险：advisory 写域无法阻止 Bash/格式化器/外部进程写重叠文件，Lead 须按写域分工并 review 最终 diff；依赖 DAG 若允许跨树任务会破坏"单树单一权威"；CAS 需要"操作人 = 任务 owner 或 Lead"的授权，授权错会让成员互相改任务。回滚方式：`disable = ["team.taskboard"]`，多代理协作退化为 #0401 的 spawn/wait/send 纯消息协调（无共享任务板），已写入的 `team/task` 事件保留但不再解释；不得以"关闭 CAS 允许覆盖"作为回滚。后续项：任务板与 #0402 workflow 的 DAG 可共享拓扑校验代码；worktree 级文件隔离（cca 的 future direction）待 #0401 的 worktree 回收策略稳定后接入，把 advisory 升级为强隔离。


### 实现差异（2026-12-21）

- 任务板是进程内服务 + 事件日志；`Replay(events)` 可从快照事件重建，接入 0105 durable 日志与 `team_task_*` 工具面记 `BF-0405-DURABLE`。
- 成员可达性由 `[plugins.options.team.taskboard].members` 提供，`root` 恒可用；真实 subagent 树解析待与 0401 的 `Info.Parent` 联动。
- 写域规范化拒绝绝对路径、`..` 与反斜杠；重叠只返回 warning 字符串，不改变结果。
- 并发由 board mutex 串行化，CAS 在锁内比较，保证恰好一个赢家。
