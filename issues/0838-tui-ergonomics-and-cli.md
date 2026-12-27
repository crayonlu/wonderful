# 0838 — tui.ergonomics-and-cli: 鼠标滚轮、Bracketed Paste、安全 Ctrl+C 阶梯与 wf tui 入口

> M8 — Harness 全栈 SOTA 精修（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0838 |
| 插件 id | `tui.ergonomics-and-cli` |
| 插件类型 (PluginKind) | Terminal Ergonomics & CLI Launcher |
| 里程碑 | M8 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0805, 0824, 0828, 0833 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `charm.land/bubbletea/v2` 原生 `tea.MouseWheelMsg` / `tea.PasteMsg` 与 `tui/prompt.CollapseForDisplay`，零新依赖 |

## 1. 背景与目标 (Problem)

真实终端日常使用中仍有四处直观短板：(1) `wf-tui` 未启用鼠标滚轮监听，触控板/鼠标滑轮无法滚动长会话或切换 Dashboard 选中项；(2) 未处理 Bubbletea v2 的 `tea.PasteMsg`，粘贴多行代码/堆栈时不会在光标处原子插入并折叠为 `[Pasted N lines]`；(3) 单次 `Ctrl+C` 直接杀掉整个 TUI，违反 `0828 §3.3` 的防误触 1.5s 二次确认规则；(4) `internal/wfcli/cli.go:75` 仍打印 `(pre-development stub)`，且缺少与 `wf server` 对称的薄 `wf tui` 启动子命令。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / pi / claude-code-analysis**：[unverified]（`refs/` 未 materialize；本仓 `issues/0824-tui-prompt-and-interactions.md` §3 已规定 >10 行粘贴显示 `[Pasted N lines]` 且保留完整原文；`issues/0828-tui-theme-status-keys.md` §3.3 已规定第一次 `Ctrl+C` 提示 `Press Ctrl+C again to quit` 1.5s 内有效）。
- **本仓既有基础**：`internal/wfcli/server.go` 已用纯 `os/exec` 实现零依赖 `wf server` 转发器；`tui/prompt/prompt.go:130` 已有 `CollapseForDisplay`。

小结：Bubbletea v2 原生提供了 `MouseModeCellMotion`、`tea.MouseWheelMsg` 和 `tea.PasteMsg`，只需正确接线并补齐 `wf tui` 薄启动器与正式 CLI 帮助文案。

## 3. wonderful 的 SOTA 设计 (Design)

1. **鼠标滚轮支持（`tui/app/render.go` + `update.go`）**：
   - `View()` 开启 `v.MouseMode = tea.MouseModeCellMotion`。
   - `Update()` 处理 `tea.MouseWheelMsg`：
     - Session 视图：向上滚 `scrollLines(-3)`（自动脱离 `followTail`），向下滚 `scrollLines(+3)`（触底自动恢复 `followTail`）。
     - Dashboard 视图：向上/下滚移动选中行。
     - 弹窗/Help 打开时：优先滚动弹窗或无副作用忽略。
2. **Bracketed Paste 无损折叠（`tui/app/update.go` + `editor.go` + `render_session.go`）**：
   - `Update()` 处理 `tea.PasteMsg`：归一化 `\r\n`→`\n`，在当前 `cursorPos` 原子插入全文（不触发 Enter 提交！）；
   - Composer 渲染时对超过 `prompt.PasteLineThreshold`（10 行）的草稿调用 `prompt.CollapseForDisplay` 显示 `[Pasted N lines]`，而 `Enter` 提交时发送**完整未折叠原文**！
3. **安全 `Ctrl+C` 防误触阶梯（`tui/app/keys.go`）**：
   - 优先级从高到低：
     1. Help / 补全浮层打开 → 关闭浮层（不退出）；
     2. 权限/Ask/Plan/Rewind 弹窗打开 → 按取消语义处理（`Esc` 同义，不误杀 TUI）；
     3. 当前会话草稿非空 → 清空草稿并提示 `Draft cleared · Press Ctrl+C again to quit`（同时启动 1.5s 确认窗）；
     4. 干净无草稿态：第一次按 `Ctrl+C` 置 `quitArmedUntil = now + 1500ms` 并提示 `Press Ctrl+C again to quit`；1.5s 内第二次按 `Ctrl+C` 立即关闭并 `tea.Quit`！（超时后重置，避免误退。）
   - 保留独立模式与空 Dashboard 按 `q` 立即退出的行为，确保 `TestTuiBinaryPtyStartupQuit` 100% 绿灯。
