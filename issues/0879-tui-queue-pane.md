# 0879 — tui.queue-pane: Ctrl+; 打开 follow-up 队列面板

> M10 — 对齐 Grok 队列面板（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0879 |
| 插件 id | `tui.queue-pane` |
| 插件类型 (PluginKind) | TUI live turn |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0852 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `followUps` 队列；零新依赖 |

## 1. 背景与目标 (Problem)

0852 只在 composer 上方画最多 3 行预览。Grok 用 Ctrl+; 打开队列面板。目标：队列非空时 Ctrl+; 打开面板，列出全部 queued follow-up，Esc 关闭。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：Ctrl+; 切换 prompt queue pane（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:254`）。
- **本仓 0852**：仅预览行（`tui/app/live_control.go:82-101`）。

小结：深队列需要完整列表。

## 3. wonderful 的 SOTA 设计 (Design)

1. Ctrl+; 在队列非空时切换 `queueOpen`。
2. 面板标题 `Follow-up queue`，逐条显示全文截断。
3. 队列为空时 notice `No queued follow-up`。

## 4. 接口与契约 (Interface & contracts)

不变量：打开面板不发送 steer/prompt。

## 5. 验证方法 (Verification)

单测：working 会话 Ctrl+J 入队两条，Ctrl+; 后面板含两条文本。

## 6. 测试方案 (Test plan)

- L1：`TestCtrlSemicolonOpensQueuePane`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0879-1 | 队列非空时 Ctrl+; 打开面板并列出条目 | `TestCtrlSemicolonOpensQueuePane` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

队列超过 3 条时预览不够，面板才能核对将要发送的 follow-up。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:254` — Ctrl+; 队列面板。

## 10. 风险与回滚 (Risks & rollback)

部分终端吞掉 Ctrl+;。可同时接受 Ctrl+'。回滚：去掉面板。
