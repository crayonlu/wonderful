# 0848 — tui.overlay-and-style-fidelity: 弹层清底、状态栏整行覆盖、隐藏注入上下文并收干净 Markdown 样式

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0848 |
| 插件 id | `tui.overlay-and-style-fidelity` |
| 插件类型 (PluginKind) | TUI Overlay, Status & Transcript Styling |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0821, 0828, 0829, 0846 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用既有 `textutil`、`theme`、lipgloss border；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-29 在真实 PTY（120×36，`COLORTERM=truecolor`）审查 `wf-tui` 后确认：颜色能出来，但叠层和样式会花屏。slash 面板标题变成 `/ commandsange for correctness`；`/theme` 变成 `wonderful-nightw context/token status`；会话底栏残留 `wsteview colors▏ press n for a new session`；用户气泡把 `<runtime-context>` 和 `## Skills` 注入块整段画出来；Markdown 仍露出 `**` 与反引号。根因是 overlay 只 `Truncate` 不铺满整宽、空行直接跳过，且 server 把 synthetic user 消息投影成了 `user_message_chunk`。

目标：任何弹层、状态栏、帮助层都不得露出上一帧文字；用户只看见自己的话；Markdown 显示样式本身。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / pi**：`[unverified]`（`refs/` 未 materialize）。通行做法是每一行写满终端宽度，弹层行不透明覆盖，状态栏整行重绘。
- **本仓实查**：`tui/app/render.go:113-147` overlay 只 `Truncate`；`overlayModal` 跳过空行；`textutil.Pad` 只补普通空格；`server/app/session_registry.go:396-404` 把所有 `ItemUser` 都投影成 `user_message_chunk`；`internal/wfdurable/view.go:61-69` 已标明 runtime-context 不是用户任务。

小结：显示层必须整行覆盖；投影层必须丢掉 synthetic user 消息。

## 3. wonderful 的 SOTA 设计 (Design)

1. **整行覆盖**：`overlayPalette` / `overlayModal` / `overlayErrors` / `overlayStatus` 写入的每一行都 `Pad` 到 `width`。弹层卡片行即使短于屏幕，也要用主题背景空格铺满，禁止透出底下 transcript。`overlayModal` 对卡片占用行即使内容为空也要清底。
2. **行尾清屏**：`renderScreen` 每一行在 Pad 之后追加 `CSI K`（`\x1b[K`），避免框架裁掉尾随空格后留下上一帧字形。Mono 同样追加，保证清底。
3. **边框底色**：`borderStyle` 在主题有 `Bg` 时同时设置 border/background，圆角框不再透明。
4. **隐藏注入块**：server 直播与 replay 都跳过 `message.IsSyntheticUser` 以及 `wfdurable.IsRuntimeContext` 的 user 消息。TUI 渲染 user 条目时再防御性剥掉 `<runtime-context>…</runtime-context>`、`<system-reminder>…</system-reminder>` 以及紧随其后的 `## Skills` 注入块。
5. **Markdown 标记**：标题去掉前导 `#`；`**bold**` 只保留粗体文字；`` `code` `` 只保留代码文字。列表标记可保留。
6. **Dashboard 摘要**：`LastTurnSummary` 先剥 Markdown 标记再单行展示。
7. **页眉计数**：只显示非零的 awaiting/working/idle 芯片；全零时不画 `0 awaiting`。

## 4. 接口与契约 (Interface & contracts)

```go
func overlayLine(dst string, width int) string // Pad+Truncate to width
func stripHarnessUserText(s string) string
func plainMarkdown(s string) string
```

不变量：(1) slash/picker/help 打开后，屏幕上不得出现卡片外的 transcript 残字拼进卡片内文；(2) 会话底栏不得出现 dashboard 的 `type a task or press n`；(3) 用户气泡不得出现 `<runtime-context>` 或 `## Skills`；(4) 助手正文不得出现成对 `**` 或包裹代码的反引号；(5) `tui/` 不 import `internal/` 或 `server/`。

## 5. 验证方法 (Verification)

- 集成：会话里写入长 transcript 后打开 `/`、`/theme`、`?`，断言卡片行不含底下原文。
- 集成：从 dashboard 进入会话后，底栏不含 `type a task or press n`。
- 单测/集成：replay 含 runtime-context 的 user chunk 时，屏幕只有用户原话。
- 单测：`**styled**` 与 `` `code` `` 渲染后不含标记字符。
- 真实 PTY：重复 2026-12-29 审查路径，slash/theme 卡片内文完整可读。

## 6. 测试方案 (Test plan)

- L2：`TestAppOverlayClearsUnderlyingTranscript`
- L2：`TestAppStatusLineClearsDashboardComposer`
- L2：`TestAppUserBubbleHidesRuntimeContext`
- L1/L2：`TestAppMarkdownHidesMarkers`
- L3：server 直播与 replay 过滤：`TestSyntheticUserMessagesAreNotProjected`
- L3：真实 PTY 目视/文本断言（实现后由验收重跑）

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0848-1 | 打开 slash 面板或 `/theme` 选择器时，卡片内文不含底下 transcript 残字 | `TestAppOverlayClearsUnderlyingTranscript` | ✅ |
| AC-0848-2 | 从 Dashboard 进入会话后，底栏不含 `type a task or press n` | `TestAppStatusLineClearsDashboardComposer` | ✅ |
| AC-0848-3 | 用户气泡不显示 `<runtime-context>` 与 `## Skills` 注入块 | `TestAppUserBubbleHidesRuntimeContext` | ✅ |
| AC-0848-4 | 助手 Markdown 渲染后不含成对 `**` 与包裹代码的反引号 | `TestAppMarkdownHidesMarkers` | ✅ |
| AC-0848-5 | server 直播与 replay 不把 synthetic user 消息投影为 `user_message_chunk` | `TestSyntheticUserMessagesAreNotProjected` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 审查时的现状 | wonderful（本 issue） |
|---|---|---|
| 弹层 | 卡片和 transcript 叠字 | 整行铺满并 CSI K 清底 |
| 用户气泡 | 画出 runtime-context / Skills | 直播与 replay 都跳过 synthetic user |
| Markdown | 上色但留下标记 | 只显示样式后的文字 |

## 9. 溯源 (Sources & traceability)

- `tui/app/render.go:113` — palette overlay 只 Truncate。
- `tui/app/render.go:144` — modal overlay 跳过空行且只 Truncate。
- `tui/textutil/textutil.go:32` — Pad 只补普通空格。
- `server/app/session_registry.go:396` — 所有 ItemUser 都投影为 user_message_chunk。
- `internal/wfdurable/view.go:61` — runtime-context 不是用户任务。
- `tui/app/render_markdown.go:31` — inline code 仍输出反引号。
- [unverified] 未 materialize `refs/`，问题来自 2026-12-29 真实 PTY 审查。

## 10. 风险与回滚 (Risks & rollback)

- 风险：`CSI K` 若被宽度计算算进去会挤版 → `textutil.Width` 必须忽略 ANSI，测试断言可见宽度仍等于终端宽。
- 风险：剥 Skills 块误伤用户自己写的 `## Skills` → 仅当该块紧跟 runtime-context / system-reminder，或整段匹配注入模板时才剥。
- 回滚：去掉 CSI K 与 synthetic 过滤即可回到审查前行为。
