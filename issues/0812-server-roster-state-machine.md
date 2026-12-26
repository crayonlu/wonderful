# 0812 — server.roster: 全量 Session 注册表与 6 状态 roster 状态机

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0812 |
| 插件 id | `server.roster` |
| 插件类型 (PluginKind) | Session Registry & Roster Reducer |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0807, 0808, 0809, 0810 |
| blocks | 0813, 0822 |
| labels | `type:plugin`, `area:server`, `priority:P0` |
| 复用 (reuse) | 复用 `wfdurable.Manager`（已有 `List()`、`OpenDetached()`）与纯函数合并模式；不新引状态机库 |

## 1. 背景与目标

用户明确要「server 层对当前所有的状态的 session 进行管理」。server 不能只管理「正在跑的 turn」，
而要管理一个统一的全量 roster：正在跑的、等用户审批/回答的、空闲的、已完成的、失败的、以及躺在磁盘上还没加载进内存的冷会话。
所有客户端的 dashboard 看到这个 roster 的同一份实时投影，而不是各自查自己的子集。

## 2. 参考实现剖析

- **grok-build**：roster 活动状态 6 类：`Working`（turn 在跑）、`Idle`（驻留无 turn）、`NeedsInput`（权限/问题/plan 审批挂起）、`Dormant`（磁盘上有但未驻留）、`Completed`、`Dead`（`refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:21`–`:34`）。
  `RosterEntry` 含 `sessionId`、`title`、`cwd`、`isWorktree`、`modelId`、`reasoningEffort`、`yolo`、`activity`、`lastTurnSummary`、`resident`（是否在内存）、`lastChangeUnixMs`、`origin`（`roster.rs:48`–`:80`）。
  `merge_roster` 是纯函数：驻留行拥有实时状态并从 summary 补 title/last_active，`Working` 行保留「现在」时间戳，无驻留行的 summary 合并为 `Dormant`，排除 hidden/headless 会话（`roster.rs:99`–`:101`、`:137`–`:148`）。
  增量通知 `RosterChanged` 为 `{upserted: [...], removed: [ids]}`（`roster.rs:86`–`:93`）。
  另一个枚举在 pager 侧是 `NeedsInput(6) > Working(5) > Idle(3) > Inactive(2) > Completed(1) > Failed(0)` 优先级（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs:141`、`:169`）。
- **pi**：会话恢复靠列出 session 文件后 resume，单会话管理以进程内实例为主，跨进程 roster 需要依赖外部 leader。
- **claude-code-analysis**：session 持久化与 TUI 状态层分开（`refs/claude-code-analysis/analysis/01-architecture-overview.md:314`）。
- **deepseek-harness**：区分 session 空闲但 managed descendant 仍在运行（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`），对「Working 判定不能只看 turn 在不在跑」是直接参考。

小结：roster 状态应通过**单一纯函数 reducer + `merge_roster` 纯合并**计算，输入是引擎事件、交互注册表与磁盘摘要，输出是状态排序与增量通知，UI 只订阅渲染。

## 3. wonderful 的 SOTA 设计

1. **统一的 6 状态枚举（server 端单一定义，不在 client 各自猜）**：
   `needs_input` / `working` / `idle` / `inactive` / `completed` / `failed`（映射 Grok 的 `Dormant` 为客户端更直观的 `inactive` 并在契约里注明等价；或直接用 Grok 名字，契约测试统一锁定）。
2. **状态判定优先级（状态由证据决定，不靠猜测）**：
   - `needs_input`：存在未关闭的审批 ticket、未回答的 `ask_user` 或待批 plan（来自交互注册表 0814 的准确计数 > 0，**最高优先级**）。
   - `working`：session 有一个正在运行的 turn（`TurnDriver.State() == running`）**或者**有未结束的后台 shell job / 活跃 subagent（借用 dsh 与 Grok「有 live 后台工作仍算 Working」语义）。
   - `idle`：已加载进 server（`resident=true`）但没有上述两项，且没有终态标记（可接受新 prompt）。
   - `inactive`：磁盘上存在 durable session DB 但未加载进 server（`resident=false`）。
   - `completed` / `failed`：本进程显式完成或异常关闭的会话终态（记录 `stopReason` / 错误码）。
3. **纯合并函数 `MergeRoster`**：输入 `(resident []RuntimeSnapshot, disk []DurableSummary, interactions []PendingInteraction)` → 输出按 `(group_priority DESC, pinned 顺序, lastChangeUnixMs DESC, sessionID ASC)` 排序的 `[]RosterEntry`。
   排除子会话（subagent 会话只作为父会话的子项出现，不单独成顶层行，对齐 Grok dashboard `23-dashboard.md:1`–`:9`）与 hidden 会话。
4. **变更驱动推送**：roster 状态迁移唯一入口是 `Apply(event RosterEvent) (changes, removed)`，算出差分（按 sessionID 对比前后快照）后通过 EventHub 发 `_com.wonderful/roster/changed`（payload `{upserted:[], removed:[]}`，即 Grok `RosterChanged` 结构）。
   客户端不必全量轮询。roster 事件也写入 EventHub 的 seq 流，断线补拉可恢复。

