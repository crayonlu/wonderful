# 0855 — tui.glamour-markdown: 助手正文改用 charm.land/glamour/v2 缓存渲染，禁止继续手写 Markdown

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0855 |
| 插件 id | `tui.glamour-markdown` |
| 插件类型 (PluginKind) | Transcript Markdown Renderer |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0805, 0821, 0848 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 必须使用已决策的 `charm.land/glamour/v2` v2.1.0（ADR 0009 / docs/012）；禁止继续扩展手写 Markdown 解析 |

## 1. 背景与目标 (Problem)

ADR 0009 与 issue 0821 已规定助手 Markdown 用 `charm.land/glamour/v2` 按块缓存渲染。当前实现仍是手写 `styleInline`（`tui/app/render_markdown.go:20`–`:46`）：能去掉 `**` 和反引号，但斜体、链接、表格、围栏代码块背景都不完整。`tui/go.mod` 也还没有 glamour 直接依赖。目标：完成条目的 Markdown 走 glamour，按 `(entryID, width)` 缓存；0848 的“不露出标记字符”继续成立。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：scrollback 对 markdown 块做样式渲染，代码块有独立背景 `[unverified]`（本次未逐行核对 pager markdown renderer）。
- **pi**：TUI 内置 Markdown 组件（`refs/pi/packages/tui/README.md:14`）。
- **本仓决策**：`docs/adr/0009-tui-tech-stack-selection.md:23` 选用 `charm.land/glamour/v2` v2.1.0；`docs/012-library-decisions.md:103` 同样登记。`tui/tests/toolkit/toolkit_test.go:51` 禁止旧路径 `github.com/charmbracelet/glamour`。
- **deepseek-harness**：客户端渲染 markdown `[unverified]`。

小结：复用 glamour，不手写 CommonMark。

## 3. wonderful 的 SOTA 设计 (Design)

1. 新包 `tui/markdown`：`Render(src string, width int, th theme.Theme) []string`，内部 `charm.land/glamour/v2`，按主题选 dark/light style。
2. `tui/transcript` 对已完成的 assistant 文本条目调用该渲染并写入现有 `RenderCache`；宽度变化失效。
3. 流式中的最后一条 assistant 可继续用轻量路径，完成后再 glamour 一次。
4. 输出不得含成对 `**`、包裹代码的反引号、围栏 ``` 标记（对齐 0848）。
5. 斜体 `*em*`、链接文本、表格、围栏代码块必须可见为样式/结构，而不是原始标记。
6. `tui/go.mod` 增加 `charm.land/glamour/v2 v2.1.0`；`go-licenses`/`govulncheck` 若本机没有则在 WORKLOG 记录，但 `go.mod` 必须可 `go test`。
7. 禁止引入已废弃的 `github.com/charmbracelet/glamour`。

## 4. 接口与契约 (Interface & contracts)

```go
package markdown
func Render(src string, width int, th theme.Theme) []string
```

不变量：(1) `**bold**` 渲染后不含 `**`；(2) 围栏代码块渲染后不含 ```；(3) `*italic*` 渲染后不含包裹星号；(4) 同一 `(src,width,theme)` 第二次调用命中缓存；(5) `tui/` 不 import root/server。

## 5. 验证方法 (Verification)

- 单测：glamour 渲染 bold/italic/fence/table。
- 集成：assistant 条目屏幕不含标记。
- 回归：0848 `TestAppMarkdownHidesMarkers`。

## 6. 测试方案 (Test plan)

- L1：`TestMarkdownGlamourHidesMarkersAndRendersItalic`
- L1：`TestMarkdownGlamourCachesByWidth`
- L2：`TestAppMarkdownHidesFenceMarkers`
- L2：`TestAppMarkdownHidesMarkers`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0855-1 | `**bold**` 与 `` `code` `` 渲染后不含标记；`*italic*` 渲染后不含包裹星号 | `TestMarkdownGlamourHidesMarkersAndRendersItalic` | ✅ |
| AC-0855-2 | 同一宽度二次渲染命中缓存 | `TestMarkdownGlamourCachesByWidth` | ✅ |
| AC-0855-3 | 助手围栏代码块屏幕不含 ``` | `TestAppMarkdownHidesFenceMarkers` | ✅ |
| AC-0855-4 | 0848 Markdown 标记回归仍通过 | `TestAppMarkdownHidesMarkers` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| Markdown | 手写 inline 替换 | 复用 glamour/goldmark/chroma |
| 0821 契约 | 规格写了 glamour，代码没接 | 按 ADR 落地并缓存 |
| 代码块 | 几乎当纯文本 | 围栏隐藏且成块 |

## 9. 溯源 (Sources & traceability)

- `docs/adr/0009-tui-tech-stack-selection.md:23`
- `docs/012-library-decisions.md:103`
- `issues/0821-tui-transcript-view.md:42`
- `refs/pi/packages/tui/README.md:14`
- `tui/app/render_markdown.go:20` — 手写 styleInline。
- `tui/go.mod:7` — 尚无 glamour 直接依赖。
- `tui/tests/toolkit/toolkit_test.go:51` — 禁止旧 glamour 路径。

## 10. 风险与回滚 (Risks & rollback)

- 风险：glamour 改变行高，10k transcript bench 变慢 → 只渲染可见/完成条目并缓存。
- 风险：sumdb/proxy 失败 → 锁 ADR 已记录的传递版本。
- 回滚：恢复 `styleInline` 路径。
