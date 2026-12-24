# 0403 — schedule.cron: 调度 / 后台作业 / goal 长跑

| 字段 | 值 |
|---|---|
| ID | 0403 |
| 插件 id | `schedule.cron` |
| 插件类型 (PluginKind) | `Scheduler` |
| 里程碑 | M4 |
| 优先级 | P1 |
| 状态 | done (2026-12-21) |
| depends-on | #0105 |
| blocks | — |
| labels | `area:orchestration`, `type:plugin`, `D2` |

## 1. 背景与目标

"每 30 分钟查一次部署状态""让这个迁移任务跨多轮自己跑完"是高频需求，但若把定时器放在会话内存里，进程一重启就丢；若把长任务的状态只写在模型对话里，恢复后无人知道它跑到哪、是否被卡住。本 issue 定义 `schedule.cron`：把三件事收进一个 `Scheduler` 插件——(a) **durable cron**：规则持久化到 host，投递到已有会话或新会话；(b) **后台作业**（background jobs）；(c) **goal 长跑**：状态机 `active / user_paused / infra_paused / blocked / complete / cleared`（`blocked` 必须给原因）+ 自查循环（verdict ∈ `complete | blocked | continue`，有轮次上限）。它对应 `docs/006-sota-scorecard.md` 的 D2（确定性/可恢复）并实现 `docs/002-architecture.md` 的 `wf-schedule durable cron / background jobs / goal`。

## 2. 参考实现剖析

- **grok-build**：`/loop [interval] <prompt>` 支持 `Ns`（最小 60s）/`Nm`/`Nh`/`Nd`，留空则询问；周期任务 7 天后过期，可用 `scheduler_delete` 按创建时返回的 job ID 取消（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:264`、`:269`、`:274`）；实现里以 `RECURRING_TASK_TTL_DAYS` 作为周期任务 TTL（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/background.rs:435`）。`/goal <objective> [--budget <tokens>]` 或 `status|pause|resume|clear`，由独立证据审查确认完成，无法复现或无证据则保持 active 或带具体 gap 暂停（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:279`、`:281`、`:291`）。goal 状态枚举极丰富：`Active/UserPaused/BackOffPaused/NoProgressPaused/InfraPaused/Failed/Interrupted/Blocked/BudgetLimited/Complete`（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/agent.rs:349`、`:359`、`:363`、`:365`），`Blocked` 由 `pause_message` 携带原因（`:363`），wire 解析把未知状态兜底为可 resume 的 `UserPaused`（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/agent.rs:371`）；phase 为 `Idle/Planning/Executing`（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/agent.rs:422`）。
- **deepseek-harness**：schedule 把任务持久化到 host、独立于会话激活，"创建 RFC 5545 周期任务、投递到已有会话或新会话、并在 host 重启后保留"（`refs/deepseek-harness/packages/schedule/README.md:10`）。时间种类权威为 `after/at/every/daily/weekly/cron/rrule`（`refs/deepseek-harness/docs/subsystems/schedule.md:5`）；投递目标 `session`（已有会话）/`new_once`（预留一个会话并复用）/`new`（每次新建）（`refs/deepseek-harness/docs/subsystems/schedule.md:89`、`:90`、`:91`），每任务最小投递间隔 60s（`refs/deepseek-harness/docs/subsystems/schedule.md:138`）。goal 用 `GoalPhase = active|paused|blocked|complete`（`refs/deepseek-harness/docs/subsystems/goal.md:25`），`blocked` 必带 `GoalBlockReason{code, message}`（`refs/deepseek-harness/docs/subsystems/goal.md:36`），`GoalSnapshot` 含 `objective/phase/blockedReason?/maxGoalRounds`（`refs/deepseek-harness/docs/subsystems/goal.md:46`、`:52`、`:54`）。round driver 每轮推进一次，耗尽轮次"记录一个 blocker"（`refs/deepseek-harness/packages/goal/goal-round-driver/README.md:12`），完成/暂停/阻塞都抑制继续，达到轮次上限写 `round-limit`（`refs/deepseek-harness/packages/goal/goal-round-driver/README.md:53`），resume/fork 后 active goal 保持 disarmed 直到人工 resume（`:57`）。tool-goal 的 `blockedAfterConsecutiveRounds` 默认 3（`refs/deepseek-harness/packages/goal/tool-goal/README.md:48`），`blocked_reason` 对 `blocked` 必填非空、稳定码 `model-reported`（`:40`），并要求"仅当同一阻塞条件持续 3 轮才可 blocked"（`:117`）。其固定脚本 ralph 的 `status: continue|complete|blocked` 语义校验（`refs/deepseek-harness/.agents/notes/archived/feature/2026-07-19-fresh-agent-ralph-workflow-tool.md:34`）正是自查循环的现成词汇。

