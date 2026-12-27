# 0844 — cs.wire-parity-and-lifecycle: Server↔TUI 全链路协议一致性、弹窗清场、长回合超时与会话恢复修复

> M9.5 — 全链路端到端审查与致命 Bug 清零（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0844 |
| 插件 id | `cs.wire-parity-and-lifecycle` |
| 插件类型 (PluginKind) | Full-Chain Wire Parity & UX Fixes |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0813, 0814, 0824, 0826, 0827 |
| blocks | 0845 |
| labels | `type:bug`, `area:server`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 仅修复既有 `server/app`、`tui/app`、`tui/rewind`，零新依赖 |

## 1. 背景与目标 (Problem)

逐行交叉核对 `server/app` 与 `tui/app` 真实线协议和状态机后，发现 **8 个被 mock 单测掩盖的致命线上 Bug**：
1. **Plan 审批必失败**：`tui/app/modals.go:145` 发 `"decision": "approve"`，而 `server/app/interactions_wire.go:200` 只读 `"outcome"`，导致用户在 TUI 点 Approve 永远被服务端当成 `quit`！
2. **弹窗答完卡在屏幕上**：`tui/app/modals.go:49,87,138` 与 `inbound.go:225` 把 `Closed=true` 留给 `m.perm`/`m.ask`/`m.plan` 而不置 `nil`，导致弹窗答完或被远端关闭后继续冻结盖住转录，直到用户多按一个多余按键才消失。
3. **权限弹窗看不到真实命令**：`server/app/interactions_wire.go:265` 未把 `p.Target` 写入 ACP 反向请求，且 `tui/app/inbound.go:158` 把不透明的 `ToolCallID`（如 `call_8f3a9`）塞进了 `CommandText`，用户根本看不见自己正在批准什么命令！
4. **所有超过 10 秒的 Agent Turn 必然报超时**：`tui/app/commands.go:249` 给长耗时 `session/prompt` RPC 传了 10 秒的 `callCtx()`，而服务端 `handlePrompt`（`server/app/rpc_session.go:248`）按整个 turn 阻塞长达 15 分钟！
5. **`Ctrl+T` 置顶永远报 `method not found`**：`tui/app/session_ctl.go:83` 调 `_com.wonderful/dashboard/pin`，而 `server/app/server.go:266` 路由的是 `_com.wonderful/workspace/pin`！
6. **单次失败永久毒化会话状态**：`server/app/rpc_session.go:253` 在出错时设置 `Terminal="failed"`，但后续新 turn 成功时从未清零，导致会话永远显示 `✗ failed`。
7. **无标题会话永远显示 `s-17983...`**：`server/app/rpc_session.go` 从不把首条用户 prompt 摘要自动设为会话标题，Dashboard 不可读。
8. **Rewind 大写键失效、预览不可见、回退不刷新转录**：`tui/app/modals.go:230` 只匹配小写 `s`/`f`/`u`（界面提示大写 `S`/`F`/`U`）；`tui/rewind/rewind.go:179` 在 `PhaseConfirm` 不渲染 `Hint`（受影响文件预览）；回退成功后 `tui/app/update.go:199` 不重载会话转录导致屏幕上仍残留已被撤销的未来消息。

## 2. 参考实现剖析 (How the references do it)

- **ACP v1 规范**（<https://agentclientprotocol.com/protocol/v1/tool-calls>，检索 2026-12-27）：`session/request_permission` 必须让用户看见完整待执行操作；`session/prompt` 是长生命周期流式回合请求。
- **本仓既有规格**：`issues/0824-tui-prompt-and-interactions.md` 明确要求无损展示完整命令与路径；`issues/0826`/`0827` 要求审批决策与回退结果端到端一致。
- [unverified] 未 materialize `refs/`，本 issue 所有 8 项缺陷均直接由本仓源码逐行交叉审计证实。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Plan 审批协议对齐**：`tui/app/modals.go` 发送 `"outcome": decision.Decision`（保留 `"decision"` 兼容）；`server/app/interactions_wire.go:resolveClientInteraction` 同时识别 `"outcome"` 与 `"decision"` 字段。
2. **弹窗答完立即清场**：`handlePermissionKey`、`handleAskKey`、`handlePlanKey` 一旦产出答案且 `next.Closed == true`，立即将 `m.perm`/`m.ask`/`m.plan` 置 `nil`；`handleInteractionResolved` 远端关闭时立即置 `nil` 并写入 toast 提示 `"Interaction resolved by another client"`。
3. **权限弹窗真实命令透传**：`server/app/interactions_wire.go:permissionToACP` 将真实 `p.Target` 写入 `tc["rawInput"]` 与 `_meta["com.wonderful/target"]`；`tui/app/inbound.go:handlePermissionRequest` 优先取 `_meta["com.wonderful/target"]` → `rawInput` → `Title` 作为 `CommandText`，绝不用不透明 `ToolCallID` 冒充命令！
4. **长回合上下文**：`tui/app/app.go` 提供 `promptCtx()`（15 分钟超时且绑定 `m.done`，关闭客户端即取消），`session/prompt` 统一使用 `promptCtx()`（不再用 10 秒 `callCtx()`）。
5. **置顶 RPC 统一**：`tui/app/session_ctl.go:togglePin` 改调标准 `_com.wonderful/workspace/pin`（`server/app/server.go` 同时兼容别名）。
6. **失败态自动恢复**：`server/app/rpc_session.go:handlePrompt` 在开始新 turn 时清空旧 `Terminal`（`s.reg.SetTerminal(p.SessionID, "")`），取消中断不标 `failed`，成功结束后状态回到 `idle`。
7. **首条消息自动命名**：`server/app/rpc_session.go:handlePrompt` 检测到当前会话无标题时，截取首条非空文本前 48 个 rune（单行归一化）自动设为标题并同步 `recomputeRoster()`。
8. **Rewind 完整闭环**：`modals.go` 大小写无关识别 `s`/`f`/`u`；`tui/rewind/rewind.go` 在 `PhaseConfirm` 渲染受影响文件 `Hint`；`rewindResultMsg` 成功后自动清空本地旧 entries 并触发 `session/load` 重载回退后的真实历史！

