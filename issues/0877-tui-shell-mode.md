# 0877 — tui.shell-mode: 空 prompt 输入 `!` 进入 shell 模式

> M10 — 对齐 Grok shell mode（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0877 |
| 插件 id | `tui.shell-mode` |
| 插件类型 (PluginKind) | TUI prompt |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0824, 0854 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用现有 prompt 与 `session/prompt`；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 在空 prompt 输入 `!` 进入 shell 模式。wonderful 把 `!` 当普通字符。目标：空草稿输入 `!` 后 composer 显示 shell 提示，提交时把命令作为明确的 shell 请求发给会话，而不是普通闲聊。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：空 prompt 输入 `!` 进入 shell mode（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:263`）。
- **本仓**：`!` 走普通插入（`tui/app/editor.go`）。

小结：shell 模式是 prompt 状态，不是新协议。

## 3. wonderful 的 SOTA 设计 (Design)

1. 空且聚焦的 session prompt 输入 `!`：进入 `shellMode`，草稿保持为空，placeholder 变为 `Shell command…`。
2. Enter 提交时发送 `Run this shell command: <draft>` 或等价明确前缀，让模型走 shell 工具。
3. Esc 或提交后退出 shell mode。
4. 非空草稿中的 `!` 仍是普通字符。

## 4. 接口与契约 (Interface & contracts)

不变量：shell mode 下提交的文本非空；退出后 placeholder 恢复。

## 5. 验证方法 (Verification)

单测：空 prompt `!` 后屏幕出现 Shell；提交发出的 prompt 含命令文本。

## 6. 测试方案 (Test plan)

- L1：`TestEmptyBangEntersShellMode`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0877-1 | 空 prompt `!` 进入 shell 模式，提交内容含命令 | `TestEmptyBangEntersShellMode` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对齐 Grok 的 shell 入口，避免 `!ls` 被当成普通聊天。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:263` — `!` shell mode。

## 10. 风险与回滚 (Risks & rollback)

误触 `!`。Esc 必须退出。回滚：去掉 shell mode。
