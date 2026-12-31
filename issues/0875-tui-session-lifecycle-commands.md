# 0875 — tui.session-lifecycle-commands: `/fork` `/clone` `/delete` `/sessions` `/home`

> M10 — 补齐会话生命周期 slash（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0875 |
| 插件 id | `tui.session-lifecycle-commands` |
| 插件类型 (PluginKind) | TUI commands |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | in-progress |
| depends-on | 0829, 0851, 0874 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `session/delete`、resume/dashboard 切换；零新依赖 |

## 1. 背景与目标 (Problem)

`/fork` `/delete` 等未知 slash 会被当成 prompt 发给模型。Dashboard 已能删会话，但会话内没有 `/delete`。目标：这些命令走本地 UI/RPC，不泄漏给模型。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`/fork` 分支会话（`04-slash-commands.md:42`）；`/delete` 确认后删除（`:75-79`）；`/home` 回欢迎/仪表盘（`:71-73`）；`/sessions` 是 dashboard 别名（`:21-23`）。
- **本仓**：`deleteSession` 已调用 `session/delete`（`tui/app/session_ctl.go:95-99`）。

小结：命令面补齐，删除复用已有 RPC。

## 3. wonderful 的 SOTA 设计 (Design)

1. `/fork` 与 `/clone` 调用 `_com.wonderful/session/fork`，成功后按 `sessionCreatedMsg` 切换。
2. `/delete` 第一次提示再输入 `/delete` 或显示确认 notice；确认后 `session/delete`，回到 dashboard。
3. `/sessions` 别名 `/dashboard`；`/home` `/welcome` 回 dashboard；`/undo` 别名 `/rewind`；`/title` 别名 `/rename`。
4. 忙碌删除显示已有错误，不发 prompt。

## 4. 接口与契约 (Interface & contracts)

不变量：上述命令 `session/prompt` 调用次数不增加。

## 5. 验证方法 (Verification)

- 单测：`/delete` 发出 `session/delete`；`/sessions` 打开 dashboard；`/fork` 发出 fork RPC。
- PTY：`/delete` 不出现在 transcript 用户行。

## 6. 测试方案 (Test plan)

- L1：`TestSessionLifecycleCommandsDoNotPrompt`
- L4：`TestPTYE2EDeleteCommandDoesNotPrompt`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0875-1 | `/fork` `/delete` `/sessions` `/home` 不发 `session/prompt` | `TestSessionLifecycleCommandsDoNotPrompt` | ⬜ |
| AC-0875-2 | 真实 PTY `/delete` 不把命令写进用户 transcript | `TestPTYE2EDeleteCommandDoesNotPrompt` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

会话生命周期命令必须是 typed UI/RPC，不能变成模型输入。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:42` — `/fork`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:75` — `/delete`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:71` — `/home`。

## 10. 风险与回滚 (Risks & rollback)

误删会话。`/delete` 必须确认。回滚：移除这些 slash。
