# 0825 — tui.inline-diff: Inline diff（ACP diff 生产点 + DiffHunk 渲染）

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0825 |
| 插件 id | `tui.inline-diff` |
| 插件类型 (PluginKind) | Inline Diff View & Diff Source Seam |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0807, 0820, 0821 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | diff 库复用已有 `github.com/sergi/go-diff` v1.4.0（`diffmatchpatch`，已在 go.sum，MIT；或评估 bubbletea 使用的 `go-udiff`），绝不手写 diff 算法 |

## 1. 背景与目标

Agent 改了什么文件、删了哪几行、加了哪几行，是 coding agent TUI 最核心的信任来源。ACP 官方在 `tool_call` / `tool_call_update` 的 `content` 里定义了标准 diff 内容项：
`{"type":"diff", "path": "...", "oldText": "...", "newText": "..."}`。但当前我们的 `internal/wfacp/map.go` 只映射了纯文本与工具状态，
没有产出 `diff` content。本 issue 打通两端：server/协议侧生产标准 `diff` content（显式 seam），TUI 侧把它渲染为漂亮的 inline diff 卡片。

## 2. 参考实现剖析

- **grok-build**：专门 crate `xai-grok-pager-diff` 把 edit 工具输出转成 `DiffHunk`（`refs/grok-build/crates/codegen/xai-grok-pager-diff/src/lib.rs:1`–`:4`）。
  `DiffLine` 含 `text`、`lo`（旧行号）、`ln`（新行号）、`tag`（equal/insert/delete），`DiffHunk = Vec<DiffLine>`（同文件 `:12`–`:19`）。
  关键性能工程细节：上下文前后保留 3 行（`MAX_CONTEXT = 3`），**整文件 diff 在渲染线程上跑，超过 500ms 后 `similar` 会返回更粗但正确的 diff**
  （同文件 `:21`–`:25` 注释）——即给渲染侧 diff 设时间预算，避免大文件卡死 UI 线程！
  输入支持结构化的 `SearchReplaceEditDetail` 或普通前后文本（`lib.rs:3`–`:4`）。
- **pi**：TUI 内置组件渲染工具输出，diff 样式由主题控制颜色背景（增/删底色）。
- **claude-code-analysis**：edit 工具展示层用字符/行级 diff 高亮（04b 工具调用实现中的展示层），但紧密耦合其组件树。
- **deepseek-harness**：协议不传展示卡（`refs/deepseek-harness/packages/acp/acp/README.md:175`），但 ACP 标准 `diff` content item 本身就是跨 UI 的标准交换格式。

ACP 官方 `diff` content 规范（<https://agentclientprotocol.com/protocol/v1/tool-calls>，检索 2026-12-27）：
- 结构：`{"type":"diff", "path":"<绝对路径>", "oldText":"<原内容，新文件为 null>", "newText":"<新内容>"}`。
- `tool_call_update` 的非空 `content` 数组**整体替换**之前的 content 数组。

## 3. wonderful 的 SOTA 设计

1. **生产点（显式 seam，不解析 prompt 文本）**：
   - 在 0807 `TurnDriver` 的事件管道（server 侧 `EventHub` 或 `wfacp` 的 `MapEvent` 扩展层）中，当工具名为 `write` 或 `edit` 且开始执行/结束时，从**工具入参**构造前后文本：
     - `write`：`{path, content}`：读取/记录原文件内容（注意：优先在工具执行前的 guard/checkpoint 时刻读取 `oldText` 快照——或消费 0503 `wfrewind` checkpoint 快照 / 工具结果中已有的前后摘要；若工具结果未提供原文，用参数 `old_string`/`new_string` 构造片段 diff）。为确定且轻量，**本 issue 采用参数构造法**：`edit` 用 `{old_string, new_string}` 按行生成 hunk，`write` 用 `oldText = null`（新建或整体替换，若拿到旧文本则带上）与 `content`。
     - 在 `session/update` 的 `tool_call`/`tool_call_update` 里放入 `content: [{"type":"diff", "path":<绝对路径>, "oldText":..., "newText":...}]`（`rawInput`/`rawOutput` 同步保留）。这一步在 server 的事件映射 seam 中完成，纯函数 `ToolEventToDiffContent`。
2. **Diff 计算层（`tui/diffview`，纯函数）**：
   - 输入 `oldText`、`newText`，调选定的 diff 库生成行级变更，映射为 `[]DiffLine{OldNo int, NewNo int, Kind int8 (Equal/Add/Del), Text string}`，按前后 3 行上下文（`MAX_CONTEXT = 3`）合并相邻 hunk 并记录分隔符 `...`。
   - **执行预算保护**：diff 计算放到 `Cmd`（后台 goroutine）中异步执行并设 500ms context 超时（参考 Grok 500ms 预算思路），超时时返回「diff 过大，显示统计摘要 + 按钮查看全文」而不卡 UI 线程；完成的 diff 缓存进 `SessionModel` 的对应 `toolCallID` 卡片中，渲染时直接画缓存结果（渲染线程零 diff 计算）。
