# 0856 — tui.view-switch-clear: Dashboard 切到会话后不得残留上一帧的 roster 行

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0856 |
| 插件 id | `tui.view-switch-clear` |
| 插件类型 (PluginKind) | TUI Frame Clear |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0848, 0849, 0854 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `overlayBgLine` / `bgSpaces`；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-29 真实 PTY（120×36）用 `wf-tui --new` 启动后，会话页眉已经是 `wonderful / <sid>`，但正文第 6 行仍留着 Dashboard 的 `  <sid> ○ idle … now`。`app.Model.View()` 本身是干净的；残留来自 Bubble Tea 差量重绘：`finalizeScreen` 先用普通空格把空行垫到全宽，`overlayBgLine` 发现可见宽度已满就不再铺主题背景。无 SGR 的空格在差量渲染里不会覆盖上一帧字形。目标：每一行（含空行）都用不透明主题背景铺满，Dashboard→Session 切换后 PTY 上看不见 roster 残行。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：全屏 pager 每帧重绘当前 view，切换 dashboard/session 不留上一屏列表行 `[unverified]`（本次未逐行核对 ratatui buffer swap）。
- **pi**：CSI 2026 同步输出减少闪烁（`refs/pi/packages/tui/README.md:10`）。
- **本仓 0848**：已要求整行覆盖，但实现让 `finalizeScreen` 的普通空格垫宽短路了背景填充（`tui/app/render.go:48`–`:53`、`tui/app/chrome.go:210`–`:219`、`tui/app/render.go:23`–`:28`）。
- **deepseek-harness**：展示属 UI `[unverified]`。

小结：空行必须带主题背景，不能只靠无样式空格。

## 3. wonderful 的 SOTA 设计 (Design)

1. `overlayBgLine` 在计算填充前去掉行尾无样式空格（ANSI 安全），再 `bgSpaces` 铺到 `width`。已有主题背景的内容保持不变。
2. Mono / 无 Bg 主题仍用普通空格垫满，但必须覆盖到 `width`。
3. Dashboard→Session、Session→Dashboard、打开/关闭 slash 面板后，真实 PTY 不得出现上一视图的 roster 行或 `No active sessions`。
4. 0848 overlay 清底与 0854 boxed composer 回归保持通过。
5. Dashboard↔Session 切换时必须发 `tea.ClearScreen`。仅铺主题背景不够：2026-12-29 复测中空行已含 SGR，真实 PTY 仍残留 roster 行。

## 4. 接口与契约 (Interface & contracts)

```go
func overlayBgLine(th theme.Theme, dst string, width int) string
```

不变量：(1) 会话空行 `ansi.StringWidth==width` 且非 Mono 时含 SGR；(2) `--new` 进入会话后屏幕不含 `○ idle` 与相对时间 `now` 组成的 roster 行；(3) 0848 `TestAppOverlayClearsUnderlyingTranscript` 仍通过。

## 5. 验证方法 (Verification)

- 单测：会话空行含 SGR 背景。
- 真实 PTY：`--new` 后屏幕不含 dashboard roster 行。
- 回归：0848、0854。

## 6. 测试方案 (Test plan)

- L2：`TestAppSessionEmptyLinesUseThemeBackground`
- L2：`TestAppOverlayClearsUnderlyingTranscript`
- L3：真实 PTY `--new` 无 roster 残行

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0856-1 | 120×36 会话空行宽度为 120 且非 Mono 时含 SGR 背景 | `TestAppSessionEmptyLinesUseThemeBackground` | ✅ |
| AC-0856-2 | `--new` 真实 PTY 进入会话后不含 Dashboard roster 行（`○ idle` + `now`）；视图切换发出 `tea.ClearScreen` | 真实 PTY 文本断言 | ✅ |
| AC-0856-3 | 0848 弹层清底回归仍通过 | `TestAppOverlayClearsUnderlyingTranscript` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | PTY 现状 | wonderful（本 issue） |
|---|---|---|
| 视图切换 | 会话页残留 dashboard 行 | 空行也铺主题背景，差量重绘能盖住旧字形 |
| 0848 | 垫了宽但空行无 SGR | 去掉无样式尾空格再铺背景 |

## 9. 溯源 (Sources & traceability)

- `refs/pi/packages/tui/README.md:10`
- `tui/app/chrome.go:210` — `finalizeScreen` 用普通空格垫宽。
- `tui/app/render.go:23` — `overlayBgLine` 在宽度已满时不再铺背景。
- `tui/app/render.go:49` — 注释已承认无样式尾空格不能可靠清屏。
- `issues/0848-tui-overlay-and-style-fidelity.md` — 整行覆盖契约。

## 10. 风险与回滚 (Risks & rollback)

- 风险：剥尾空格误伤有意义的尾随空格 → 只剥无 SGR 的尾随空格，内容区样式保留。
- 回滚：恢复 `overlayBgLine` 旧逻辑。
