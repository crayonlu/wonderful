# 0872 — tui.error-ribbon-race: 失败横幅不得被迟到的 working 快照清掉

> M10 — 修复 CI 上真实 PTY 失败横幅竞态（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0872 |
| 插件 id | `tui.error-ribbon-race` |
| 插件类型 (PluginKind) | Error Ribbon Lifecycle |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0860, 0857 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `turnErrorSeq` 与 `syncTurnTimers`；零新依赖 |

## 1. 背景与目标 (Problem)

`05df9a9` 的 CI `tui (macos-latest)` 失败：`TestPTYE2EFailureRecoveryClearsErrorBanner` 在 12s 内等不到 `! error:`。屏幕上已有用户行 `first turn` 且会话 idle。0860 在 roster 进入 `working` 时记录 `turnErrorSeq`；若 `session/prompt` 的失败先于 `working` 到达，快照会包含这次失败，随后 idle 把横幅清掉。目标：提交 prompt 时就拍下 errorSeq，迟到的 working 不得覆盖该快照。

## 2. 参考实现剖析 (How the references do it)

- **本仓 0860**：成功回到 idle 且本回合无新错误时清除横幅（`issues/0860-tui-error-ribbon-clear.md:20`）。
- **grok-build**：[unverified] 未核对其错误横幅生命周期。
- **CI 证据**：`https://github.com/crayonlu/wonderful/actions/runs/52924364658` 的 macos TUI PTY 日志。

小结：清除条件必须绑定“提交时的 errorSeq”，不能绑定“第一次看到 working 时的 errorSeq”。

## 3. wonderful 的 SOTA 设计 (Design)

1. `submitPrompt` / live steer 在发出请求前写入 `turnErrorSeq[sid] = errorSeq`。
2. `syncTurnTimers` 进入 working 时，仅当该会话还没有快照才补拍。
3. 回到 idle/completed 时，仍仅在 `turnErrorSeq == errorSeq` 时清除。
4. 0860 的成功恢复清除行为保持不变。

## 4. 接口与契约 (Interface & contracts)

不变量：一次失败 prompt 之后，即使 working 通知晚到，idle 也不得清掉该失败横幅。

## 5. 验证方法 (Verification)

- 单测：先 `pushError`，再 roster working，再 idle，横幅仍在。
- 既有 `TestAppErrorBannerClearsAfterSuccessfulTurn` 继续通过。
- PTY：`TestPTYE2EFailureRecoveryClearsErrorBanner`。

## 6. 测试方案 (Test plan)

- L1：`TestErrorBannerSurvivesLateWorkingSnapshot`
- L1：`TestAppErrorBannerClearsAfterSuccessfulTurn`
- L4：`TestPTYE2EFailureRecoveryClearsErrorBanner`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0872-1 | 失败先于 working 到达时，idle 后横幅仍在 | `TestErrorBannerSurvivesLateWorkingSnapshot` | ✅ |
| AC-0872-2 | 成功恢复后横幅仍按 0860 清除 | `TestAppErrorBannerClearsAfterSuccessfulTurn` | ✅ |
| AC-0872-3 | 真实 PTY 失败回合能看到 `! error:` | `TestPTYE2EFailureRecoveryClearsErrorBanner` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

错误横幅是失败可见性的硬条件。竞态清横幅会让真实 PTY 门禁在慢机器上误绿或误红。

## 9. 溯源 (Sources & traceability)

- `tui/app/turn_activity.go:40-55` — working 时才拍 errorSeq。
- `tui/tests/e2e/pty_e2e_test.go:75` — CI 等待 `! error:` 超时。
- CI run `52924364658` macos TUI job。

## 10. 风险与回滚 (Risks & rollback)

过早快照可能让成功回合后的无关错误被保留。回滚：恢复仅在 working 时快照。
