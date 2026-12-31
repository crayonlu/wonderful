# 0870 — tui.session-export: `/export` 把当前会话写成 Markdown 文件

> M10 — 继续对齐 Grok Build TUI（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0870 |
| 插件 id | `tui.session-export` |
| 插件类型 (PluginKind) | TUI session command |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0821, 0829 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用本地 transcript 条目与 `os.WriteFile`；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-31 真实 215×59 PTY 输入 `/export` 后，未知 slash 被当成普通 prompt 发给模型。Grok 的 `/export` 把会话写到文件或剪贴板。目标：`/export` 与 `/export <path>` 把当前会话写成 Markdown，不发给模型。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`/export` 把会话导出到文件或剪贴板（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:63`、`:65`）。
- **本仓 0829**：slash 只能解析为 typed op 或本地 UI action，不得泄漏为 prompt。
- **pi**：[unverified] 未核对其导出命令。

小结：导出是本地 UI 动作；默认路径必须可预测。

## 3. wonderful 的 SOTA 设计 (Design)

1. `/export` 写入 `<cwd>/wonderful-export.md`；`/export <path>` 写到指定路径，相对路径相对会话 cwd。
2. 文件内容按条目输出 `## User` / `## Assistant` / `## Thinking` / `## Tool`。
3. 成功 notice 含路径；失败 notice 含错误。
4. 命令进入 slash 菜单，不调用 `session/prompt`。

## 4. 接口与契约 (Interface & contracts)

不变量：导出文件权限 `0600`；空会话仍写出标题行。

## 5. 验证方法 (Verification)

- 单测：`/export` 写出含 assistant 文本的文件，且无 `session/prompt`。
- PTY：回合结束后 `/export`，工作区出现该文件。

## 6. 测试方案 (Test plan)

- L1：`TestExportWritesMarkdownWithoutPrompt`
- L4：`TestPTYE2EExportWritesFile`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0870-1 | `/export` 写出含回复的 Markdown 且不发 prompt | `TestExportWritesMarkdownWithoutPrompt` | ✅ |
| AC-0870-2 | 真实 PTY `/export` 在工作区生成文件 | `TestPTYE2EExportWritesFile` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

补上 Grok 已有、本仓会误发给模型的导出命令。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:63` — `/export`。
- `tui/commands/commands.go:5-6` — slash 不得转发为 prompt。
- 2026-12-31 215×59 PTY：`/export` 被当成用户消息。

## 10. 风险与回滚 (Risks & rollback)

导出可能覆盖已有文件。回滚：移除 `/export` 命令。