小结：grok 的 goal 状态机最细（6 种 paused 原因），dsh 的 schedule 时间种类最全、持久化与投递目标最清晰。但两者都缺一个把"cron / job / goal"收在单一 interface 下、并强制 `blocked` 必带可路由原因的实现。wonderful 取 dsh 的 schedule 语义与 grok 的状态粒度，把"blocked 必有原因"与"自查循环轮次上限"写成契约。

## 3. wonderful 的 SOTA 设计

- `Scheduler` interface 统一三块能力：`schedule`（cron）、`jobs`（后台作业）、`goals`（长跑目标）。
- durable cron：规则类型 `At / Every{secs>=60} / Cron{5-field+tz} / Daily / Weekly`，规则**持久化到 host**（JSON/SQLite，原子写）；投递目标是 `session`（已有）或 `new`（新建并复用会话），投递以普通 follow-up 消息进入目标会话，不是推送。周期任务有 `ttl_days`（默认 7）。
- 后台作业：长跑命令/子代理登记为 job，暴露 `status ∈ {running, idle, done, failed}`；`stop_job(id)` 走进程组 kill（复用 #0303 语义）。
- goal 状态机：`active / user_paused / infra_paused / blocked / complete / cleared`。`user_paused`=人工暂停；`infra_paused`=基础设施失败（provider/持久化）被动暂停；`blocked`=模型/环境判定受阻，**必带 `GoalBlockReason{code, message}`**（缺失 → `WF5304`）；`cleared` 保留 tombstone 与历史。
- 自查循环：每轮模型输出 `Verdict{verdict ∈ complete | blocked | continue}` 外加结构化字段。校验：`continue` 需有 next_steps 且无 blocker；`complete` 需有 evidence 且无 next_steps/blocker；`blocked` 需有具体 blocker 且连续同条件达 `blocked_after_rounds`（默认 3）方可。轮次受 `max_goal_rounds` 约束，耗尽 -> `blocked` 且 code=`round-limit`。resume/fork 后 active goal 保持 **disarmed**，直至人工 `resume` 重新 arm。
- 错误码：`WF5301` 非法规则、`WF5302` 投递目标缺失、`WF5303` 轮次耗尽、`WF5304` blocked 无原因、`WF5305` goal 不存在、`WF5306` 需人工 resume。
- **更强点**：dsh 把 `paused` 作为单一状态、grok 把 pause 原因拆成 6 种 UI 标签；wonderful 用 `user_paused`/`infra_paused` 两类持久状态 + `blocked`（必带 code）覆盖，既保留可路由性又不过度膨胀；把"自查循环的 verdict 语义 + 轮次上限 + disarm 语义"上升为 L1/L7 可测契约。

## 4. 接口与契约

```go
// wf-schedule — sketch

type Timing interface{ isTiming() }

type AtTiming struct{ At time.Time }

func (AtTiming) isTiming() {}

type EveryTiming struct{ Secs uint64 } // Secs >= 60

func (EveryTiming) isTiming() {}

type CronTiming struct{ Expr, TZ string } // 5-field + tz

func (CronTiming) isTiming() {}

type DailyTiming struct{ /* .. */ }

func (DailyTiming) isTiming() {}

type WeeklyTiming struct{ /* .. */ }

func (WeeklyTiming) isTiming() {}

type DeliveryTarget interface{ isDeliveryTarget() }

type SessionTarget struct{ Session SessionID }

func (SessionTarget) isDeliveryTarget() {}

type NewSessionTarget struct{ Preset *string }

func (NewSessionTarget) isDeliveryTarget() {}

type GoalPhase int

const (
	GoalPhaseActive GoalPhase = iota
	GoalPhaseUserPaused
	GoalPhaseInfraPaused
	GoalPhaseBlocked
	GoalPhaseComplete
	GoalPhaseCleared
)

type GoalBlockReason struct {
	Code    string
	Message string
}

type GoalSnapshot struct {
	Objective     string
	Phase         GoalPhase
	BlockedReason *GoalBlockReason // 仅 Blocked 时非 nil
	MaxGoalRounds uint32
	RoundsStarted uint32
}

type GoalVerdict interface{ isGoalVerdict() }

type GoalVerdictComplete struct{ Evidence []string }

func (GoalVerdictComplete) isGoalVerdict() {}

type GoalVerdictBlocked struct{ Reason GoalBlockReason }

func (GoalVerdictBlocked) isGoalVerdict() {}

type GoalVerdictContinue struct{ NextSteps []string }

func (GoalVerdictContinue) isGoalVerdict() {}

type Scheduler interface {
	Schedule(ctx context.Context, timing Timing, prompt string, target DeliveryTarget) (ScheduleID, error) // WF5301/WF5302
	RunGoalRound(ctx context.Context, goal *GoalSnapshot, v GoalVerdict) error                              // WF5303/WF5304
	ResumeGoal(ctx context.Context, id GoalID) error                                                        // WF5306
}
```

