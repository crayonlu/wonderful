# 0850 — tui.session-focus-and-turn-nav: Tab 切换焦点、Shift+方向键跳真实回合、半页滚动

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0850 |
| 插件 id | `tui.session-focus-and-turn-nav` |
| 插件类型 (PluginKind) | Session Focus & Scrollback Navigation |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0821, 0828, 0842, 0849 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `tui/keymap`、`tui/transcript` 高度索引；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 会话里 `Tab` 在 prompt 与 scrollback 之间切换焦点（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:94`–`:95`）；`Shift+Arrow` 跳到上/下一个 user prompt 回合（同文件 `:35`–`:36`）；`Ctrl+U`/`Ctrl+D` 半页滚动（同文件 `:45`–`:46`）。`wf-tui` 现状：Simple 模式 scrollback 的 `Tab` 展开**最后一张**工具卡（`tui/app/keys.go:184`–`:187`），不是焦点切换；`ActJumpPrevTurn` 被实现成 ±5 行（`tui/app/keys.go:233`–`:236`），不是回合边界；scrollback 没有半页滚动。长会话里用户无法按回合浏览，也无法用肌肉记忆切焦点。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：Simple 模式 `Shift+Arrow` 跳 turn；Vim 模式 `H`/`L` 同义（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:12`、`:35`–`:36`）。`Tab`：scrollback 聚焦 prompt，prompt 聚焦 scrollback（同文件 `:94`–`:95`）。`Ctrl+U`/`Ctrl+D` 半页（同文件 `:45`–`:46`）。`PageUp`/`PageDown` 在普通 prompt 聚焦时也滚会话且不改草稿（同文件 `:48`–`:50`）。`Ctrl+\` 开关 Dashboard（同文件 `:342`）。
- **pi**：焦点由 `TUI.setFocus` 管理（`refs/pi/packages/tui/README.md:41`）。
- **claude-code-analysis**：方向键滚 transcript，无公开 turn-jump 契约 `[unverified]`。
- **deepseek-harness**：键位属 UI（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：turn jump 必须按 `EntryUser` 边界计算目标 scrollTop，禁止再用固定 ±5 行冒充。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Tab 焦点**：会话视图、无弹层、无 slash/@ 面板时，`Tab` 在 `promptFocused` true/false 间切换。Simple 模式展开工具卡改到 scrollback 的 `Enter`（或保留现有点击/已选卡逻辑）；`Ctrl+O` 仍走 0842 全展开，不得改绑。
2. **真实回合跳转**：`transcript.TurnStarts(sm) []int` 返回每个 `EntryUser` 块的起始行号。`JumpTurn(sm, top, dir)` 把视口顶对齐到上/下一个 user 回合；没有更多回合时停在顶/底。`Shift+Up`/`Shift+Down` 与 Vim `H`/`L` 都走这条路径。
3. **半页滚动**：scrollback 聚焦时 `Ctrl+U` 上半页、`Ctrl+D` 下半页（高度 = viewport/2）。prompt 聚焦时 `Ctrl+U` 仍清行（既有 0828 契约，`tui/tests/uiconf/uiconf_test.go:221`）。
4. **PageUp/PageDown**：prompt 聚焦且 slash/@ 面板关闭时，翻页滚动 transcript，草稿不变（对标 grok `:48`–`:50`）。
5. **Ctrl+\\**：会话视图按 `Ctrl+\\` 回到 Dashboard（对标 grok `:342` 与 `23-dashboard.md:146`）。Dashboard 上已有的 `Ctrl+\\` 行为保持。
6. 帮助文案同步：Session 区写明 `Tab` 切焦点、`Shift+↑/↓` 跳回合。
7. 保留：0842 `Ctrl+F`/`Ctrl+O`、0836 `Ctrl+J` follow-up、0836 `Ctrl+X` interrupt。不把 Grok 的 `Ctrl+J` 滚一行搬过来，避免抢走 follow-up。

## 4. 接口与契约 (Interface & contracts)

```go
func TurnStarts(sm *reducer.SessionModel, width int, cache *RenderCache) []int
func JumpTurnTop(starts []int, top, dir, maxTop int) int
```

不变量：(1) Simple scrollback 按 `Tab` 后 `promptFocused==true`，再按 `Tab` 回到 false；(2) 含 3 个 user 回合的 transcript 上 `Shift+Up` 两次后视口顶部落在第一个 user 回合起始行（允许 ±0）；(3) prompt 聚焦 `Ctrl+U` 清空草稿；(4) scrollback `Ctrl+U` 不清草稿且 `scrollTop` 减少约半页；(5) 会话 `Ctrl+\\` 后 `View==Dashboard`。

## 5. 验证方法 (Verification)

- 单测：构造 3 个 user + 若干 assistant/tool 条目，断言 `TurnStarts` 与 `JumpTurnTop`。
- 集成：`app.Model` 发送 Tab / Shift+Up / Ctrl+U / Ctrl+D / PgUp / Ctrl+\\。
- 回归：`TestKeymapContextsAndModesExhaustive`、0842 power tools、0836 live control。

## 6. 测试方案 (Test plan)

- L1：`TestTranscriptTurnStartsAndJump`
- L2：`TestAppTabTogglesPromptAndScrollbackFocus`
- L2：`TestAppShiftArrowJumpsUserTurns`
- L2：`TestAppHalfPageAndPromptPageScroll`
- L2：`TestAppCtrlBackslashReturnsToDashboard`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0850-1 | `TurnStarts` 只含 user 回合起始行；`JumpTurnTop` 按方向跳到相邻回合 | `TestTranscriptTurnStartsAndJump` | ✅ |
| AC-0850-2 | 会话中 `Tab` 在 prompt 与 scrollback 间切换，不再误展开最后一张工具卡 | `TestAppTabTogglesPromptAndScrollbackFocus` | ✅ |
| AC-0850-3 | `Shift+Up`/`Shift+Down` 把视口对齐到相邻 user 回合，而不是 ±5 行 | `TestAppShiftArrowJumpsUserTurns` | ✅ |
| AC-0850-4 | scrollback `Ctrl+U`/`Ctrl+D` 半页滚动；prompt 聚焦时 `PgUp` 滚 transcript 且草稿不变 | `TestAppHalfPageAndPromptPageScroll` | ✅ |
| AC-0850-5 | 会话视图 `Ctrl+\\` 回到 Dashboard | `TestAppCtrlBackslashReturnsToDashboard` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| Tab | Simple 模式展开最后一张卡 | 与 Grok 一样切焦点 |
| 回合导航 | ±5 行假跳转 | 按 user prompt 边界对齐 |
| 半页/翻页 | 仅 PgUp/PgDn 在 scrollback | 半页 + prompt 聚焦也可翻页且不丢草稿 |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:35`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:45`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:48`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:94`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:342`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:146`
- `tui/app/keys.go:184` — Simple Tab 展开最后一张工具卡。
- `tui/app/keys.go:233` — PrevTurn 实现为 top-5。
- `tui/keymap/keymap.go:135` — Shift+Up 已映射 `ActJumpPrevTurn`。

## 10. 风险与回滚 (Risks & rollback)

- 风险：改变 Tab 语义会打破依赖“Tab 展开最后一张卡”的测试 → 同步改测试，Enter 在 scrollback 展开当前视口内最近工具卡。
- 风险：`Ctrl+D` 在部分终端是 EOF → 仅在 TUI raw mode 下解释为半页；无会话时忽略。
- 回滚：恢复 Tab 展开与 ±5 行跳转。
