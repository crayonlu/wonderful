# 0857 — testkit.tui-pty-e2e: 真实 wf-tui 二进制 + 真实 wf-server 的 PTY 端到端门禁

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0857 |
| 插件 id | `testkit.tui-pty-e2e` |
| 插件类型 (PluginKind) | Real Binary PTY E2E Gate |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0831, 0845, 0856 |
| blocks | — |
| labels | `type:meta`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `github.com/creack/pty`、`tui/pty`、`tui/screengrid`；零新依赖 |

## 1. 背景与目标 (Problem)

`tui/tests/app` 的 Model 级测试和 0845 真 server 联调都绕过了真实终端：按键由 `tea.KeyPressMsg` 注入，屏幕读的是 `View()`。2026-12-29 真实 PTY e2e 才暴露 resume 重复转录、失败横幅不消失、Dashboard `/quit` 进搜索。现有 `tui/screengrid` 还不处理 CSI S / CSI T / DECSTBM / CSI X，Bubble Tea 差量重绘会被读成残影或漏报。目标：CI 里用真实 `wf-tui` 二进制、真实 PTY、真实 `wf-server` 子进程跑日常闭环，屏幕断言以修好的虚拟网格为准。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：pager 有独立 PTY harness（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:247` 的日常键位必须能在真实终端复现）`[unverified]`（未逐行核对 harness 源码）。
- **pi**：TUI 组件测试不替代真实终端 `[unverified]`。
- **本仓 0831 / 0845**：`tui/pty.StartTuiPTY` 已能拉起二进制（`tui/pty/pty.go:43`）；0845 只驱动 `app.Model`，不经过 PTY（`tui/tests/app/real_server_e2e_test.go:30`）。
- **0848**：已记录 pyte 忽略 CSI S（`WORKLOG.md` 2026-12-29 overlay 条）。

小结：e2e 必须走真实 PTY 字节，网格必须吃掉滚动区与 SU/SD。

## 3. wonderful 的 SOTA 设计 (Design)

1. `tui/screengrid` 增加 CSI `S`/`T`、DECSTBM `r`、CSI `X`，滚动只发生在当前 scroll region。
2. 新套件 `tui/tests/e2e/`：编译 `wf-tui` 与 `wf-server`，隔离 HOME/socket/sessions，假 OpenAI SSE，120×36 PTY。
3. 覆盖闭环：Dashboard 冷启动、`n`/`--new`、发 prompt 收回复、slash Esc、`?`、Tab、Ctrl+\\、Ctrl+R resume 不重复、失败后恢复且错误横幅消失、Dashboard `/quit` 与会话 `/quit` 退出、permission 批准后弹层消失。
4. `tui/` 仍不 import `internal/` 或 `server/`；通过 `go build` 拉起兄弟模块二进制。
5. 测试失败时打印虚拟屏幕，禁止固定长时间 `Sleep` 作为唯一同步。

## 4. 接口与契约 (Interface & contracts)

```go
func TestScreenGridScrollRegionAndSU(t *testing.T)
func TestPTYE2EDashboardNewPromptResumeQuit(t *testing.T)
func TestPTYE2EFailureRecoveryClearsErrorBanner(t *testing.T)
func TestPTYE2EPermissionApproveDismissesModal(t *testing.T)
```

不变量：(1) CSI S 后网格内容上移；(2) resume 同一会话后 `TURN`/`user` 文本只出现一次；(3) 成功恢复后屏幕不含 `! error:`；(4) Dashboard `/quit`+Enter 后进程退出。

## 5. 验证方法 (Verification)

- `(cd tui && go test -race -count=1 ./tests/screengrid ./tests/e2e)`
- 回归：`./tests/app -run TestRealServerTUI`

## 6. 测试方案 (Test plan)

- L1：`TestScreenGridScrollRegionAndSU`
- L3：`TestPTYE2EDashboardNewPromptResumeQuit`、`TestPTYE2EFailureRecoveryClearsErrorBanner`、`TestPTYE2EPermissionApproveDismissesModal`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0857-1 | screengrid 在 DECSTBM 区域内执行 CSI S 后，区域外行不动、区域内上移 | `TestScreenGridScrollRegionAndSU` | ✅ |
| AC-0857-2 | 真实 PTY：Dashboard→n→prompt→回复→Ctrl+R resume 后转录不重复，会话 `/quit` 退出 | `TestPTYE2EDashboardNewPromptResumeQuit` | ✅ |
| AC-0857-3 | 真实 PTY：首轮 provider 500 后次轮成功，屏幕不再保留 `! error:` | `TestPTYE2EFailureRecoveryClearsErrorBanner` | ✅ |
| AC-0857-4 | 真实 PTY：permission 弹层显示目标路径，Enter 批准后弹层消失且文件落盘 | `TestPTYE2EPermissionApproveDismissesModal` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | Model/`View()` 测试 | wonderful（本 issue） |
|---|---|---|
| 终端真实性 | 注入按键、读 View 字符串 | 真实二进制 + PTY 字节 + 滚动区网格 |
| 回归网 | resume/错误横幅/Dashboard quit 全绿 | 上述缺陷成为 CI 红灯 |

## 9. 溯源 (Sources & traceability)

- `tui/pty/pty.go:43` — 已有 PTY 启动器。
- `tui/screengrid/screengrid.go:168` — CSI 分支缺少 S/T/r/X。
- `tui/tests/app/real_server_e2e_test.go:30` — 0845 不经过 PTY。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:247`

## 10. 风险与回滚 (Risks & rollback)

- 风险：PTY e2e 在 CI 上超时 → 单测超时 60s，失败即红，不重试掩盖。
- 回滚：删除 `tui/tests/e2e` 并还原 screengrid。
