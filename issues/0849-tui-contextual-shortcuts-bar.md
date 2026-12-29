# 0849 — tui.contextual-shortcuts-bar: 按焦点与运行态切换的底部快捷键栏

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0849 |
| 插件 id | `tui.contextual-shortcuts-bar` |
| 插件类型 (PluginKind) | TUI Chrome & Discoverability |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0828, 0836, 0848 |
| blocks | 0850, 0851, 0852 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `tui/theme`、`tui/textutil`；零新依赖 |

## 1. 背景与目标 (Problem)

Grok Build 在 TUI 最底行绘制上下文快捷键栏：焦点在 scrollback 还是 prompt、回合是否在跑、当前打开的是 dashboard / 弹层，提示都会变（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:405`–`:410`）。`wf-tui` 目前只有 Dashboard 底栏写死一句 `dashboardFooterHints`（`tui/app/render.go:77`、`tui/app/render_dashboard.go:39`）；会话视图最后一行被 `overlayStatus` 画成 status line + theme tag，用户看不见 `Tab`/`Esc`/`Ctrl+X`/`?`。目标：任何主视图底栏都给出当前状态下最相关的键位，窄屏按优先级截断且永不画出残字。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：快捷键栏是独立 widget，hint 带 keys/label/pinned（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/shortcuts_bar.rs:17`–`:33`）；dashboard 底栏复用同一套 `Key:label` + ` │ ` 分隔（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/render.rs:2590`、`:2632`）。文档规定提示随 pane 焦点、是否 running、选中条目类型变化（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:405`–`:410`）。详情视图明确写出 `Ctrl+\: back to dashboard`（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:146`–`:147`）。
- **pi**：组件自己渲染，没有统一的上下文 hint 栏（`refs/pi/packages/tui/README.md:12`）。
- **claude-code-analysis**：REPL 底部有模式提示，但与闭源组件耦合，无法逐行核对 `[unverified]`。
- **deepseek-harness**：展示层由客户端决定（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：hint 必须是纯函数 `Hints(view, focus, working, overlay) []Hint`，渲染只负责按宽度拼接与截断。

## 3. wonderful 的 SOTA 设计 (Design)

1. 新包 `tui/shortcuts`：`Hint{Keys, Label string; Pinned bool}`，`Bar(hints []Hint, width int) string`。分隔符 ` · `；pinned hint 永不丢；其余从右往左丢到可见宽度 ≤ width。
2. `SessionHints(promptFocused, working, child, vim bool) []Hint`：
   - prompt 聚焦且 idle：`Enter:send` · `Alt+Enter:newline` · `Tab:scrollback` · `/:commands` · `?:help`
   - prompt 聚焦且 working：`Enter:steer` · `Ctrl+J:follow-up` · `Ctrl+X:interrupt` · `Tab:scrollback`
   - scrollback：`↑/↓:scroll` · `Shift+↑/↓:turn` · `Space:type` · `Tab:prompt` · `Esc:dashboard` · `?:help`（0850 将 Tab 改为切焦点，Enter 展开工具卡）
   - child：`Esc:parent` · `Ctrl+X:cancel`（无 cancel 能力则省略）
3. `DashboardHints() []Hint` 替换写死的 `dashboardFooterHints`，保留现有 `↑/↓ select · Enter open · n new · / search · Tab peek · ? help` 语义。
4. 弹层打开时底栏改为该弹层自己的键（help：`Esc:close`；picker：`↑/↓ · Enter · Esc`）。
5. 会话视图：status line 仍占 composer 下方一行；shortcuts bar 再占最底一行。高度不够（`< 8`）时 shortcuts bar 让位，status line 保留。
6. 全部颜色走 `theme.Theme` 的 `muted`/`accent`，禁止硬编码 ANSI。`tui/` 不 import `internal/` 或 `server/`。

## 4. 接口与契约 (Interface & contracts)

```go
package shortcuts
type Hint struct { Keys, Label string; Pinned bool }
func Bar(hints []Hint, width int) string
func SessionHints(promptFocused, working, child, vim bool) []Hint
func DashboardHints() []Hint
```

不变量：(1) `textutil.Width(Bar(...)) <= width`；(2) 会话 idle+prompt 底栏含 `Enter:send` 与 `?:help`；(3) working 底栏含 `Ctrl+X:interrupt` 且不含单独的 `Enter:send`；(4) Dashboard 底栏含 `? help`；(5) 打开 `?` 帮助后底栏含 `Esc`。

## 5. 验证方法 (Verification)

- 单测：窄宽 20 列时 pinned hint 仍在，总宽 ≤ 20。
- 集成：真实 `app.Model` 渲染 80×24，断言会话/Dashboard/帮助三种底栏文案。
- 回归：0848 overlay 测试仍绿；status line 仍整行覆盖。

## 6. 测试方案 (Test plan)

- L1：`TestShortcutsBarTruncatesUnpinnedFirst`
- L2：`TestAppSessionShortcutsBarReflectsFocusAndWorking`
- L2：`TestAppDashboardAndHelpShortcutsBar`
- L2：既有 `TestAppOverlayClearsUnderlyingTranscript`、`TestAppStatusLineClearsDashboardComposer`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0849-1 | 宽度不足时先丢非 pinned hint，输出可见宽度 ≤ width | `TestShortcutsBarTruncatesUnpinnedFirst` | ✅ |
| AC-0849-2 | 会话 idle 聚焦 prompt 的底栏含 `Enter:send`；working 含 `Ctrl+X:interrupt` | `TestAppSessionShortcutsBarReflectsFocusAndWorking` | ✅ |
| AC-0849-3 | Dashboard 底栏含 `? help`；打开帮助后底栏含 `Esc` | `TestAppDashboardAndHelpShortcutsBar` | ✅ |
| AC-0849-4 | 0848 弹层清底与 status 覆盖回归仍通过 | `TestAppOverlayClearsUnderlyingTranscript` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| 发现性 | 会话底栏只有 status/theme | 与 Grok 一样按焦点/运行态切换 hint |
| 窄屏 | Dashboard 一句写死字符串 | pinned 优先 + 宽度硬上限 |
| 一致性 | Dashboard / 会话两套底栏逻辑 | 同一 `shortcuts.Bar` |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:405`
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/shortcuts_bar.rs:17`
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/render.rs:2632`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:146`
- `tui/app/render.go:77` — Dashboard 底栏占用 status 行。
- `tui/app/render_dashboard.go:39` — 写死 hint 字符串。
- `tui/app/render_session.go:62` — 会话最后一行为空，随后被 status overlay 覆盖。

## 10. 风险与回滚 (Risks & rollback)

- 风险：多占一行导致 10k transcript 视口高度变化 → 高度 `< 8` 时隐藏 shortcuts bar；bench 仍按 0832 预算。
- 风险：与 0850 同时改 `render_session.go` → 0850 只改键位与 turn jump，底栏文案以本 issue 的 `SessionHints` 为唯一来源。
- 回滚：去掉最底行，恢复空行 + 现有 `overlayStatus`。
