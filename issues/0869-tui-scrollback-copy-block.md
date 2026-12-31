# 0869 — tui.scrollback-copy-block: scrollback 聚焦时 `y` 复制最近回复

> M10 — 继续对齐 Grok Build TUI（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0869 |
| 插件 id | `tui.scrollback-copy-block` |
| 插件类型 (PluginKind) | TUI clipboard |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0842, 0850 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `/copy` 的 clipboard 写入；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 在 scrollback 聚焦时用 `y` 复制当前块。wonderful 只有 `/copy`，scrollback 下按 `y` 会把字母打进草稿或被忽略。目标：scrollback 聚焦时 `y` 复制最近一条非空 assistant 回复，并显示与 `/copy` 相同的 notice。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：scrollback 下 `y` 复制块内容到剪贴板（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:81`）。
- **本仓 0842**：`/copy` 已复制最近 assistant 回复。
- **pi**：[unverified] 未核对其复制键。

小结：复制必须能在不离开 scrollback、不改草稿的情况下完成。

## 3. wonderful 的 SOTA 设计 (Design)

1. `handleScrollbackKey` 在 session 且非 child 时，`y` 调用现有 `copyLastAssistant`。
2. prompt 聚焦时 `y` 仍插入草稿。
3. 无回复时 notice 为 `No assistant reply to copy`。

## 4. 接口与契约 (Interface & contracts)

不变量：`y` 不发送 `session/prompt`；草稿在 scrollback 复制后保持不变。

## 5. 验证方法 (Verification)

- 单测：scrollback `y` 调用注入的 CopyFunc，草稿不变。
- PTY：215×59 与 40×20 完成回后 Tab、`y`，屏幕出现 Copied notice。

## 6. 测试方案 (Test plan)

- L1：`TestScrollbackYCopiesLastAssistant`
- L4：`TestPTYE2EScrollbackCopyAtDesktopAndPhone`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0869-1 | scrollback `y` 复制最近回复且不改草稿 | `TestScrollbackYCopiesLastAssistant` | ✅ |
| AC-0869-2 | 215×59 与 40×20 PTY 上 Tab+`y` 出现复制结果 notice | `TestPTYE2EScrollbackCopyAtDesktopAndPhone` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对齐 Grok 的块复制键，并复用已验收的 clipboard 路径。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:81` — `y` 复制块。
- `tui/app/clipboard.go:44-70` — 现有 `/copy` 实现。

## 10. 风险与回滚 (Risks & rollback)

vim 模式下 `y` 也可能被当成复制。回滚：去掉 scrollback `y` 绑定。
