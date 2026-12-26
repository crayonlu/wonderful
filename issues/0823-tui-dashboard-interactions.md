# 0823 — tui.dashboard-ux: Dashboard 预览面板、详情切换与 Esc 回退阶梯

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0823 |
| 插件 id | `tui.dashboard-ux` |
| 插件类型 (PluginKind) | Dashboard Interaction & Peek Controller |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0822, 0824 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 纯函数键盘/鼠标事件 reducer（输入抽象按键枚举），无新依赖 |

## 1. 背景与目标

Grok dashboard 用起来顺手，靠的不是列表本身，而是它的 **peek（预览）面板 + 详情切换 + Esc 阶梯回退 + 行级快捷键**。
如果按键规则不清楚（比如按 Esc 直接退出整个程序，或者输入草稿被 Esc 清掉），用户体验会非常糟糕。
本 issue 把这些交互规则做成纯函数状态机并逐条测试。

## 2. 参考实现剖析

- **grok-build**：`23-dashboard.md` 的键位表与交互说明给了一套完整闭环：
  - `↑/↓` 选择行（选择即打开 peek 预览），`Enter`（空回复时）打开选中 agent 的全屏详情视图（同文件 `:117`、`:114` 区域）；
  - peek 中可直接回复（`Enter` 发送回复到选中 agent，`Ctrl+S` 发送并打开全屏详情）和按 `1`–`9` 快速应答待处理权限/问题选项（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:119`）；
  - `Ctrl+R` 重命名、`Ctrl+T` pin/unpin（同文件 `:123`–`:124`）；
  - `Ctrl+X`：在运行中先取消 turn（不关闭会话）；在非运行状态（空闲/已完成）按下后进入 2 秒确认窗，第二次按下才真正删除会话（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:126` 与 `:154`–`:158`）；
  - `Esc` 回退阶梯（写得很明确）：**取消搜索 → 关闭 peek → 清除过滤 → 取消 dispatch 焦点 → 取消行选中 → 退出/返回**；并且 **Esc 绝不清空已输入的 dispatch 草稿**（清草稿用 `Ctrl+U`/`Ctrl+C`）（同文件 `:129`）；
  - `Ctrl+\` 从详情视图返回 dashboard 或退出 dashboard（同文件 `:131`）；详情视图里显示 `[Dashboard]` 按钮和 `‹ N/M ›` 在当前可见 agent 列表中循环切换位置提示（同文件 `:145`–`:149`）。
- **pi**：组件焦点由 `TUI.setFocus` 显式管理（`refs/pi/packages/tui/README.md:41`），快捷键按 `matchesKey` 判定（`:45`）。
- **claude-code-analysis**：REPL 中 Esc 常用于打断当前流式生成或关闭弹层，语义随上下文变化。
- **deepseek-harness**：交互展示层由客户端全权管理（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：把「当前焦点位置（FocusZone）」和「是否有打开的模态/peek/搜索」做成显式字段，Esc 就是一个纯函数 `handleEsc(state) (state, []Effect)`，不会写出一堆 if 补丁。

## 3. wonderful 的 SOTA 设计

1. **焦点模型 `FocusZone`**：`ZoneActions`（`+ New Agent` 等 actions row）、`ZoneList`（列表行选中态）、`ZoneDispatch`（底部输入框焦点）。
   `UiState` 附加 `PeekOpen bool`、`SearchActive bool`、`Filter string`、`DeleteArmedID string`、`DeleteArmedUntilMS int64`、`DetailIndexInGroup int`。
2. **选择即预览（Peek）**：
   - 在 `ZoneList` 中移动选中行时自动设 `PeekOpen = true`（`PreviewEnabled` 为 true 时；若关闭 preview，则 `↑/↓` 只高亮不显示 peek，符合 Grok 「关闭 preview 后须打开会话才能回复」规则 `23-dashboard.md:96`）。
   - Peek 内容来自该 session 在 `UiState.Sessions[id]` 的最近条目（纯本地缓存）或按需请求 `_com.wonderful/session/since_seq` 拉取尾部少量事件；显示活动行（`LastTurnSummary`）与最近的工具/文本尾部。
3. **打开详情与相邻循环**：
   - `Enter`（列表上、无 pending modal 且 peek 无未发送回复时）切换到 `ViewSession`（详情视图）并记录当前行在**可见列表**中的位置（`DashboardRowId`），显示 `‹ N/M ›`（仅当 M > 1 时）。
   - 详情视图中 `[` / `]`（或 `Ctrl+[` / `Ctrl+]`）在当前 dashboard 可见条目顺序中循环切换相邻 session（`overlay_cycle_order` 的思想：按屏幕可见顺序循环）。
   - 从详情视图按 `Esc` 或 `Ctrl+\`：回到 dashboard 原选中行（不退出 TUI，除非在 dashboard 且回退阶梯已走到最后）。
4. **Esc 回退阶梯（严格单步执行，一次按键只退一步）**：
   按优先级检查并只执行第一项匹配的（`23-dashboard.md:129` 顺序）：
   1) 若有打开的模态（如权限弹窗且按 Esc 表示拒绝时——注意 **dashboard 级 Esc 阶梯不用于权限拒绝以外的关闭**，权限弹窗有自己的 Esc = reject_once，由 0824 的模态优先层拦截；模态已拦则不会进入本函数）；
   2) `SearchActive` → 关闭搜索（清搜索输入词但保留已有 `Filter`？按 Grok：`Search:` 框是查询本身，关闭搜索即清查询，故 `Filter` 清空、搜索关闭）；
   3) `PeekOpen`（且非列表默认选中自动展开态，标记用户手动开过或当前在 ZoneList 有选中）→ 关闭 peek；
   4) `Filter != ""` → 清空 `Filter`；
   5) `FocusZone == ZoneDispatch`（有焦点）→ 切到 `ZoneActions`（取消输入框焦点），**保留 `Draft` 不变**；
   6) 有选中行（非 actions row）→ 取消行选中（回到 `+ New Agent`）；
   7) 若当前在详情视图 → 返回 dashboard（详情视图的 Esc 在普通非运行且非弹窗状态下回 dashboard，对齐 `Ctrl+\`）；若已在 dashboard 顶层 → 退出 TUI（或发 `session/cancel` 确认流程，退出只断开客户端，server 任务照跑）。
   - 不变量：**`Draft` 在任何 Esc 路径中都永不被清空**（测试专门覆盖）。
5. **行操作与删除安全**：
   - `Ctrl+T`：发 server 请求修改 pin（乐观更新本地 Pin 列表，失败回滚 toast）；`Ctrl+R`：弹出内联重命名输入（小输入框，Enter 发 `session/set_title`）；`Ctrl+G` 切换 `Grouping`。
   - `Ctrl+X`：若目标行状态为 `working` → 发 `session/cancel`（取消当前 turn，**不删除**）；若为 `needs_input` → 第一次提示需先处理或取消；否则（`idle/inactive/completed/failed`）→ 进入 armed 状态（记录 2 秒窗口时间戳），窗口内第二次 `Ctrl+X` 才发 `session/delete {confirm:true}`；其它按键立即取消 armed 状态（对齐 `23-dashboard.md:157`–`:159`）。

## 4. 接口与契约

```go
type FocusZone int
const (
    ZoneActions FocusZone = iota
    ZoneList
    ZoneDispatch
)
// handleDashboardKey 为纯函数（给定按键与时间戳 NowMS）
// 返回更新后的 UiState 与副作用列表（如 SendSessionCancel / SendSessionDelete / SendPrompt / SendSetTitle / QuitUI）
```

不变量：(1) `Esc` 任一路径执行后 `Draft` 字段字节不变；(2) 未 armed 或超 2 秒窗口的 `Ctrl+X` 在非运行行只设置 armed、不发 `Delete` effect；
(3) `working` 行按 `Ctrl+X` 只产生 `session/cancel` effect 绝不产生 `Delete`；(4) `Esc` 每次只退一级（测试覆盖 6 级连续 Esc 的精确状态序列）。

## 5. 验证方法

1. Esc 阶梯连续按键测试：构造处于 `SearchActive=true`、peek 打开、`Filter="abc"`、`Draft="重要草稿"`、`FocusZone=ZoneDispatch`、选中第 2 行的初始状态，连续按 6 次 `Esc`（最后退出步记 Quit effect）：
   断言第 1 次关搜索、第 2 次关 peek、第 3 次清 Filter、第 4 次输入框失焦（回 ZoneActions/取消焦点）、第 5 次取消行选中，且 6 次中 `Draft` 始终为 `"重要草稿"`。
2. 删除状态机测试：对 `idle` 行按一次 `Ctrl+X` → 无 `Delete` effect；1 秒后再按 → 产生 `Delete`；另测间隔 2.1 秒按第二次 → 不删除只重新 armed；模拟 30 秒内按任意其他键 → armed 取消。
3. working 行取消测试：对 `working` 行按 `Ctrl+X`（按 2 次）→ 只发 `session/cancel`，绝不发 `session/delete`。
4. 详情循环切换测试：可见列表含 3 个 agent，打开第 2 个（标题栏含 `2/3`），循环切换「下一个」到 3/3 再下一回到 1/3；按 `Ctrl+\` 回到 dashboard 且选中行对应同一 agent。

## 6. 测试方案

- **L1 单测**：`TestEscLadderSixStepsAndNeverClearsDraft`、`TestDeleteArmedWindowAndOtherKeyCancel`、`TestWorkingRowCtrlXOnlyCancelsTurn`、`TestDetailCycleFollowsVisibleOrder`。
- **L5 golden**：`TestDashboardWithPeekAndCheatsheetGolden`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0823-1 | Esc 严格按「搜索→peek→filter→焦点→取消选中→返回/退出」一次退一步，且草稿全程不变 | `TestEscLadderSixStepsAndNeverClearsDraft` | ⬜ |
| AC-0823-2 | 非运行行删除需 2 秒内二次确认，超时或按其他键取消确认 | `TestDeleteArmedWindowAndOtherKeyCancel` | ⬜ |
| AC-0823-3 | `working` 行 `Ctrl+X` 只取消 turn 绝不删除 session | `TestWorkingRowCtrlXOnlyCancelsTurn` | ⬜ |
| AC-0823-4 | 详情视图支持 `‹ N/M ›` 循环切换与 `Ctrl+\`/`Esc` 回到 dashboard 原选中位置 | `TestDetailCycleFollowsVisibleOrder` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok pager（命令式 dispatch） | wonderful（本 issue） |
|---|---|---|
| Esc 语义 | 文档规则复杂但逻辑分散在各处判断 | 集中一个纯函数阶梯，6 步顺序与「不动草稿」有 property 保障 |
| 删除安全 | 2s 双击窗口在 UI 定时器里 | 显式状态字段 + 注入时间戳，零时序脆弱测试 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:96` — 关闭 preview 后须打开会话才能回复/回答权限。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:119` — `1`–`9` 应答选项。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:123` — `Ctrl+R` 重命名。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:126` — `Ctrl+X` 取消/二次删除规则。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:129` — Esc 完整回退阶梯与不清草稿规则。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:154` — `Ctrl+X` 在 turn 运行与空闲时的区分。
- `refs/pi/packages/tui/README.md:41` — 显式焦点管理接口。

## 10. 风险与回滚

- 风险：权限弹窗的 `Esc`（reject）与 dashboard 的 `Esc`（回退）语义冲突 → 规定**任何打开的交互模态拥有输入最高优先级**，其 `Esc` 只处理模态自身（见 0824），绝不会落到 dashboard 阶梯。
- 回滚：dashboard 可作为 TUI 默认视图或退化为会话详情单视图配置（`ui.start_view`）。