3. **TUI 渲染卡片**：
   - 卡片头：`path`（相对 `cwd` 显示）+ `+A -D` 统计（绿增红减）+ 折叠按钮；
   - hunk 行：两列行号（旧号/新号，delete 只显示旧号、add 只显示新号、equal 都显示）+ `+`/`-`/空格前缀 + 文本；增/删行用主题色底（`Theme` 增 `DiffAddBg`/`DiffDelBg` 字段）与前景色；
   - 超长 hunk（>40 行变更）默认显示前 20 行 + 「共 N 行变更，Tab 展开全部」，支持 hunk 间 `J`/`K`（或 `n`/`p`）跳转。

## 4. 接口与契约

```go
type DiffLineKind uint8
const (
    DiffEqual DiffLineKind = iota
    DiffAdd
    DiffDel
)
type DiffLine struct {
    OldNo int
    NewNo int
    Kind  DiffLineKind
    Text  string
}
type DiffCard struct {
    Path       string
    Hunks      [][]DiffLine
    Added      int
    Removed    int
    Computing  bool
    TimedOut   bool
    Expanded   bool
}
// 纯渲染：给定 DiffCard 和宽度输出不超宽的卡片行
func RenderDiffCard(c DiffCard, width int, theme Theme) []string
```

不变量：(1) `DiffAdd` 行号单调递增且 `OldNo==0`，`DiffDel` 行号 `NewNo==0`，`DiffEqual` 的 `OldNo` 与 `NewNo` 同步推进；
(2) 把所有 `Kind != DiffDel` 的文本按顺序拼回加上换行能还原 `newText` 的全部行（diff 可逆性不变量）；
(3) `Computing` 或 `TimedOut` 时 `RenderDiffCard` 立即返回占位行且不做任何 diff 计算；(4) 超宽 diff 行被安全截断不超框。

## 5. 验证方法

1. 可逆性与统计测试：生成 200 组随机文本对（含中文、空文件、无尾换行、全删全增），用 diff 库计算后断言删/增行计数等于统计值且重构文本逐字节等于 `newText`。
2. 上下文合并测试：两处相距 5 行的修改（上下文 3 行使 hunk 间隙 ≤6 行时按规则合并或保留 `...` 分隔符，规则写明：两处上下文重叠或相邻时合并为一个 hunk）断言 hunk 数与省略行位置正确。
3. 工具映射测试：给 `edit` 参数 `{path:"/ws/a.go", old_string:"a", new_string:"b"}` 调 `ToolEventToDiffContent` → 产出合法 ACP `diff` content JSON（path 绝对、oldText/newText 存在）并通过 0803 schema 校验。
4. 大文件超时测试：对两个 20 MB 差异文本运行带超时的 `ComputeDiffCmd`，断言在超时预算内返回 `TimedOut:true`（或完成标志）且 UI 渲染函数 < 2ms 返回。

## 6. 测试方案

- **L1 单测**：`TestDiffReconstructsNewTextAndCounts`、`TestDiffContextThreeLinesAndHunkMerge`、`TestToolEventToDiffContentProducesACPBlock`。
- **L5 golden**：`TestDiffCardGolden`。
- **L8 性能测试**：`TestLargeDiffDoesNotBlockRender`（超时预算测试 + 渲染耗时断言）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0825-1 | server/协议侧 `write`/`edit` 事件映射产出符合 ACP schema 的 `diff` content | `TestToolEventToDiffContentProducesACPBlock` | ⬜ |
| AC-0825-2 | diff 结果可逆还原 `newText`，增删计数与行号精确 | `TestDiffReconstructsNewTextAndCounts` | ⬜ |
| AC-0825-3 | 上下文 3 行合并规则与超宽 golden 一致 | `TestDiffContextThreeLinesAndHunkMerge`、`TestDiffCardGolden` | ⬜ |
| AC-0825-4 | 超大 diff 在后台计算且受时间预算保护，渲染函数立即返回不占满主循环 | `TestLargeDiffDoesNotBlockRender` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok `xai-grok-pager-diff` | wonderful（本 issue） |
|---|---|---|
| 数据交换 | 内部 Rust struct `DiffHunk` | 先落成 ACP 标准 `diff` content，跨 TUI/GUI/第三方客户端通用 |
| 性能保护 | 渲染线程 500ms 降级（`lib.rs:24`） | 进一步移出渲染线程到后台 Cmd + 缓存结果，渲染 O(可见行) |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager-diff/src/lib.rs:1` — diff 模块职责。
- `refs/grok-build/crates/codegen/xai-grok-pager-diff/src/lib.rs:12` — `DiffLine` 行号与 tag 结构。
- `refs/grok-build/crates/codegen/xai-grok-pager-diff/src/lib.rs:21` — 上下文 3 行与 500ms 预算。
- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— `diff` content item 字段与替换语义。
- 本仓库：`go.mod` 中已有 `github.com/sergi/go-diff v1.4.0`。

## 10. 风险与回滚

- 风险：参数构造法在 `edit` 失败时产生「假 diff」 → 只有在工具执行结果 `OK=true` 时才把最终 `diff` content 标为已应用（失败工具的卡片显示原输入 preview 但标记 `status: failed`，样式置灰）。
- 回滚：若不希望改 `internal/wfacp`，server 在 `EventHub` 转换层注入 `diff` content，不修改 headless 原有输出。
