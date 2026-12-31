# 0882 — tui.plan-mode-cycle: Shift+Tab 切换 plan 模式

> M10 — 对齐 Grok 模式循环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0882 |
| 插件 id | `tui.plan-mode-cycle` |
| 插件类型 (PluginKind) | TUI plan |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0826, 0829 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `plan.enter` / 现有 plan 命令；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 在 prompt 聚焦时用 Shift+Tab 循环 Normal → Plan。wonderful 只能 `/plan <goal>`。目标：Shift+Tab 在会话 prompt 上切换 plan 模式，状态行或 notice 显示 `Plan`/`Normal`。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：Shift+Tab 循环模式（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:255`）。
- **本仓**：`/plan` 调用 `plan.enter`。

小结：快捷键应复用已有 plan op，不新造模式机。

## 3. wonderful 的 SOTA 设计 (Design)

1. prompt 聚焦且无 modal 时 Shift+Tab：若当前非 plan，调用 `plan.enter`（goal 可用 `continue`）；若已在 plan，notice `Normal mode` 并尝试退出（若无 exit op 则只切本地标记）。
2. 不把 Shift+Tab 写入草稿。
3. 若 server 无 `plan.enter`，notice unavailable。

## 4. 接口与契约 (Interface & contracts)

不变量：Shift+Tab 不发 `session/prompt`。

## 5. 验证方法 (Verification)

单测：Shift+Tab 发出 `plan.enter` op call。

## 6. 测试方案 (Test plan)

- L1：`TestShiftTabEntersPlanMode`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0882-1 | Shift+Tab 触发 plan.enter 且不发 prompt | `TestShiftTabEntersPlanMode` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

模式切换是高频动作，不应强迫用户记 `/plan`。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:255` — Shift+Tab。

## 10. 风险与回滚 (Risks & rollback)

Shift+Tab 在部分终端是反 Tab。仅 prompt 聚焦处理。回滚：去掉绑定。
