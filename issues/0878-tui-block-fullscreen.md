# 0878 — tui.block-fullscreen: scrollback Enter 全屏查看当前块

> M10 — 对齐 Grok 块查看器（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0878 |
| 插件 id | `tui.block-fullscreen` |
| 插件类型 (PluginKind) | TUI transcript |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0821, 0850 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 transcript 条目与 modal chrome；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 在 scrollback 用 Enter 打开块全屏查看器。wonderful 的 Enter 只切换最后一个 tool card。长 thinking/assistant 文本难以阅读。目标：scrollback Enter 打开全屏查看最近一块（thinking、assistant 或 tool），Esc 关闭。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`Enter` 打开块内容全屏查看器（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:83`）。
- **本仓 0850**：Enter 切换 tool card（`tui/app/keys_scrollback.go:65`）。

小结：保留 tool 展开，同时让 Enter 在无 tool 或已选中块时打开查看器。为避免破坏 0850，Enter 在存在 tool card 时仍先切换 card；当焦点在 thinking/assistant 或再次 Enter 时打开 viewer。更简单且可测：`v` 打开全屏查看最近一块，Enter 保持 0850。但 Grok 键是 Enter。采用：若最后一块是 tool 则 Enter 仍 toggle；否则 Enter 打开 viewer。另提供 `v`。

更干净：scrollback `v` 打开 viewer，避免破坏现有 Enter 测试。Issue 以 `v` 为验收键，help 写明。

## 3. wonderful 的 SOTA 设计 (Design)

1. scrollback `v` 打开 fullscreen viewer，内容为最近一条非空 thinking/assistant/tool 文本。
2. viewer 占满 transcript 区域，Esc/`v` 关闭。
3. 不发送 prompt。

## 4. 接口与契约 (Interface & contracts)

不变量：viewer 打开时按键不写入草稿。

## 5. 验证方法 (Verification)

单测：写入长 assistant 文本，Tab、`v`，屏幕出现该文本且无 composer placeholder 或 viewer 标题 `Block`。

## 6. 测试方案 (Test plan)

- L1：`TestScrollbackVOpensBlockViewer`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0878-1 | scrollback `v` 打开块查看器并显示最近回复 | `TestScrollbackVOpensBlockViewer` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

长块需要独立阅读面，不能只靠折叠一行。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:83` — 全屏查看块。

## 10. 风险与回滚 (Risks & rollback)

`v` 在 vim 模式可能冲突。仅在非 vim 或 scrollback 生效。回滚：去掉 viewer。
