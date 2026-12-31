# 0881 — tui.raw-markdown-toggle: vim scrollback `r` 切换原始 Markdown

> M10 — 对齐 Grok raw markdown（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0881 |
| 插件 id | `tui.raw-markdown-toggle` |
| 插件类型 (PluginKind) | TUI transcript |
| 里程碑 | M10 |
| 优先级 | P2 |
| 状态 | in-progress |
| depends-on | 0855 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P2` |
| 复用 (reuse) | 复用 assistant 原文与 glamour 渲染开关；零新依赖 |

## 1. 背景与目标 (Problem)

Grok vim 模式 `r` 切换选中块的 raw markdown。wonderful 始终渲染 Markdown，无法查看源标记。目标：vim + scrollback 下 `r` 切换 `rawMarkdown`，开启后 assistant 显示未渲染原文。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：vim scrollback `r` 切换 raw markdown（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:66`）。
- **本仓 0855**：assistant 走 glamour。

小结：需要可逆的源文本视图。

## 3. wonderful 的 SOTA 设计 (Design)

1. 仅 vimMode 且 scrollback 聚焦时 `r` 切换 `rawMarkdown`。
2. `rawMarkdown=true` 时 assistant 行用原文，不走 glamour。
3. notice `Raw markdown on/off`。

## 4. 接口与契约 (Interface & contracts)

不变量：simple 模式 `r` 仍聚焦并插入。

## 5. 验证方法 (Verification)

单测：开启 vim，注入 `**bold**` 回复，scrollback `r` 后屏幕出现 `**bold**`。

## 6. 测试方案 (Test plan)

- L1：`TestVimRTogglesRawMarkdown`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0881-1 | vim scrollback `r` 后 assistant 显示原始 `**` 标记 | `TestVimRTogglesRawMarkdown` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

渲染后的文本无法核对模型原始 Markdown。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:66` — `r` raw markdown。

## 10. 风险与回滚 (Risks & rollback)

simple 模式误触。仅 vim 生效。回滚：去掉开关。
