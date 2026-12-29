# 0859 — tui.dashboard-quit: Dashboard 上 `/quit` `/exit` 必须退出，不得掉进搜索

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0859 |
| 插件 id | `tui.dashboard-quit` |
| 插件类型 (PluginKind) | Dashboard Local Quit |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0823, 0851, 0853 |
| blocks | 0857 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用已有 `UIKindQuitUI` 退出路径；零新依赖 |

## 1. 背景与目标 (Problem)

0851/0853 让会话视图 `/quit` 能退出。2026-12-29 真实 PTY：Ctrl+\\ 回到 Dashboard 后输入 `/quit`+Enter，屏幕变成 `Search: quit`，进程仍在。原因是 Dashboard `/` 被 0823 收成搜索（`tui/app/dashboard_ctl.go:157`–`:161`）。用户从会话回到列表后无法用同一条命令离开。目标：Dashboard 上 `/quit` 与 `/exit`（含 palette 选中）立即走与会话相同的本地退出，其它 `/query` 仍搜索。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`/quit` 别名 `/exit`（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:67`）`[unverified]` 行号沿用 0851 引用。
- **本仓 0851**：`/quit` 是本地 UI 动作，不发给模型（`issues/0851-tui-resume-picker-and-palette-chords.md` §3.3）。
- **本仓 0823**：Dashboard `/` 打开搜索。

小结：quit 是全局本地命令，不能被 Dashboard 搜索吞掉。

## 3. wonderful 的 SOTA 设计 (Design)

1. Dashboard 未处于其它弹层时，输入 `/quit` 或 `/exit` 后 Enter（含 CR/LF）退出进程。
2. 实现可以是：`/` 后若后续字符构成 `quit`/`exit` 则视为本地命令；或搜索确认时若 filter 为 `quit`/`exit` 且原始输入是 `/quit`/`/exit` 则退出。其它 `/foo` 仍搜索。
3. Dashboard Ctrl+P 打开的 palette 选中 `/quit` 后 Enter 同样退出。
4. 会话视图 0853 行为不变。空 Dashboard 单独 `q` 仍退出。

## 4. 接口与契约 (Interface & contracts)

```go
func dashboardQuitCommand(filterOrDraft string) bool
```

不变量：(1) Dashboard `/quit`+Enter 后进程结束；(2) Dashboard `/hello` 仍进入搜索且不退出；(3) 会话 `/quit` 回归仍通过。

## 5. 验证方法 (Verification)

- 单测：Dashboard 模型输入 `/quit` 返回 quit cmd。
- 真实 PTY：Dashboard `/quit` 后进程退出。

## 6. 测试方案 (Test plan)

- L2：`TestAppDashboardSlashQuitExits`
- L3：0857 PTY 套件中的 Dashboard `/quit`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0859-1 | Dashboard 输入 `/quit` 或 `/exit` 后 Enter 返回退出，且不把 `quit` 留在搜索框 | `TestAppDashboardSlashQuitExits` | ✅ |
| AC-0859-2 | Dashboard `/hello` 仍搜索，不退出 | `TestAppDashboardSlashQuitExits` | ✅ |
| AC-0859-3 | 真实 PTY 从会话 Ctrl+\\ 回 Dashboard 后 `/quit` 进程退出 | `TestPTYE2EDashboardSlashQuitExits` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| Dashboard 退出 | `/quit` 变成 Search: quit | 与会话同一条本地退出命令 |

## 9. 溯源 (Sources & traceability)

- `tui/app/dashboard_ctl.go:157` — `/` 打开搜索。
- `tui/app/commands.go:350` — 会话 `UIKindQuitUI`。
- PTY 2026-12-29：Dashboard `/quit` 后屏幕为 `Search: quit`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:247`

## 10. 风险与回滚 (Risks & rollback)

- 风险：用户真想搜索标题 quit → 可用 Ctrl+P 以外的搜索词，或搜索 `quit `；`/quit` 优先退出。
- 回滚：恢复 Dashboard `/` 一律搜索。
