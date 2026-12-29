# 0854 — tui.boxed-composer: 全屏 TUI 使用 Grok 式圆角 boxed prompt，底边显示模型名

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0854 |
| 插件 id | `tui.boxed-composer` |
| 插件类型 (PluginKind) | Prompt Chrome |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0824, 0848, 0849 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 lipgloss rounded border 与 `theme.Theme`；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 全屏 TUI 的 composer 是圆角盒子：顶边 `╭─╮`、侧边 `│`、底边嵌入模型名（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/prompt_widget/mod.rs:180`–`:183`、`:3048`–`:3057`、`:3505`）。`wf-tui` 现在只有一行 `─` 分隔加 `›` 前缀（`tui/app/render_session.go:129`–`:136`），看起来像未完成的线框。目标：会话 composer 变成 boxed prompt，聚焦时边框用 accent，失焦用 muted，底边显示当前模型名；高度仍随草稿在 1..4 行增长；0848 整行清底不得回退。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`show_borders` 默认 true（`prompt_widget/mod.rs:180`–`:183`、`:234`）；绘制顶部分隔 `╭──────────╮`（`:3048`–`:3057`）；底边 caption 放模型名（`:3505`）。minimal 模式才关边框（`:182`）。
- **pi**：编辑器组件自带边框 `[unverified]`。
- **claude-code-analysis**：输入区有分隔 `[unverified]`。
- **deepseek-harness**：展示属 UI `[unverified]`。

小结：盒子是纯渲染，不改草稿模型；宽度不够时退回单行 composer，避免挤爆窄屏。

## 3. wonderful 的 SOTA 设计 (Design)

1. 会话视图 composer 渲染为：
   - 顶边 `╭` + `─` * (width-2) + `╮`
   - 1..4 行内容，左右 `│`，内容区仍用 `›` 前缀与现有换行/粘贴折叠
   - 底边 `╰` + 模型名 caption + `─` 填充 + `╯`；模型名为空则只画底边
2. 聚焦：边框 accent；失焦：muted。Mono 主题不输出颜色但仍画 box 字符。
3. 宽度 `< 8` 或高度不够放下盒子+shortcuts+status 时，回退到当前单行分隔 composer。
4. Dashboard dispatch/peek 输入保持现有样式，本 issue 只改会话 composer。
5. 视口高度计算必须扣掉盒子多出来的顶/底边，transcript 不得被 composer 盖住。
6. 颜色只来自 `theme.Theme`。

## 4. 接口与契约 (Interface & contracts)

```go
func renderBoxedComposer(th theme.Theme, width int, focused bool, model, body []string) []string
```

不变量：(1) 80 列会话屏幕出现 `╭` 与 `╰`；(2) 底边含当前 model id 或 `wonderful` 回退名；(3) 草稿 3 行时盒子内容区为 3 行；(4) 0848 overlay 测试仍通过。

## 5. 验证方法 (Verification)

- 单测/集成：渲染 80×24 会话，断言 box 字符、模型 caption、多行增高。
- 回归：0848、0849。

## 6. 测试方案 (Test plan)

- L2：`TestAppComposerIsBoxed`
- L2：`TestAppComposerShowsModelOnBottomEdge`
- L2：`TestAppComposerKeepsFourLineGrowth`
- L2：`TestAppOverlayClearsUnderlyingTranscript`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0854-1 | 会话 composer 出现圆角顶边 `╭` `╮` 与底边 `╰` `╯` | `TestAppComposerIsBoxed` | ✅ |
| AC-0854-2 | 盒子底边含当前模型名 | `TestAppComposerShowsModelOnBottomEdge` | ✅ |
| AC-0854-3 | 草稿从 1 行增到 4 行时盒子随之增高，第 5 行不再增高 | `TestAppComposerKeepsFourLineGrowth` | ✅ |
| AC-0854-4 | 0848 弹层清底回归仍通过 | `TestAppOverlayClearsUnderlyingTranscript` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| composer | 单行 `─` + `›` | 与 Grok 同级的 boxed prompt |
| 模型可见性 | 只在 status line | 底边 caption 再给一次 |
| 窄屏 | 无回退策略 | 宽度/高度不够时回退单行 |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/prompt_widget/mod.rs:180`
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/prompt_widget/mod.rs:234`
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/prompt_widget/mod.rs:3048`
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/prompt_widget/mod.rs:3505`
- `tui/app/render_session.go:129` — 当前单行分隔 composer。

## 10. 风险与回滚 (Risks & rollback)

- 风险：多两行挤掉 transcript → 高度不足时回退。
- 回滚：恢复 `renderComposerLines` 单行分隔。