```toml
[plugins.schedule.cron]
enable = true
default_ttl_days = 7
min_interval_secs = 60
goal_default_max_rounds = 64
blocked_after_rounds = 3     # 同一阻塞条件持续轮数下限
storage = "host"             # durable，进程重启保留
```

```json
{ "kind": "goal/change", "operation": "block", "goal": {
  "objective": "Migrate auth module", "phase": "blocked",
  "blocked_reason": { "code": "round-limit", "message": "reached 64 rounds without completion" },
  "max_goal_rounds": 64, "rounds_started": 64 } }
```

不变量：cron 规则与 goal 状态原子持久化，重启后可恢复；`Blocked` ⇔ `blocked_reason.is_some()`；`rounds_started <= max_goal_rounds`，达到即 `blocked/round-limit`；`resume/fork` 后未人工 resume 前不自动开新一轮；投递以普通消息入队，不绕过目标会话的审批/沙箱。

## 5. 验证方法

L1 校验规则解析、间隔下限、verdict 语义（continue/complete/blocked 字段约束）；L3 用假 provider + 可控时钟，断言 cron 到期只投递一次、投递到正确会话、重启后规则存活；L5 golden 固定一组 goal 状态迁移快照；L6 注入 provider 失败断言进入 `infra_paused`、注入"continue 满轮"断言 `blocked/round-limit`、注入"blocked 缺原因"断言 `WF5304`；L7 proptest 随机 verdict 序列断言轮次单调不越界、状态机无非法迁移。

## 6. 测试方案

- L1：`test_cron_parse_and_min_interval`、`test_verdict_semantics_continue_complete_blocked`、`test_blocked_requires_reason_wf5304`。
- L2（Scheduler conformance）：`test_scheduler_conformance_durable_across_restart`。
- L3：`test_cron_delivers_once_to_target_session`、`test_goal_round_advances_and_caps`。
- L4：`test_binary_schedule_list_and_goal_status`。
- L5：`test_golden_goal_state_transitions`。
- L6：`test_provider_failure_to_infra_paused`、`test_continue_at_cap_blocks_round_limit`。
- L7：`proptest_goal_rounds_monotonic_and_legal_transitions`。
- L8：`bench_scheduler_tick_overhead`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-403-01 | cron 规则持久化到 host，进程重启后仍按计划投递 | `TestDurableAcrossRestart` | ✅ |
| AC-403-02 | 到期投递到既有会话或新会话，最小间隔 60s，周期 TTL 生效 | `TestDeliversOnceAndAdvances`、`TestCronParseAndMinInterval` | ✅ |
| AC-403-03 | goal 状态机只允许 `active/user_paused/infra_paused/blocked/complete/cleared` 间合法迁移 | `TestIllegalTransitionRejected` | ✅ |
| AC-403-04 | `blocked` 必须携带非空 `blocked_reason{code,message}`，否则 `WF5304` | `TestBlockedRequiresReason` | ✅ |
| AC-403-05 | 自查循环 verdict 语义：`continue` 需 next_steps、`complete` 需 evidence、`blocked` 需 blocker | `TestVerdictSemantics` | ✅ |
| AC-403-06 | 达到 `max_goal_rounds` 时以 `blocked/round-limit` 结束，`rounds_started` 不越界 | `TestContinueAtCapBlocksRoundLimit` | ✅ |
| AC-403-07 | provider/持久化失败进入 `infra_paused`，resume/fork 后保持 disarmed 直至人工 resume | `TestInfraPauseDisarmsUntilResume` | ✅ |
| AC-403-08 | 调度 tick 的每回合固定开销 ≤ 阈值（落盘 `benchmarks/results/`） | `BenchmarkDueAtMax`、`benchmarks/results/2026-12-21-schedule.json`（256 规则 66µs） | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D2 确定/可恢复 | dsh schedule 持久化到 host、跨重启保留（`refs/deepseek-harness/packages/schedule/README.md:10`）；grok 周期任务 7 天 TTL（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/background.rs:435`） | 规则与 goal 状态原子持久化，重启可恢复；状态机迁移受 proptest 约束 |
| D2 goal 闭环 | dsh `blocked` 必带 code（`refs/deepseek-harness/docs/subsystems/goal.md:36`）、round-limit（`refs/deepseek-harness/packages/goal/goal-round-driver/README.md:53`）；grok 6 种 paused 原因但状态膨胀（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/agent.rs:349`） | 两态暂停 +必带 code 的 blocked，verdict 循环轮次上限，disarm 语义统一 |

