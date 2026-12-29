# 0852 — tui.live-turn-cancel-and-queue-hints: 运行中 Ctrl+C 取消回合，队列可见且底栏提示 follow-up

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0852 |
| 插件 id | `tui.live-turn-cancel-and-queue-hints` |
| 插件类型 (PluginKind) | Live Turn Control Chrome |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | 0836, 0838, 0849 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 0836 steer/follow-up/interrupt 与 0838 Ctrl+C 阶梯；零新依赖 |

## 1. 背景与目标 (Problem)

Grok 在回合运行时：空草稿 `Ctrl+C` 取消当前 turn；非空草稿先清草稿（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:237`、`:251`）；底栏与 composer 提示 queue/cancel（同文件 `:305`–`:309`、`:467`）。`wf-tui` 已实现 Enter steer、Ctrl+J follow-up、Ctrl+X interrupt（0836），但运行中 `Ctrl+C` 仍走退出阶梯（`tui/app/ergonomics.go:80`–`:115`），用户按肌肉记忆取消回合却被询问是否退出。follow-up 只显示一条 `↳ queued follow-up` 徽章（`tui/app/render_session.go:50`–`:52`），多条队列不可见。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：运行中 `Ctrl+C` 取消 turn；非空草稿先清草稿再谈取消（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:237`）。`Esc` 在运行中**不**取消，只提示改用 Ctrl+C（同文件 `:227`）。运行中 plain Enter 默认 queue follow-up（同文件 `:309`）。composer 页脚在草稿非空时显示 `Enter:send` 或 `Enter:queue`（同文件 `:467`–`:468`）。`Ctrl+;` 打开 queue pane（同文件 `:254`）。
- **pi**：取消走 abort 信号，UI 提示 `[unverified]`。
- **claude-code-analysis**：Esc/Ctrl+C 常用于打断生成 `[unverified]`。
- **deepseek-harness**：取消属客户端 `[unverified]`。

小结：保留本仓 0836「Enter=steer、Ctrl+J=follow-up」语义（已交付且与引擎 steer 对齐），只把 **取消和弦** 与 **队列可见性** 补到 Grok 同级；不把 Enter 改回 queue，以免推翻 0836。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Ctrl+C 阶梯（修订 0838，仅会话且 parent working）**：
   - 有 overlay/modal/palette → 仍先关闭（0838 不变）。
   - 草稿非空 → 清草稿，notice `Draft cleared`，**不** arm quit。
   - 草稿空且 working → 调用与 Ctrl+X 相同的 `interruptWorkingTurn`，notice `Turn interrupted`，不退出。
   - idle 且草稿空 → 保持 0838 的 1.5s 二次 Ctrl+C 退出。
2. **Esc 运行中**：不 interrupt；若 prompt 聚焦则失焦到 scrollback（现状）；notice 可写 `Ctrl+C or Ctrl+X to interrupt`。Esc 永不退出进程。
3. **队列可见**：working 且 `followUps[sid]` 非空时，composer 上方列出最多 3 条 `↳ 1. <preview>`，超出显示 `+N more`。`/followup` 与 Ctrl+J 都写入同一队列。
4. **composer placeholder**：working 时保持 0836 文案，并与 0849 `SessionHints(working=true)` 一致。
5. 子会话：Ctrl+C 不向 child 发 prompt；有 cancel 能力时 Ctrl+C 等同 Ctrl+X cancel child，否则忽略。
6. 不改 server 协议。

## 4. 接口与契约 (Interface & contracts)

```go
func (m *Model) handleSafeCtrlC() tea.Cmd // working+empty draft => interrupt, not quit
func followUpQueueLines(items []string, width int) []string
```

不变量：(1) working + 空草稿 + 单次 Ctrl+C → 发出 `session/cancel`，进程仍在；(2) working + 非空草稿 + Ctrl+C → 草稿空且零 `session/cancel`；(3) idle + 空草稿 + 单次 Ctrl+C → 不退出；(4) 两条 follow-up 时屏幕同时出现两条 preview；(5) 0836 Enter steer 回归仍通过。

## 5. 验证方法 (Verification)

- 集成：working 会话发送 Ctrl+C，断言 cancel RPC 且无 Quit。
- 集成：working 时输入文字再 Ctrl+C，草稿空、无 cancel。
- 集成：连续两次 Ctrl+J，屏幕含两条 queued preview。
- 回归：`tui/tests/app/ergonomics_test.go` 的 idle Ctrl+C 阶梯；`live_control_test.go`。

## 6. 测试方案 (Test plan)

- L2：`TestAppWorkingCtrlCInterruptsTurnNotQuit`
- L2：`TestAppWorkingCtrlCClearsDraftFirst`
- L2：`TestAppFollowUpQueueListsPreviews`
- L2：既有 live-control 与 ergonomics 测试

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0852-1 | 回合运行且草稿为空时，单次 Ctrl+C 发出 `session/cancel` 且 TUI 不退出 | `TestAppWorkingCtrlCInterruptsTurnNotQuit` | ✅ |
| AC-0852-2 | 回合运行且草稿非空时，Ctrl+C 只清草稿，不 cancel、不退出 | `TestAppWorkingCtrlCClearsDraftFirst` | ✅ |
| AC-0852-3 | 两条 follow-up 排队时，composer 上方同时显示两条 preview | `TestAppFollowUpQueueListsPreviews` | ✅ |
| AC-0852-4 | idle 下 0838 二次 Ctrl+C 退出阶梯保持不变 | 既有 ergonomics Ctrl+C 测试 | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| 取消 | 运行中 Ctrl+C 走向退出 | 与 Grok 一样先清草稿再 cancel turn |
| 队列 | 一条徽章 | 最多 3 条可见 preview |
| 语义 | 已有 steer/follow-up | 保留 0836，不回退成只会 queue |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:227`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:237`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:251`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:309`
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:467`
- `tui/app/ergonomics.go:80` — Ctrl+C 目前不区分 working。
- `tui/app/live_control.go:12` — working placeholder。
- `tui/app/render_session.go:50` — 仅一条 follow-up badge。

## 10. 风险与回滚 (Risks & rollback)

- 风险：用户在 working 时想退出却先 cancel → 再按 Ctrl+C 且 turn 已停、草稿空时，回到 0838 退出阶梯。
- 风险：与 0849 同时改底栏 → 本 issue 不改 `shortcuts.Bar` 实现，只保证 working hint 所需状态正确。
- 回滚：恢复 `handleSafeCtrlC` 旧阶梯，队列退回单徽章。
