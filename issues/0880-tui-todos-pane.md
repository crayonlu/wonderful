# 0880 — tui.todos-pane: Ctrl+T 打开当前会话 plan/todo 面板

> M10 — 对齐 Grok todos pane（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0880 |
| 插件 id | `tui.todos-pane` |
| 插件类型 (PluginKind) | TUI plan |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0826 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 transcript `EntryPlan`；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 用 Ctrl+T 切换 todos 面板。wonderful 会话里 Ctrl+T 无绑定。目标：Ctrl+T 打开面板，列出当前会话 plan 条目；没有 plan 时显示 `No plan`。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：Ctrl+T 切换 todos pane（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:257`）。
- **本仓**：plan 以 `EntryPlan` 进入 transcript（`tui/reducer/reducer.go:477`）。Dashboard Ctrl+T 是 pin，不改。

小结：会话级 todos 面板只读展示已有 plan 文本。

## 3. wonderful 的 SOTA 设计 (Design)

1. session 视图 Ctrl+T 切换 `todosOpen`。
2. 面板列出 `EntryPlan` 文本。
3. Esc 关闭。Dashboard Ctrl+T 行为不变。

## 4. 接口与契约 (Interface & contracts)

不变量：打开面板不发 prompt。

## 5. 验证方法 (Verification)

单测：注入 plan entry，Ctrl+T 后屏幕出现 plan 文本。

## 6. 测试方案 (Test plan)

- L1：`TestCtrlTOpensTodosPane`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0880-1 | 会话 Ctrl+T 打开 todos/plan 面板 | `TestCtrlTOpensTodosPane` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

plan 不应只埋在 transcript 滚动里，需要可开关的面板。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:257` — Ctrl+T todos。

## 10. 风险与回滚 (Risks & rollback)

与 dashboard pin 键冲突。仅 session 视图绑定。回滚：去掉面板。
