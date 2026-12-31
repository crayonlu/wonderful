# 0876 — tui.unknown-slash-guard: 未知 `/command` 不得发给模型

> M10 — slash 泄漏是真实缺陷（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0876 |
| 插件 id | `tui.unknown-slash-guard` |
| 插件类型 (PluginKind) | TUI commands |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | in-progress |
| depends-on | 0829 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `ResolveSlashInput`；零新依赖 |

## 1. 背景与目标 (Problem)

`ResolveSlashInput` 对未知 `/foo` 返回未处理，`submitPrompt` 把它当普通 prompt。2026-12-31 `/export` 修好前就是这样泄漏的。目标：以 `/` 开头且不是路径的输入若不是已知命令，显示 notice，不发 `session/prompt`。

## 2. 参考实现剖析 (How the references do it)

- **本仓 0829**：slash 只解析为 typed op 或本地 UI action（`tui/commands/commands.go:5-6`）。
- **0802 AC**：未知命令不得发给模型（`issues/deferred/0802-ui-commands.md`）。
- **grok-build**：命令菜单只执行已知命令（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:3`）。

小结：未知 slash 是用户命令错误，不是用户问题。

## 3. wonderful 的 SOTA 设计 (Design)

1. 若 trim 后以 `/` 开头、不含第二个 `/` 路径形态、且 `ResolveSlashInput` 未处理：notice `Unknown command`，清空或保留草稿均可，但不得 `session/prompt`。
2. `/usr/bin/env` 这类路径仍按 0829 不拦截。
3. 已知命令行为不变。

## 4. 接口与契约 (Interface & contracts)

不变量：`/not-a-real-command` 的 `session/prompt` 次数为 0。

## 5. 验证方法 (Verification)

单测提交 `/not-a-real-command`，断言无 prompt 且屏幕有 Unknown command。

## 6. 测试方案 (Test plan)

- L1：`TestUnknownSlashDoesNotPrompt`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0876-1 | 未知 `/command` 不发 prompt 并提示 Unknown command | `TestUnknownSlashDoesNotPrompt` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

命令错误不应消耗模型回合，也不应污染会话历史。

## 9. 溯源 (Sources & traceability)

- `tui/commands/commands.go:5-6` — slash 不得转发为 prompt。
- `tui/commands/commands.go:147-148` — 未知命令当前未处理。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:3` — `/` 打开命令菜单。

## 10. 风险与回滚 (Risks & rollback)

用户若想把 `/foo` 当普通文本发给模型，需要去掉开头斜杠。回滚：恢复未知 slash 当 prompt。
