# 0853 — tui.pty-chrome-defects: Esc 关闭 slash 面板须清空 `/` 草稿，空 prompt 的 `?` 打开帮助，`/quit` 必须退出

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0853 |
| 插件 id | `tui.pty-chrome-defects` |
| 插件类型 (PluginKind) | TUI Chrome Correctness |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0829, 0849, 0851 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用既有 palette / help / quit 路径；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-29 真实 PTY（120×36，`COLORTERM=truecolor`，`TERM=xterm-256color`）审查当前 `wf-tui`：快捷键栏、Ctrl+P、Ctrl+R、帮助层都能画出来，但有三处会让日常操作失败。(1) 输入 `/` 打开 slash 面板后按 Esc，面板关了，composer 仍显示 `› /▏`，下一次输入会变成 `/hello`；(2) 0849 底栏在聚焦空 prompt 时写着 `?:help`，但 `?` 在 prompt 焦点下会被当成普通字符；(3) 输入 `/quit` 再 Enter，真实 PTY 进程没有退出。目标：这三条在真实 PTY 与单测里都成立。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：slash/file dropdown 会先吃掉 Esc（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:100`）；关掉下拉后不应留下半截命令。Dashboard 上空草稿的裸 `?` 打开帮助（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:131`）。`/quit` 别名 `/exit` 退出应用（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:67`–`:69`）。
- **pi**：Esc 关闭补全，不把触发字符留给下一次编辑 `[unverified]`。
- **claude-code-analysis**：斜杠菜单 Esc 关闭 `[unverified]`。
- **deepseek-harness**：交互属 UI `[unverified]`。

小结：Esc 关闭 palette 必须同时丢掉“只为打开面板而键入”的 slash 草稿；帮助与退出必须在真实 PTY 可观察。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Esc 关闭 slash/@ 面板**：若当前草稿是打开该面板的触发文本（slash 面板：草稿匹配 `^/[^\\s]*$`；@ 面板：仅当本次面板由空/@token 打开），Esc 清空该触发草稿并关闭面板。若用户已经输入了带空格的参数（如 `/model `），Esc 只关面板、保留草稿。
2. **空 prompt 的 `?`**：会话视图、prompt 聚焦、草稿为空、无面板/弹层时，`?` 打开帮助层，不插入 `?`。草稿非空时 `?` 仍是普通字符。scrollback 聚焦时 `?` 继续打开帮助。
3. **`/quit` `/exit`**：真实 PTY 提交后进程退出码 0；不得把 `/quit` 发给 `session/prompt`。若 palette 过滤后 Enter，走 `applyPalette(..., execute=true)` → `submitPrompt` → `UIKindQuitUI`。
4. 不改 0838 idle 双 Ctrl+C 退出阶梯。

## 4. 接口与契约 (Interface & contracts)

```go
func slashPaletteTriggerDraft(draft string) bool // true for "/quit" / "/" / "/mod" 等无空白 slash 草稿
```

不变量：(1) `/` + Esc 后草稿为空且面板关闭；(2) 空 prompt 按 `?` 后屏幕含 `Keybindings`；(3) `/quit` + Enter 后 TUI 进程结束；(4) `hello?` 仍把 `?` 插入草稿。

## 5. 验证方法 (Verification)

- 单测：palette Esc 清草稿；空 `?` 开帮助；`/quit` 返回 quit cmd。
- 真实 PTY 120×36：重复上述三步。

## 6. 测试方案 (Test plan)

- L2：`TestAppSlashEscClearsTriggerDraft`
- L2：`TestAppEmptyPromptQuestionOpensHelp`
- L2：`TestAppQuitSlashExitsWithoutPrompt`（已有，须继续通过）
- L3：真实 PTY 复跑 `/` Esc、空 `?`、`/quit`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0853-1 | 输入 `/` 打开面板后 Esc，composer 草稿为空且面板关闭 | `TestAppSlashEscClearsTriggerDraft` | ✅ |
| AC-0853-2 | 会话空 prompt 聚焦时按 `?` 打开帮助，屏幕含 `Keybindings` | `TestAppEmptyPromptQuestionOpensHelp` | ✅ |
| AC-0853-3 | `/quit` 退出 TUI 且零次 `session/prompt` | `TestAppQuitSlashExitsWithoutPrompt` | ✅ |
| AC-0853-4 | 非空草稿中的 `?` 仍插入字符，不打开帮助 | `TestAppEmptyPromptQuestionOpensHelp` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | PTY 审查现状 | wonderful（本 issue） |
|---|---|---|
| Esc | 面板关了，草稿留下 `/` | 触发草稿一起清掉 |
| `?` | 底栏写 help，实际插入字符 | 空 prompt 打开帮助 |
| `/quit` | 单测通过，真实 PTY 未退出 | 单测 + PTY 都退出 |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:100`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:131`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:67`
- `tui/app/keys.go:109` — Esc 只 `closePalette()`，不清草稿。
- `tui/app/keys.go:199` — `?` 只在 scrollback 打开帮助。
- `tui/shortcuts/hints.go` — 聚焦 prompt 底栏含 `?:help`。

## 10. 风险与回滚 (Risks & rollback)

- 风险：用户想保留 `/` 再编辑 → 仅当草稿仍是无空白 slash 触发串时清空。
- 回滚：恢复 Esc 只关面板、prompt 下 `?` 一律插入。
