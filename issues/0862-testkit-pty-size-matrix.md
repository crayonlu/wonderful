# 0862 — testkit.pty-size-matrix: PTY e2e 覆盖真实用户桌面尺寸与手机窄屏

> M10 — 真实链路渲染（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0862 |
| 插件 id | `testkit.pty-size-matrix` |
| 插件类型 (PluginKind) | PTY Viewport Matrix |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0854, 0855, 0857, 0861 |
| blocks | — |
| labels | `type:meta`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `tui/pty`、`tui/tests/e2e`；零新依赖 |

## 1. 背景与目标 (Problem)

0857 的 PTY e2e 固定 120×36。2026-12-29 本机真实终端是 `215×59` 与窄栏 `63×55`；手机 SSH/Termux 常见 `40×20`、`48×28`、`72×22`。窄屏上 composer、快捷键栏、Markdown 可能溢出或丢控件。目标：同一套真实二进制 PTY 在这些尺寸下完成 prompt→回复，屏幕不越界，idle 后不泄漏 Markdown 围栏；可选 live 网关再跑一遍真实渲染。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：pager 按终端尺寸重排 `[unverified]`。
- **本仓 0805**：CJK/宽度安全；`minWidth=20`（`tui/app/update.go:18`）。
- **本仓 0854**：窄屏可回退单行 composer。
- **本仓 0857**：PTY 套件写死 `ptyCols=120` `ptyRows=36`（`tui/tests/e2e/harness_test.go:17`–`:18`）。

小结：e2e 必须换尺寸，不能只测一张 120×36 画布。

## 3. wonderful 的 SOTA 设计 (Design)

1. `startTUI` 接受 cols/rows；默认仍可用 120×36。
2. 尺寸矩阵：`215×59`（本机桌面）、`63×55`（本机窄栏）、`80×24`、`40×20`（手机竖屏）、`48×28`（Termux）、`72×22`（手机横屏）。
3. 每个尺寸：`--new` 或 `n` 进入会话，发送 prompt，等到 idle 回复；断言屏幕行宽不超过 cols、composer 仍在、无 panic。
4. Markdown 回复在 idle 后不得出现 ` ``` `。
5. Live 路径：若设置 `WF_LIVE_BASE_URL` + `WF_LIVE_API_KEY`（及可选 `WF_LIVE_MODEL`），用真实网关再跑本机桌面 `215×59` 与手机 `40×20`。`120×36` 只是旧 CI 默认画布，不是个人电脑尺寸。未设置则 skip，不把密钥写入仓库。
6. 发现的渲染缺陷在本 issue 或后续 issue 修掉后再标 AC。

## 4. 接口与契约 (Interface & contracts)

```go
func TestPTYE2ESizeMatrixRender(t *testing.T)
func TestPTYE2ELiveGatewayRender(t *testing.T)
```

不变量：(1) 矩阵内每个尺寸都能看到回复；(2) 虚拟屏幕每行宽度 ≤ cols；(3) live 测试在无环境变量时 skip。

## 5. 验证方法 (Verification)

- `(cd tui && go test -race -count=1 ./tests/e2e -run 'TestPTYE2ESizeMatrix|TestPTYE2ELive')`
- 本机 magpie live 手工/测试复跑

## 6. 测试方案 (Test plan)

- L3：`TestPTYE2ESizeMatrixRender`
- L3：`TestPTYE2ELiveGatewayRender`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0862-1 | 215×59、63×55、80×24、40×20、48×28、72×22 上真实 PTY 完成 prompt/回复且行宽不越界 | `TestPTYE2ESizeMatrixRender` | ✅ |
| AC-0862-2 | idle 后 Markdown 回复不泄漏 ` ``` ` | `TestPTYE2ESizeMatrixRender` | ✅ |
| AC-0862-3 | 设置 live 环境变量时，真实网关在本机桌面 215×59 与手机 40×20 渲染出助手回复 | `TestPTYE2ELiveGatewayRender` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 0857 固定 120×36 | wonderful（本 issue） |
|---|---|---|
| 视口 | 一张画布 | 本机真实桌面/窄栏 + 手机尺寸 |
| 模型 | 仅假 SSE | 可选真实网关渲染 |

## 9. 溯源 (Sources & traceability)

- 本机 tty 实测 2026-12-29：`/dev/ttys000` 为 `215×59`，`/dev/ttys002` 为 `63×55`
- `tui/tests/e2e/harness_test.go:17` — 固定 120×36
- `tui/app/update.go:18` — `minWidth=20`
- `issues/0857-testkit-tui-pty-e2e.md`

## 10. 风险与回滚 (Risks & rollback)

- 风险：手机尺寸下快捷键被截断 → 允许截断，但不允许越界或丢 composer。
- 回滚：删除尺寸矩阵与 live 测试。
