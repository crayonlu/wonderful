# 0822 — tui.dashboard-view: Agent Dashboard 列表视图（分组、折叠、pin、搜索）

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0822 |
| 插件 id | `tui.dashboard-view` |
| 插件类型 (PluginKind) | Dashboard List View |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0820 |
| blocks | 0823 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 0805 `Theme`/`textutil` 与 0820 roster 状态；不引新组件库（纯函数行布局器） |

## 1. 背景与目标

Dashboard 是 TUI 的「总控台」（对标 Grok Build 的 Agent Dashboard，用户明确说它的 dashboard 值得参考）。
它的职责是把 server 管理的**所有状态的 session**（等人、干活、空闲、未加载冷会话、完成、失败）一眼看清，
并支持快速过滤与聚焦。本 issue 定义纯函数列表视图（渲染什么、什么顺序、哪组折叠、长什么样）。

## 2. 参考实现剖析

- **grok-build**：`23-dashboard.md` 给出非常完整的视觉与列表行为规则：
  - 顶部 header 显示新 agent 将运行的 git branch 与工作目录，右侧是状态计数 chips（`Needs input` / `working` / `idle`）（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:42` 附近布局 ASCII 与 `:64`–`:67` 排序说明）；
  - 排序状态顺序为 `Needs input → Working → Idle → Inactive → Completed → Failed`，或按工作目录分组（`Ctrl+G`）（同文件 `:65`–`:68`）；
  - Pinned 行保持手动顺序，活动更新不顶乱它们（同文件 `:71`）；
  - 为保持 Idle 组清爽，只显示**最新 8 个**以及**最近 1 小时内**活跃的 Idle 会话，其余折叠为底部 `"N more"` 行（同文件 `:74`–`:78`）；
  - `Inactive` 组默认每次启动时折叠（同文件 `:137`）；搜索/过滤激活时暂停 Idle 折叠（同文件 `:78`）；
  - 状态字形区分：`⋅/:/⸬/⁙` 动画 spinner = Working，`●` 实心圆 = Needs input/Completed/Failed（黄/绿/红/琥珀色区分），`○` 空心圆 = Idle/Inactive（同文件 `:80`–`:86`）；
  - 顶部有 actions row：`+ New Agent`、`Open Previous`、worktree 开关，以及底部的 dispatch 输入框（同文件 `:58`–`:61` 区域）。
- **pi**：列表组件（如 SelectList）提供键盘导航与高亮选择（`refs/pi/packages/tui/README.md:14`），视图组件只负责 `render()`（`:12`）。
- **claude-code-analysis**：TUI 状态列表多以弹窗 overlay 展示（会话恢复 `/resume`），没有 Grok 这种持久多 session 总控台。
- **deepseek-harness**：展示分组与折叠完全属于 UI 展示策略（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：视图层只消费 `UiState.Roster` + 纯本地 `DashboardViewOptions`（分组模式、折叠集、过滤词、选中行、时间 `NowMs`），
「哪些行可见、按什么顺序」做成纯函数 `BuildDashboardRows`，方便用单测把 Grok 的每条折叠规则钉死。

## 3. wonderful 的 SOTA 设计

1. **纯函数行生成 `BuildDashboardRows`**：输入 `(roster []RosterEntry, opts DashboardViewOptions, nowMS int64)` → 输出 `[]Row`（`Row` 为 `SectionHeader | EntryRow | MoreRow` 联合）：
   - **分组模式**：
     - 按状态：Pin 区（`Pinned`，若有 pinned 行则置顶；支持置顶区也可并入各状态顶部——采用 Grok 的置顶块规则：Pinned 块单独在最上方，其余按 6 状态分组且分组内按 `lastChangeUnixMs` 倒序；`NeedsInput` 排在最前的非 pin 分组）；
     - 按工作目录（`Ctrl+G` 切换）：按 `cwd` 字典序/最近活跃排序分组，pinned 仍排最前。
   - **可见性/折叠规则（精确对齐 Grok）**：
     - `Inactive` 组在初始 `DashboardViewOptions` 中 `Collapsed: true`（展开后本次 TUI 会话内记忆）；
     - `Idle` 组：若非搜索且未关闭预览折叠规则，只显示「最近变更的 8 个」∪「`nowMS - lastChange <= 1h` 的」，其余折叠成一条 `MoreRow{Label: "N more", Count: n}`（选中按 `Enter`/`→` 展开，状态存入 options 直到过滤条件变化）；Idle 组的标题计数显示真实总数（含折叠部分）；
     - 只要过滤词非空或搜索模式开启，**暂停所有折叠**（所有匹配行全部可见，方便搜索命中）。
   - **排序稳定性**：除 pinned 手动顺序外，活动更新按 `lastChangeUnixMs` 排序但不重排 pinned 相对顺序。
2. **纯函数渲染 `RenderDashboard`**：header（cwd/git branch 左对齐 + 右侧 `● n awaiting · ⋮ n working · ○ n idle` 计数 chips）→ actions row → 列表区（选中行左侧 `▌` 或反色高亮，行内左 title、中 activity 摘要 `LastTurnSummary`、右相对时间如 `2m`/`1h`）→ 可选右侧/底部 peek 插槽 → 底部 dispatch 输入框 → footer 快捷键提示行（`↑/↓ select · Enter open · Ctrl+T pin · / search · ? help`）。
3. **搜索与过滤**：`Ctrl+/` 把输入框切为搜索模式（前缀变黄 `Search: `），输入内容实时对 `title`、`cwd`、`lastTurnSummary` 做大小写不敏感的子串/模糊过滤；过滤词同时支持状态前缀（如 `state:working`，可选增强）。

## 4. 接口与契约

```go
type Grouping int
const (
    GroupByState Grouping = iota
    GroupByDir
)
type DashboardViewOptions struct {
    Grouping        Grouping
    Filter          string
    SearchActive    bool
    CollapsedGroups map[string]bool
    ExpandedMore    map[string]bool // 默认 Idle 组折叠更多；展开后 key="idle"
    PinnedIDs       []string
    SelectedIndex   int // 指向 BuildDashboardRows 输出下标
    PreviewEnabled  bool
}
func BuildDashboardRows(roster []RosterEntry, opts DashboardViewOptions, nowMS int64) []Row // 纯函数
func RenderDashboard(m DashboardModel, width, height int, theme Theme, nowMS int64) string  // 纯函数
```

不变量：(1) 任意 `nowMS` 下 `BuildDashboardRows` 输出顺序满足 `NeedsInput` 非 pinned 组优先于 `Working` 优先于 `Idle`；
(2) `Inactive` 默认折叠且其可见行数为 0（只有 header）；展开后全部 Inactive 行可见；
(3) 过滤激活时可见行只包含匹配行且数量精确，无 `MoreRow`；(4) 任意宽度 ≥30 时每行不超宽。

## 5. 验证方法

1. 折叠规则测试矩阵：构造 15 个 Idle（其中 10 个 2 小时内、5 个 10 分钟前、3 个刚刚更新）与 4 个 Inactive，验证：
   - 初始 Idle 组可见条目 = 最新 8 个 ∪ 最近 1 小时内活跃者，且出现对应计数的 `MoreRow`，Idle header 计数为真实总数；
   - 开启过滤（如输入其中一个被折叠项的标题关键词）后折叠解除、该项立即可见；
   - 清空过滤后折叠恢复。
2. 分组排序测试：混合 6 种状态与 3 个 pinned（`Inactive` 也 pin）→ 断言 pinned 在最前，随后非 pin 严格按 `NeedsInput, Working, Idle, Inactive, Completed, Failed` 顺序排列。
3. 渲染 golden：固定时间 `nowMS` 与固定宽度 120 列/60 列渲染 dashboard（含 header chips、actions row、搜索模式高亮、选中行、spinner 符号或静态帧），断言 golden 一致且无颜色泄漏到纯文本（去 ANSI 后文本结构完整）。

## 6. 测试方案

- **L1 单测**：`TestBuildDashboardRowsGroupingOrderAndPinnedFirst`、`TestBuildDashboardRowsIdleFoldRule`、`TestBuildDashboardRowsInactiveCollapsedByDefault`、`TestBuildDashboardRowsFilterSuspendsFolding`。
- **L5 golden**：`TestDashboardViewGoldenWideAndNarrow`。
- **L7 property**：`TestProptestDashboardRowsNeverOverflowWidth`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0822-1 | 状态分组严格按 6 状态优先级排列，pinned 置顶且不受活动时间影响 | `TestBuildDashboardRowsGroupingOrderAndPinnedFirst` | ⬜ |
| AC-0822-2 | `Idle` 只显示最新 8 个与 1 小时内活跃项、其余折为 `N more` 且组计数为真值；`Inactive` 默认折叠 | `TestBuildDashboardRowsIdleFoldRule`、`TestBuildDashboardRowsInactiveCollapsedByDefault` | ⬜ |
| AC-0822-3 | 搜索/过滤激活时解除折叠且只显示匹配项 | `TestBuildDashboardRowsFilterSuspendsFolding` | ⬜ |
| AC-0822-4 | 宽/窄屏渲染结构含状态计数、actions row、dispatch 框，宽度不溢出且 golden 一致 | `TestDashboardViewGoldenWideAndNarrow`、`TestProptestDashboardRowsNeverOverflowWidth` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok dashboard 视图（命令式 widget） | wonderful（本 issue） |
|---|---|---|
| 折叠/排序逻辑 | 混在 widget 构建器里依赖当前时间 | 纯函数 `BuildDashboardRows(roster, opts, nowMS)` 100% 可单测 |
| 状态来源 | 本进程 app.agents 与外部 roster 手工拼 | 直接消费 server 统一 0812 roster，规则清晰 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:1` — Agent Dashboard 范围定义。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:65` — 6 状态排序与按目录分组。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:71` — pinned 保持手动顺序。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:75` — Idle 只留最新 8 个 + 1 小时内，其余折叠 `N more`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:78` — 过滤时暂停折叠。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:137` — Inactive 默认折叠。
- `refs/pi/packages/tui/README.md:14` — SelectList 等列表组件参考。

## 10. 风险与回滚

- 风险：选中行在被折叠或过滤消失后 `SelectedIndex` 越界 → `Reduce` 每次应用 `DashboardViewOptions` 变化后将 `SelectedIndex` clamp 到 `[0, len(rows)-1]`（空列表为 -1 表示无选中）。
- 回滚：纯视图包，开关 `PreviewEnabled` 控制预览面板独立布局。
