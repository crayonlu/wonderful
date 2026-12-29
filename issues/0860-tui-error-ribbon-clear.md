# 0860 — tui.error-ribbon-clear: 回合恢复成功后必须撤掉失败横幅

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0860 |
| 插件 id | `tui.error-ribbon-clear` |
| 插件类型 (PluginKind) | Error Ribbon Lifecycle |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0837, 0845 |
| blocks | 0857 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用现有 `m.errors` 横幅；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-29 真实 PTY：首轮 provider 500 后屏幕出现 `! error: WF9001: WF2002 provider_retry_exhausted…`；次轮已经 `RECOVER_OK` 且 roster 回到 idle，横幅仍钉在 composer 上方。`m.errors` 只在 `/clear` 时被置空（`tui/app/commands.go:340`），`pushError` 只追加（`tui/app/app.go:332`）。0845 只断言恢复后 activity=idle 且有回复，没有要求横幅消失。目标：同一会话后续回合成功完成后，上一轮失败横幅必须消失；新的失败仍要显示。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：失败提示随下一轮成功或用户继续输入而离开主视线 `[unverified]`。
- **本仓 0845**：`TestRealServerTUISlashFeedbackAndRecoveryFromFailure` 不断言横幅清除（`tui/tests/app/real_server_e2e_test.go:151`–`:156`）。
- **本仓 0848**：overlay 必须盖住旧字形，但不负责生命周期。

小结：错误横幅是当前故障状态，不是永久日志。

## 3. wonderful 的 SOTA 设计 (Design)

1. 用户提交新 prompt，或当前会话从 failed/working 回到 idle 且本轮无新错误时，清空 `m.errors`。
2. 新的失败再次 `pushError`，横幅重新出现。
3. `/clear` 仍清空错误与 notice。
4. 传输层错误（断线）可保留到重连成功。

## 4. 接口与契约 (Interface & contracts)

```go
func (m *Model) clearErrors()
```

不变量：(1) 失败横幅出现后，下一轮成功回复到达且会话 idle，屏幕不含 `! error:`；(2) 再次失败时横幅重新出现；(3) `/clear` 回归仍通过。

## 5. 验证方法 (Verification)

- 单测：pushError 后模拟成功 idle，断言 errors 空。
- 真实 PTY：500 后恢复，屏幕无 `! error:`。

## 6. 测试方案 (Test plan)

- L2：`TestAppErrorBannerClearsAfterSuccessfulTurn`
- L3：0857 `TestPTYE2EFailureRecoveryClearsErrorBanner`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0860-1 | 记录错误后，同一会话成功回到 idle 时 `m.errors` 为空 | `TestAppErrorBannerClearsAfterSuccessfulTurn` | ✅ |
| AC-0860-2 | 真实 PTY 恢复成功后屏幕不含 `! error:` | `TestPTYE2EFailureRecoveryClearsErrorBanner` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| 失败横幅 | 除非 `/clear` 否则永久占一行 | 成功回合结束后自动撤掉 |

## 9. 溯源 (Sources & traceability)

- `tui/app/app.go:332` — `pushError` 只追加。
- `tui/app/commands.go:340` — 仅 `/clear` 清空。
- `tui/app/render.go:123` — 横幅每帧绘制 `m.errors`。
- PTY 2026-12-29：`RECOVER_OK` 与 `! error: WF9001` 同时可见。

## 10. 风险与回滚 (Risks & rollback)

- 风险：成功判定过早清掉仍在进行的错误 → 仅在该会话 idle 且本轮 prompt 成功后清除。
- 回滚：恢复 errors 只由 `/clear` 清空。
