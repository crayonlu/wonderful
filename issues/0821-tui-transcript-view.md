# 0821 — tui.transcript-view: 会话详情转录视图与长历史虚拟滚动

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0821 |
| 插件 id | `tui.transcript-view` |
| 插件类型 (PluginKind) | Transcript & Scrollback View |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0820 |
| blocks | 0823, 0825, 0828 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | `charm.land/bubbletea/v2` v2.4.1 + `charm.land/lipgloss/v2` v2.1.1 + `charm.land/glamour/v2` v2.1.0（Markdown）；宽度复用 0805 `textutil` |

## 1. 背景与目标

会话详情视图是 TUI 用户停留时间最长的界面。它需要处理：流式文字连续追加时不闪屏、长会话有几千条历史时翻页不卡、
中文/代码块/工具卡片排版漂亮、用户往上翻看历史时新消息不打断阅读（回到最底部自动恢复跟随）。
pi 的组件化渲染与 Grok 的 scrollback 导航值得结合，但我们要求视图层是纯函数渲染 0820 的 `SessionModel`。

## 2. 参考实现剖析

- **pi**：组件 `Component` 只有 `render()` 等简洁接口（`refs/pi/packages/tui/README.md:12`），内置 `Markdown`、`ScrollView`、`Box` 等组件（同文件 `:14`）；
  支持 CSI 2026 同步输出消除闪屏（`refs/pi/packages/tui/README.md:10`）和 bracketed paste 大段粘贴折叠（`:11`）。