参考中 schedule 与 goal 常分属不同包、暂停原因口径不一；wonderful 在一个 `Scheduler` 下统一 cron/job/goal，并把"blocked 必有原因 + 轮次上限"做成可测不变量，D2 才可整体为绿。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:264` — `/loop` 间隔语法。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:281` — `/goal` 证据审查完成。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/background.rs:435` — 周期任务 TTL 常量。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/agent.rs:349` — goal 状态枚举。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/agent.rs:363` — `Blocked` 携带 pause_message。
- `refs/deepseek-harness/packages/schedule/README.md:10` — durable、投递到会话/新会话、跨重启。
- `refs/deepseek-harness/docs/subsystems/schedule.md:5` — 七种时间种类。
- `refs/deepseek-harness/docs/subsystems/schedule.md:89` — 投递目标 session/new_once/new。
- `refs/deepseek-harness/docs/subsystems/goal.md:25` — GoalPhase。
- `refs/deepseek-harness/docs/subsystems/goal.md:36` — GoalBlockReason{code,message}。
- `refs/deepseek-harness/packages/goal/goal-round-driver/README.md:53` — round-limit blocker。
- `refs/deepseek-harness/packages/goal/tool-goal/README.md:48` — blockedAfterConsecutiveRounds 默认 3。
- `refs/deepseek-harness/.agents/notes/archived/feature/2026-07-19-fresh-agent-ralph-workflow-tool.md:34` — verdict continue/complete/blocked 校验。
- [unverified] — grok `/goal` 的 `plan_file`/`resume_status.json` 落盘细节：来自本机 pi-go 先验研究（§见 0404），未在 refs/grok-build 活动实现中逐行核实。

## 10. 风险与回滚

风险：持久化的 cron 若指向一个被删除/归档的会话，投递会失败——须在投递时重新校验目标并返回 `WF5302` 而非静默丢弃；goal 自查循环若无轮次/预算上限可能无限消耗 token；`infra_paused` 与 `user_paused` 的区分若判错会让用户在错误时机被迫手动 resume。回滚方式：`disable = ["schedule.cron"]`，定时/长跑退化为人工 `(re)run`，已持久化的规则保留在 host 但不再触发；不得以"后台守护进程偷偷续跑"作为回滚。后续项：goal 的 token/时长预算目前与轮次独立，待 #0201 TokenMeter 稳定后接线，使 `blocked/budget` 成为一等 code。


### 实现差异（2026-12-21）

- `Timing` 用单一结构 + `Kind` 表达；cron 支持 `*`、列表、区间、步长，最小间隔 60s。
- 规则与 goal 同存一个 `schedule.json`，每次变更原子写；`Due` 清理过期规则，`DeliverDue` 成功投递后才推进 `NextAt`（至少一次语义）。
- goal 轮次由调用方驱动 `Round(verdict)`；`blocked` 需连续 `blocked_after_rounds` 次同 code 才进入 blocked，`round-limit` 直接 blocked。
- 后台作业只保留 `Job` 记录结构，未接 shell 作业；cron daemon tick 循环未内置，Http/CLI 触发器记 `BF-0403-DAEMON`。

## 12. Dogfooding 修正（CLI 缺 remove）

`wf schedule` 只有 `add|list|tick`，而控制面目录里有 `schedule.remove`。已补 `Scheduler.Remove`（未知 id 返回 `WF5301`）与 `wf schedule remove <id>`，并有 CLI/单测覆盖。