## 4. 接口与契约

```go
type Activity string
const (
    ActNeedsInput Activity = "needs_input"
    ActWorking    Activity = "working"
    ActIdle       Activity = "idle"
    ActInactive   Activity = "inactive"
    ActCompleted  Activity = "completed"
    ActFailed     Activity = "failed"
)
type RosterEntry struct {
    SessionID         string `json:"sessionId"`
    Title             string `json:"title,omitempty"`
    Cwd               string `json:"cwd"`
    IsWorktree        bool   `json:"isWorktree"`
    ModelID           string `json:"modelId,omitempty"`
    Activity          Activity `json:"activity"`
    LastTurnSummary   string `json:"lastTurnSummary,omitempty"`
    Resident          bool   `json:"resident"`
    LastChangeUnixMS  int64  `json:"lastChangeUnixMs"`
    Pinned            bool   `json:"pinned"`
    Origin            string `json:"origin"` // "local"
}
type RosterChanged struct {
    Upserted []RosterEntry `json:"upserted"`
    Removed  []string      `json:"removed"`
}
func MergeRoster(entries []RosterEntry) []RosterEntry // 纯函数：分类优先级排序，不改字段语义
```

不变量：(1) `NeedsInput` 计数 > 0 时 `activity` 必为 `needs_input`（不被 `working` 覆盖）；(2) 每个非子 session 在 roster 中恰出现一次；
(3) `MergeRoster` 纯函数（同输入同输出，排序稳定幂等）；(4) 无变更时 `RosterChanged` 两个切片均为空且不发送通知。

## 5. 验证方法

1. 纯状态合并测试矩阵：构造各种 resident/disk/interaction 组合（Working + PendingApproval → 必须 `needs_input`；idle resident 无 turn → `idle`；仅磁盘有 → `inactive`），断言活动状态与排序。
2. 真实 server + fake provider 生命周期测试：发 prompt → roster 变 `working` 并广播 `roster/changed`；模型调 `ask_user` → 变 `needs_input`；回答后完成 → 回 `idle`/`completed`。
3. 幂等/去重 property：随机生成 500 条状态事件流打乱合法顺序（保持每 session 因果序），归并后集合与最终状态相等，无重复 sessionID。
4. 子会话排除测试：父 spawn 一个 subagent 后，roster 顶层只多父那一条（或保持父 1 条），不出现子 session 行。

## 6. 测试方案

- **L1 单测**：`TestMergeRosterPrioritiesAndPrecedence`、`TestMergeRosterResidentVsDiskDormant`、`TestRosterExcludesSubagentTopLevelRows`。
- **L3 集成**：`TestRosterFollowsRealTurnAndAskLifecycle`、`TestRosterChangedBroadcastOnlyOnDelta`。
- **L7 property**：`TestProptestRosterMergeDeterministicAndUnique`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0812-1 | 6 状态优先级 `needs_input > working > idle > inactive > completed > failed` 与判定规则全部通过矩阵断言 | `TestMergeRosterPrioritiesAndPrecedence` | ⬜ |
| AC-0812-2 | 磁盘未加载 session 正确合并为 `inactive`（`resident:false`），驻留 session 为 `resident:true` 且保留元数据 | `TestMergeRosterResidentVsDiskDormant` | ⬜ |
| AC-0812-3 | 真实 turn 与 ask_user 驱动状态变化并按变化推送 `roster/changed`（upserted/removed），无变化不推送 | `TestRosterFollowsRealTurnAndAskLifecycle`、`TestRosterChangedBroadcastOnlyOnDelta` | ⬜ |
| AC-0812-4 | 子会话不进入顶层 roster，合并函数纯幂等且同 sessionID 唯一 | `TestRosterExcludesSubagentTopLevelRows`、`TestProptestRosterMergeDeterministicAndUnique` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader roster | wonderful（本 issue） |
|---|---|---|
| 管理范围 | resident + disk summary 合并（`roster.rs:99`） | 同等合并 + 明确的 6 状态优先级与唯一 server 真源 |
| 判定正确性 | `NeedsInput` 由 agent 交互状态给出 | 由交互注册表 + TurnDriver + 后台 job 三路证据精确判定 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:21` — `RosterActivity` 6 状态枚举。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:48` — `RosterEntry` 字段定义。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:87` — `RosterChanged` 结构。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:99` — 纯函数 `merge_roster` 语义。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs:141` — RowState 分类。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs:169` — `group_priority` 排序优先级。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — descendant 活跃状态与 session 空闲关系。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:1` — dashboard 只列顶层会话、子代理归属父行。

## 10. 风险与回滚

- 风险：「后台 job 还在跑」信号取不到 → server 通过 Runtime 暴露的只读 `ActiveJobCount()` 查询（在 0807 Runtime 提供只读方法），不在 server 扫进程表猜测。
- 回滚：`_com.wonderful/roster/*` 是扩展方法，不支持该方法的客户端仍可用标准 `session/list`。