- **grok-build**：键位文档明确规定 Simple/Vim 模式导航规则：`Shift+Arrow` 跳 turn、`Ctrl+U/D` 半页翻、当 prompt 有焦点时 `PageUp/Down` 也滚屏且不动草稿，
  当补全菜单或 `@` 文件搜索打开时这些键**优先给下拉菜单使用**（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:9`–`:12` 与 `:48`–`:51`）。
- **claude-code-analysis**：REPL 渲染围绕消息列表与状态展示（`refs/claude-code-analysis/analysis/01-architecture-overview.md:216`）。
- **deepseek-harness**：展示卡属于 UI（`refs/deepseek-harness/packages/acp/acp/README.md:175`），工具结果 markdown/折叠卡片均由客户端决定。

小结：详情视图应做成「纯布局器：把 `SessionModel` 投影成高度已知的行块，再按视口矩形取片段」，天然支持大列表虚拟化与零闪烁。

## 3. wonderful 的 SOTA 设计

1. **两级视图层（纯函数）**：
   - `layoutTranscript(sm *SessionModel, width int, cache *RenderCache) []Line`：把每个 `Entry` 渲染为带样式行切片并缓存到 `cache[key(entryID, width)]`。
     对纯文本行高度直接算；只有当前正在流式增长的最后一个条目在每次 delta 后重新渲染，其余已完成条目不重算。
   - `renderViewport(lines []Line, top int, height int) string`：纯切片裁剪 `[top : min(top+height, len(lines))]`，复杂度 O(viewport 高度) 而非 O(总行数)。
     因此即使历史有 10,000 条工具卡片，一帧渲染只处理屏幕上的几十行。
2. **Markdown 缓存渲染**：已完成 assistant 文本条目用 `charm.land/glamour/v2` 渲染一次并缓存结果；活跃流式条目可先在代码块闭合处分段渲染（或仅在以 120ms 节流时重排），杜绝每个 token 都重排整篇长 Markdown。
3. **滚动与跟随语义**：
   - `FollowTail = true` 且新内容到达 → `top = max(0, totalHeight - height)` 吸底；
   - 用户滚轮上滚、按 `Up`/`PageUp`/`Ctrl+U` → `FollowTail = false` 并上移 `top`；滚回最底行 → `FollowTail = true`。
   - 选中文本/选中条目高亮不改变 `FollowTail` 判定。
4. **工具卡片排版**：标题行含图标/状态符号（`✓` completed、`✗` failed、`◌` running）、`title`（超宽用 0805 `Truncate` 截断）；输出默认折叠显示前 5 行 + `… (共 N 行，按 Tab 展开)`，`Ctrl+O` 或选中后 `Tab`/`Enter` 展开单条。
5. **键位上下文优先级**（严格对标 Grok 规则 `03-keyboard-shortcuts.md:48`–`:51`）：
   弹窗（审批/ask）打开 → 所有键给弹窗；slash/`@` 补全菜单打开 → `↑/↓`/`PageUp`/`Tab`/`Enter`/`Esc` 给补全菜单；
   输入框有焦点 → 普通字母输入到草稿，`PageUp`/`PageDown`/`Ctrl+U`/`Ctrl+D` 滚转录，其余导航键由详情视图处理；输入框无焦点 → 按 Simple/Vim 模式分发导航键。

## 4. 接口与契约

```go
// 纯渲染契约
type Viewport struct {
    Top       int
    FollowTail bool
    SelectedEntryID string
}
func LayoutTranscript(sm SessionModel, width int, cache RenderCache) []Line // 纯计算 + 只读缓存
func RenderDetail(m DetailModel, width, height int, theme Theme) string     // 纯函数，含顶部信息行与底部输入框/状态栏插槽
```

不变量：(1) 任意 `width >= 20`、`height >= 5` 下，渲染结果恰为 `height` 行，每行列宽 `<= width`；
(2) 已缓存条目的渲染结果在后续追加新条目后保持不变（前缀稳定，避免翻历史时抖动）；
(3) `FollowTail=false` 时新事件不改变 `Top` 值。

## 5. 验证方法

1. 视口裁剪基准与计数测试：构造 5,000 个条目的 `SessionModel`，测量从第 3000 条附近渲染 30 行视口时实际调用的条目排版函数次数 `<= 100`（证明虚拟化生效，不是全量重排）。
2. 前缀稳定测试：渲染前 N 个条目得到行序列 `L1`，再追加 20 个新条目重新排版，断言 `L1` 仍是新序列的严格前缀。
3. 跟随/吸底测试：模拟流式追加 100 行（`FollowTail=true` 保持最底可见），用户发 `PageUp` 后追加 50 行断言 `Top` 不变且未自动跳底；滚回底部后恢复跟随。
4. 多尺寸 golden：包含工具卡片（成功/失败/展开/折叠）、思考折叠块、长中文段落、代码块的 100×32 与 60×20 golden 快照。

## 6. 测试方案

- **L1 单测**：`TestTranscriptPrefixStabilityOnAppend`、`TestViewportFollowAndUnfollowOnScroll`、`TestToolCardCollapsesLongOutput`。
- **L5 golden**：`TestDetailViewGoldenSizes`。
- **L8 性能测试**：`TestVirtualViewportOnlyLaysOutVisibleWindow`（布局调用计数上限断言）与 `BenchmarkDetailViewRender10kEntries`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0821-1 | 已完成条目布局有前缀稳定性，新 delta 到达不重排已完成历史 | `TestTranscriptPrefixStabilityOnAppend` | ⬜ |
| AC-0821-2 | 上滚后新内容不抢滚屏位置（`Top` 不变），回到底部自动恢复 `FollowTail` | `TestViewportFollowAndUnfollowOnScroll` | ⬜ |
| AC-0821-3 | 10,000 条历史下只排版视口附近少量条目，长工具输出默认折叠 | `TestVirtualViewportOnlyLaysOutVisibleWindow`、`TestToolCardCollapsesLongOutput` | ⬜ |
| AC-0821-4 | 详情视图在 100 与 60 列宽度下每行宽度合规且渲染匹配 golden | `TestDetailViewGoldenSizes` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 传统 TUI 全量渲染 | wonderful（本 issue） |
|---|---|---|
| 大历史性能 | 每帧 O(N) 重排全量消息 | 已完成条目布局缓存 + 视口切片 O(可见行数) |
| 阅读稳定性 | 新消息把用户滚动位置顶飞 | `FollowTail` 与 `Top` 显式分离，行为可单测 |
| 键位冲突 | 补全菜单和翻页键抢键 | 弹窗 > 补全 > 输入框 > 导航的显式优先级表 |

## 9. 溯源

- `refs/pi/packages/tui/README.md:10` — CSI 2026 同步输出无闪烁渲染目标。
- `refs/pi/packages/tui/README.md:12` — `Component` 接口。
- `refs/pi/packages/tui/README.md:14` — 内置组件清单。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:9` — Simple/Vim 模式差异。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:48` — PageUp/Down 在补全打开时归补全菜单。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:216` — REPL 形态参考。

## 10. 风险与回滚

- 风险：glamour 在不同 `width` 下渲染高度计算慢 → 按 `(entryID, width)` 缓存；首次加载长历史时后台分片预排版并渲染占位（第一阶段只同步当前可见窗口，屏幕外条目用估算高度，实测行高后校正——首版直接只排版视口附近，不预排版全部）。
- 回滚：关闭缓存开关即可退回无缓存纯渲染（接口不变）。
