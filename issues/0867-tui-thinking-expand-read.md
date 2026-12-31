# 0867 — tui.thinking-expand-read: Ctrl+E 展开 thinking 并停止贴底以便阅读

> M10 — 继续对齐 Grok Build TUI（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0867 |
| 插件 id | `tui.thinking-expand-read` |
| 插件类型 (PluginKind) | TUI transcript |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0842, 0863, 0864 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 thinking 卡片与 `SetAllExpandedMsg`；零新依赖 |

## 1. 背景与目标 (Problem)

0863 接通推理流后，真实 215×59 PTY 只显示一行被截断的 `· thinking: …`。`Ctrl+O` 会同时展开 tool 与 thinking，Grok 则用 `Ctrl+E` 只切换 thinking。展开后若仍 follow-tail，长推理会被顶出视口。目标：`Ctrl+E` 只展开/折叠 thinking；展开时停止贴底，让尾部推理文本可见。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`Ctrl+E` 展开/折叠全部 thinking 块（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:65`）。手动展开且正在 follow-tail 时停止跟随，便于阅读（同文件 `:72-73`）。
- **本仓 0842**：`Ctrl+O` 展开全部 tool 与 thinking 卡。

小结：thinking 需要独立折叠键，并且展开后必须能读完被截断的尾部。

## 3. wonderful 的 SOTA 设计 (Design)

1. session 视图且 scrollback 聚焦时，`Ctrl+E` 切换所有 `EntryThinking` 的 `Expanded`，不改 tool 卡。prompt 聚焦时 `Ctrl+E` 仍跳到行尾。
2. 展开 thinking 时 `followTail=false`，并把视口停在 thinking 块附近。
3. 折叠 thinking 文本仍是单行 `· thinking: …`；展开后按宽度折行显示全文。
4. help 表增加 `Ctrl+E` 说明。

## 4. 接口与契约 (Interface & contracts)

```go
type SetThinkingExpandedMsg struct {
    SessionID string
    Expanded  bool
}
```

不变量：该消息不修改 `EntryToolCall.Expanded`。

## 5. 验证方法 (Verification)

- 单测：Ctrl+E 只翻转 thinking，tool 卡保持原状。
- PTY：假 provider 发出超长 reasoning，折叠时看不到尾标 `THINK_TAIL_OK`，Ctrl+E 后看得到。

## 6. 测试方案 (Test plan)

- L1：`TestCtrlETogglesThinkingWithoutTools`
- L4：`TestPTYE2EThinkingExpandRevealsTail`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0867-1 | Ctrl+E 只切换 thinking 展开状态 | `TestCtrlETogglesThinkingWithoutTools` | ✅ |
| AC-0867-2 | 215×59 与 40×20 PTY 展开后可见推理尾标 | `TestPTYE2EThinkingExpandRevealsTail` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对齐 Grok 的 thinking 独立折叠与“展开即停跟随”。0863 只让推理出现，本 issue 让长推理可读。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:65` — Ctrl+E thinking。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:72` — 展开后停止 follow-tail。
- 本机 215×59 live PTY 2026-12-31：折叠 thinking 行以 `…` 截断。

## 10. 风险与回滚 (Risks & rollback)

Ctrl+E 在部分编辑器里是其他功能。回滚：去掉 Ctrl+E，仍可用 Ctrl+O 展开全部卡片。