4. **CLI 入口打磨（`internal/wfcli/cli.go` + `internal/wfcli/tui.go`）**：
   - 将 `internal/wfcli/cli.go:75` 的 `(pre-development stub)` 更新为正式文案 `wf — wonderful agent harness`。
   - 新增 `internal/wfcli/tui.go`：`wf tui [args...]` 纯 `os/exec` 查找 `WF_TUI_BIN` → 同级 `wf-tui` → `PATH` 中的 `wf-tui`，透传参数/stdio/退出码，**零 UI import**（`go version -m wf` 仍不含 `bubbletea`/`lipgloss`/`wonderful/tui`）。

## 4. 接口与契约 (Interface & contracts)

```go
// internal/wfcli/tui.go — pure os/exec launcher, zero UI imports
func runTui(args []string, stdout, stderr io.Writer) int
```

不变量：(1) `tea.PasteMsg` 含 15 行文本时绝不误提交，显示 `[Pasted 15 lines]`，按 `Enter` 后发送完整 15 行；(2) `tea.MouseWheelMsg` 向上滚脱离 `followTail`，向下滚触底恢复 `followTail`；(3) 干净态单次 `Ctrl+C` 不退出，1.5s 内二次 `Ctrl+C` 退出，超过 1.5s 后重置；(4) `cmd/wf` 二进制零 UI 依赖。

## 5. 验证方法 (Verification)

- L1/L2 `tui/tests/app/` 验证滚轮上下滚、`tea.PasteMsg` 15 行粘贴折叠与完整提交、4 层 `Ctrl+C` 阶梯与 1.5s 超时重置；
- L2 `tests/wfcli/` 验证 `wf tui` 转发参数与退出码及 `wf --help` 无 stub 字样；
- L3 `TestHeadlessStillZeroUIAndCoreGreen` 验证 `wf` 仍零 UI 依赖。

## 6. 测试方案 (Test plan)

- L1/L2：`TestAppMouseWheelScrollsTranscriptAndDashboard`、`TestAppBracketedPasteCollapsesDisplayAndSubmitsFullText`、`TestAppCtrlCSafeEscalationAndTimeout`
- L2：`TestWFTuiSubcommandForwardsArgsAndExitCode`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0838-1 | `View().MouseMode` 启用滚轮，`tea.MouseWheelMsg` 可流畅滚动会话转录与 Dashboard 列表并维护 `followTail` | `TestAppMouseWheelScrollsTranscriptAndDashboard` | ⬜ |
| AC-0838-2 | `tea.PasteMsg` 粘贴 >10 行时在光标处原子插入且不误提交，显示 `[Pasted N lines]`，按 `Enter` 提交完整原文 | `TestAppBracketedPasteCollapsesDisplayAndSubmitsFullText` | ⬜ |
| AC-0838-3 | `Ctrl+C` 按「关浮层/弹窗 → 清草稿 → 1.5s 二次确认 → 退出」阶梯工作，超时后重新提示而不误退 | `TestAppCtrlCSafeEscalationAndTimeout` | ⬜ |
| AC-0838-4 | `wf --help` 移除 stub 字样，新增纯 `os/exec` 的 `wf tui` 子命令转发参数/退出码且 `cmd/wf` 零 UI 依赖 | `TestWFTuiSubcommandForwardsArgsAndExitCode`、`TestHeadlessStillZeroUIAndCoreGreen` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 基础终端包装 | wonderful（本 issue） |
|---|---|---|
| 日常手感 | 滚轮失效、贴日志炸屏、手滑 Ctrl+C 全丢 | 原生滚轮 + 无损大粘贴折叠 + 分级安全 Ctrl+C + 统一 `wf tui` / `wf server` 入口 |

## 9. 溯源 (Sources & traceability)

- `internal/wfcli/cli.go:75` — 旧 `(pre-development stub)` 帮助头。
- `internal/wfcli/server.go` — 零依赖薄 exec 启动器范式。
- `tui/prompt/prompt.go:130` — `CollapseForDisplay`。
- `issues/0824-tui-prompt-and-interactions.md` & `issues/0828-tui-theme-status-keys.md` — 粘贴折叠与 1.5s 双击 `Ctrl+C` 规格。
- [unverified] 未 materialize `refs/`，以上均溯源至本仓源码与规格。

## 10. 风险与回滚 (Risks & rollback)

- 风险：现有测试若发送单次 `ctrl+c` 期望退出 → 核查 `tui/tests/app/` 与 `tui/tests/toolkit/` 并保持 `q` 退出及必要测试适配两次 `ctrl+c`。
- 回滚：`MouseMode` 与 `wf tui` 均为薄增量，零侵入核心引擎。