## 4. 接口与契约 (Interface & contracts)

```go
// tui/app/app.go
func (m *Model) promptCtx() (context.Context, context.CancelFunc) // 15m bound to m.done

// server/app/interactions_wire.go
// permissionToACP carries _meta["com.wonderful/target"] = p.Target
// resolveClientInteraction accepts both "outcome" and "decision"
```

不变量：(1) 任何弹窗本地答复或远端关闭后，同一帧 `m.perm`/`m.ask`/`m.plan` 即为 `nil`；(2) Permission 弹窗 `CommandText` 必含真实命令/路径而非 `call_*` ID；(3) Plan Approve 到达真实 `wf-server` 返回 `Decision == "approve"`；(4) `Ctrl+T` 置顶调用 `_com.wonderful/workspace/pin` 并持久化；(5) 失败后的下一次成功 turn 恢复 `idle`；(6) 首条 prompt 自动生成非空会话标题。

## 5. 验证方法 (Verification)

- L1/L2 单测逐条验证全部 8 项修复（弹窗清场、命令展示、Plan 协议、`promptCtx` 超时、Pin RPC、失败恢复、自动标题、Rewind 大小写与重载）；
- 0845 提供针对真实 `wf-server` 的端到端回归覆盖。

## 6. 测试方案 (Test plan)

- L1/L2：`TestPlanApproveWireParityAndModalDismissal`、`TestPermissionModalShowsRealCommandAndDismissesImmediately`、`TestPromptCtxExceedsTenSecondsAndPinUsesWorkspaceMethod`、`TestServerAutoTitleAndFailedSessionRecovery`、`TestRewindUppercaseKeysConfirmPreviewAndTranscriptReload`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0844-1 | Plan 审批（Approve / Request changes）服务端与 TUI 线协议一致且答完/远端关闭后弹窗立即消失（无残影） | `TestPlanApproveWireParityAndModalDismissal` | ⬜ |
| AC-0844-2 | 权限弹窗展示真实命令/文件路径而非 `ToolCallID`，且本地答复或远端关闭后立即清场 | `TestPermissionModalShowsRealCommandAndDismissesImmediately` | ⬜ |
| AC-0844-3 | `session/prompt` 使用长回合 `promptCtx`（≥15m 且随关闭取消），`Ctrl+T` 置顶使用 `_com.wonderful/workspace/pin` | `TestPromptCtxExceedsTenSecondsAndPinUsesWorkspaceMethod` | ⬜ |
| AC-0844-4 | 无标题会话首条 prompt 自动生成可读标题；单次失败后下一次成功 turn 恢复 `idle` | `TestServerAutoTitleAndFailedSessionRecovery` | ⬜ |
| AC-0844-5 | Rewind 支持大小写 `S`/`F`/`U`、Confirm 阶段展示受影响文件提示、回退成功后自动重载转录 | `TestRewindUppercaseKeysConfirmPreviewAndTranscriptReload` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | mock 自嗨掩盖线协议漂移 | wonderful（本 issue） |
|---|---|---|
| 端到端真实可用 | Approve 变 Quit、10s 断流、Pin 404、看不到命令 | 全链路 8 类真实线协议与状态机缺陷一次性根治 |

## 9. 溯源 (Sources & traceability)

- `tui/app/modals.go:49,145,230` — 弹窗残留、`decision` 字段漂移、Rewind 小写限定。
- `server/app/interactions_wire.go:200,265` — `outcome` 解析与 `permissionToACP` 缺 `Target`。
- `tui/app/commands.go:249` — `session/prompt` 误用 10s `callCtx()`。
- `tui/app/session_ctl.go:83` vs `server/app/server.go:266` — `dashboard/pin` vs `workspace/pin` 漂移。
- `server/app/rpc_session.go:253` — `Terminal="failed"` 未清零与缺自动命名。
- [unverified] 未 materialize `refs/`，以上均来自本仓源码逐行实查。

## 10. 风险与回滚 (Risks & rollback)

- 风险：旧测试中若有 mock 断言 `"decision"` 或 `_com.wonderful/dashboard/pin` → 同步检查 `tui/tests/app/` 并保持干净对齐。
- 回滚：均为向后兼容修复（服务端同时兼容 `outcome`/`decision`），零破坏性。
