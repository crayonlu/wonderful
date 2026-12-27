# 0836 — tui.live-turn-control: 运行期实时 Steer、Follow-Up 排队与 Ctrl+X 中断

> M8 — Harness 全栈 SOTA 精修（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0836 |
| 插件 id | `tui.live-turn-control` |
| 插件类型 (PluginKind) | Live Turn Interaction Control |
| 里程碑 | M8 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0813, 0824, 0828 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 server 已落地的 `_com.wonderful/session/steer`、`_com.wonderful/session/follow_up` 与 `session/cancel`，不引新依赖 |

## 1. 背景与目标 (Problem)

`server/app/server.go:256` 早已提供 `_com.wonderful/session/steer`、`_com.wonderful/session/follow_up` 与 `session/cancel`，且 `tui/app/render_session.go:42` 的运行态横幅向用户承诺了 `Ctrl+X interrupt`。但目前 `tui/app/` 在父会话视图中：(1) 按 `Ctrl+X` 没有任何动作；(2) Agent 运行中按 `Enter` 提交输入直接发 `session/prompt` 而非实时 `steer`；(3) 没有排队 `follow_up` 的快捷键与视觉反馈。用户在 Agent 跑偏时无法及时纠偏或中断。

## 2. 参考实现剖析 (How the references do it)

- **pi / grok-build**：[unverified]（`refs/` 未 materialize；本仓 `issues/0102-engine-default.md` 与 `issues/0807-core-turn-driver.md` 已明确规定 `steer` 抢占当前 turn 下一步、`follow_up` 在当前 turn 结束后自动衔接、`interrupt` 立即中止当前 turn）。
- **本仓既有基础**：`server/app/rpc_session.go:280` 的 `rpcSteer` 已直接桥接 `drv.Steer` 与 `drv.FollowUp`；`tui/app/session_ctl.go:66` 已有 `cancelSession`。

小结：服务端协议和引擎控制面全部现成，补齐 TUI 运行态路由与视觉反馈即可达成完整的实时交互闭环。

## 3. wonderful 的 SOTA 设计 (Design)

1. **父会话 `Ctrl+X` 实时中断**：
   - 在会话详情页（无论 `CtxPrompt` 还是 `CtxScrollback`，只要无弹窗遮挡），当当前非子会话处于 `working` 状态时按 `Ctrl+X` → 立即调用 `session/cancel` 并显示提示 `Interrupting turn…`。
   - 子会话保持 `0830` 原有规则（仅在 `CanCancelSubagent` 为真时发 `session/cancel`）。
2. **运行态智能提交（Steer vs Follow-Up）**：
   - 当当前父会话 `Activity == "working"` 且输入不是 slash 命令时：
     - `Enter` → 调用 `_com.wonderful/session/steer {sessionId, text}`，在本地转录写入 `EntryNotice`（`steer: <text>`）并清空草稿（进历史）。
     - `Ctrl+J`（或 `/followup <text>`）→ 调用 `_com.wonderful/session/follow_up {sessionId, text}`，记录待执行 follow-up 计数并在 composer 上方显示清晰徽章 `↳ queued follow-up (<n>): <preview>`（turn 回到 `idle` 后自动清空队列徽章）。
   - 当会话非 `working`（`idle`/`completed`/`failed`）时，`Enter` 照常发 `session/prompt`。
   - Slash 命令（如 `/status`、`/compact`、`/theme`）即使在 `working` 期间仍优先走 `commands.ResolveSlashInput`，绝不误发 steer。
3. **运行态输入框占位提示**：
   - `working` 且草稿为空且聚焦时，占位提示自动切换为：`Type to steer live turn… (Enter steer · Ctrl+J follow-up · Ctrl+X interrupt)`。

## 4. 接口与契约 (Interface & contracts)

```go
// tui/app/session_ctl.go
func (m *Model) steerSession(sid, text string) tea.Cmd
func (m *Model) followUpSession(sid, text string) tea.Cmd
```

不变量：(1) `working` 态非 slash 的 `Enter` 必须发 `_com.wonderful/session/steer` 且 `session/prompt` 次数为 0；(2) `working` 态 `Ctrl+J` 发 `_com.wonderful/session/follow_up` 并显示排队徽章，回 `idle` 后清除；(3) `working` 态父会话 `Ctrl+X` 发 `session/cancel`；(4) 子会话永不发 `steer`/`follow_up`/`prompt`。

## 5. 验证方法 (Verification)

- 在 `tui/tests/app/` 用真实 length-prefixed JSON-RPC 假 server 验证运行态 `Enter`→`steer`、`Ctrl+J`→`follow_up`+徽章、`Ctrl+X`→`session/cancel`、运行态 slash 命令不误走 steer，以及子会话只读保护。

## 6. 测试方案 (Test plan)

- L1/L2：`TestAppWorkingSubmitSteersLiveTurn`、`TestAppWorkingCtrlJQueuesFollowUpWithBadge`、`TestAppWorkingCtrlXInterruptsParentSession`、`TestAppWorkingSlashDoesNotSteer`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0836-1 | 会话处于 `working` 时，非 slash 输入按 `Enter` 发送 `_com.wonderful/session/steer`（零 `session/prompt`）并写入 steer 提示 | `TestAppWorkingSubmitSteersLiveTurn` | ⬜ |
| AC-0836-2 | 会话处于 `working` 时，按 `Ctrl+J` 发送 `_com.wonderful/session/follow_up` 并渲染 queued follow-up 徽章，turn 结束回到 `idle` 时清除 | `TestAppWorkingCtrlJQueuesFollowUpWithBadge` | ⬜ |
| AC-0836-3 | 父会话 `working` 时在详情页按 `Ctrl+X` 发送 `session/cancel` 并提示 `Interrupting turn…`；子会话只读不变量不受破坏 | `TestAppWorkingCtrlXInterruptsParentSession` | ⬜ |
| AC-0836-4 | 会话 `working` 时占位提示切换为 steer/follow-up/interrupt 引导，且 `/cmd` 仍按 slash 解析而不误发 steer | `TestAppWorkingSlashDoesNotSteer` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 运行期锁死输入框或盲发 prompt | wonderful（本 issue） |
|---|---|---|
| 运行期操控性 | 只能干等或强杀进程 | `Enter` 实时 steer、`Ctrl+J` 排队 follow-up、`Ctrl+X` 精准中断，一气呵成 |

## 9. 溯源 (Sources & traceability)

- `server/app/server.go:256` — `_com.wonderful/session/steer` 与 `follow_up` 路由。
- `server/app/rpc_session.go:280` — `rpcSteer` 实现。
- `tui/app/render_session.go:42` — 运行态 `Ctrl+X interrupt` 横幅。
- `issues/0102-engine-default.md` — steer/follow-up/interrupt 引擎语义。
- [unverified] 未 materialize `refs/`，以上均溯源至本仓源码与已验收规格。

## 10. 风险与回滚 (Risks & rollback)

- 风险：部分终端将 `Ctrl+J` 当作换行 → 仅在 `working` 且草稿非空时触发 follow-up，同时保留 `Alt+Enter`/`Shift+Enter` 作为换行快捷键并支持 `/followup <text>` 兜底。
- 回滚：如服务端返回不支持 steer，错误信息通过 `overlayErrors` 清晰展示而不丢失用户草稿。
