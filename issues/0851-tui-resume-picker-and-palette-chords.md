# 0851 — tui.resume-picker-and-palette-chords: Ctrl+P 命令面板、Ctrl+R 恢复会话、/quit

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0851 |
| 插件 id | `tui.resume-picker-and-palette-chords` |
| 插件类型 (PluginKind) | Session Picker & Global TUI Chords |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0829, 0841, 0846, 0849 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 0841 `pickerModal` 与 `session/list`；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 用 `Ctrl+P` 打开命令面板、`Ctrl+R` 或 `/resume` 打开会话选择器、`/quit` 退出（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:247`、`:253`；`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:17`–`:19`、`:67`–`:69`）。`wf-tui` 只能靠输入 `/` 打开 slash 面板；恢复会话只有 CLI `--resume <id>`（`tui/cmd/wf-tui/main.go:62`）；没有 `/quit`。用户离开当前会话后无法在 TUI 内挑选历史会话。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`Ctrl+P` 或 `?` 打开命令面板（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:247`–`:248`）。`Ctrl+R` 打开 session picker，与 `/resume` 相同（同文件 `:253`；slash 文档 `:17`–`:19`）。`/quit` 别名 `/exit`（`:67`–`:69`）。`Ctrl+M` 在非 prompt 焦点时打开 model picker（`:249`）。
- **pi**：会话列表由 coding-agent TUI 提供 `[unverified]`（未在本次逐行核对 `packages/coding-agent`）。
- **claude-code-analysis**：`/resume` 为常见斜杠命令 `[unverified]`。
- **deepseek-harness**：会话选择属 UI `[unverified]`。

小结：picker 数据只来自已有 `session/list`（`server/app/rpc_session.go:541`–`:556`），选中后走已有 `session/load`，TUI 不读磁盘。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Ctrl+P**：Dashboard 与会话视图（无阻塞弹层）打开 slash 命令面板，等价于在空草稿输入 `/`。`?` 仍打开 0828 帮助层，不改成 Grok 的 `?`=palette，避免与现有帮助冲突。
2. **Ctrl+R 与 `/resume`**：调用 `session/list`，用现有 `pickerModal`（`Kind=resume`）列出 `sessionId` + title（无 title 则显示 id 前 8 位）。过滤走已有 fuzzy。Enter → `session/load` + 切入该会话详情。Esc 关闭。子会话不出现在列表。
3. **`/quit` `/exit`**：本地 UI 动作，走与二次 `Ctrl+C` 相同的退出路径（先 `Close` 再 `tea.Quit`），不向模型发送文本。
4. **Ctrl+M**：scrollback 聚焦时打开 `/model` picker（0841）；prompt 聚焦时不抢键（避免与终端 Enter 冲突，且本仓 prompt 已用 Alt+Enter 换行）。
5. 扩展 `commands.UIKind` 闭集：新增 `open_resume`、`quit_ui`。`/resume` 无参数打开 picker；`/resume <id>` 直接 load。
6. 帮助与 0849 底栏补充 `Ctrl+P` / `Ctrl+R`。
7. `tui/` 不 import `internal/` 或 `server/`。

## 4. 接口与契约 (Interface & contracts)

```go
const (
    UIKindOpenResume = "open_resume"
    UIKindQuitUI     = "quit_ui"
    pickerKindResume = "resume"
)
```

不变量：(1) `Ctrl+P` 后屏幕出现 `/ commands`；(2) `/resume` 打开的 picker 含 `session/list` 返回的 title；(3) 选中一项发出 `session/load` 且 `ActiveSessionID` 变为该 id；(4) `/quit` 使程序退出且不调用 `session/prompt`；(5) 未知 `/resume` 以外的路径如 `/usr/bin` 仍不当命令。

## 5. 验证方法 (Verification)

- 单测：`ResolveSlashInput("/resume")` → `open_resume`；`/quit` → `quit_ui`。
- 集成：假 transport 返回两条 session，打开 picker，Enter 后断言 load。
- 集成：`Ctrl+P` 打开面板；`Ctrl+R` 打开 resume picker。
- 回归：0846 combobox、0829 slash 路径不拦截。

## 6. 测试方案 (Test plan)

- L1：`TestResolveSlashResumeAndQuit`
- L2：`TestAppCtrlPOpensCommandPalette`
- L2：`TestAppResumePickerListsAndLoadsSession`
- L2：`TestAppQuitSlashExitsWithoutPrompt`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0851-1 | `/resume` 与 `/quit` 解析为本地 UI 动作，不映射到模型 prompt | `TestResolveSlashResumeAndQuit` | ✅ |
| AC-0851-2 | 会话或 Dashboard 按 `Ctrl+P` 打开 `/ commands` 面板 | `TestAppCtrlPOpensCommandPalette` | ✅ |
| AC-0851-3 | `Ctrl+R` 或 `/resume` 列出 `session/list` 会话，Enter 后 `session/load` 并进入该会话 | `TestAppResumePickerListsAndLoadsSession` | ✅ |
| AC-0851-4 | `/quit` 退出 TUI，且期间零次 `session/prompt` | `TestAppQuitSlashExitsWithoutPrompt` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| 命令面板 | 必须先键入 `/` | `Ctrl+P` 与 Grok 同和弦 |
| 恢复会话 | 仅 CLI `--resume id` | TUI 内 fuzzy picker + `session/list` |
| 退出 | 仅 Ctrl+C 阶梯 | 增加 `/quit` `/exit`，仍走安全 Close |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:247`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:253`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:17`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:67`
- `server/app/rpc_session.go:541` — `session/list` 返回 `sessions[]`。
- `tui/cmd/wf-tui/main.go:62` — 仅 CLI `--resume`。
- `tui/app/picker.go:26` — 已有 pickerModal 可复用。

## 10. 风险与回滚 (Risks & rollback)

- 风险：`Ctrl+R` 在部分终端是 reverse-i-search → TUI raw mode 下由应用处理；若终端吞键，`/resume` 仍可用。
- 风险：`session/list` 含 subagent → 过滤 `IsSubagent` / 有 parent 的行。
- 回滚：删除新 UIKind 与和弦处理。
