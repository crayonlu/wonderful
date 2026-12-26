# 0801 — ui.tui: TUI（消费事件流，不拥有引擎逻辑）

> **deferred — out-of-core（2026-12-20）**：本仓库范围是 core + extensions，不做 UI（`docs/011-scope-and-boundaries.md`）。本 issue 保留作未来 **外部 UI 插件** 的参考设计，不计入 `docs/006` SOTA 门禁。
> **2026-12-27 更新**：用户已批准启动 UI 开发；本稿保留作早期设计参考，正式实现与验收规格由 M7 issue `0803`–`0830`（C/S server 与 TUI 各模块） 承接（`docs/011` 与 ADR 0007 已更新范围）。


| 字段 | 值 |
|---|---|
| ID | 0801 |
| 插件 id | `ui.tui` |
| 插件类型 (PluginKind) | Frontend (TUI event-stream consumer) |
| 里程碑 | M6 |
| 优先级 | P2 |
| 状态 | deferred (out-of-core) |
| depends-on | #0701 |
| blocks | #0802 |
| labels | `area:ux`, `type:plugin`, `d9` |

## 1. 背景与目标

wonderful 是 headless-first：引擎与契约（#0701）先于 UI。TUI 的职责单一——**消费 `wf.event.v1` 事件流并渲染、接收键位、回发控制指令**，绝不拥有 turn 逻辑、不直接调用 provider、不做会话状态的真源。这一刀切是设计哲学的硬约束（`docs/000-vision.md`："Any UI … is a consumer of that stream, never a peer of the engine"）。

目标：提供一个全屏、鼠标可交互、可换主题的 TUI，具备 inline diff、plan 预览、状态栏、rewind UI；渲染与键位对标 grok pager 与 pi tui 的成熟度，但从架构上证明"UI 只是事件的投影"。

## 2. 参考实现剖析

- **grok-build**：pager 就是 ACP 客户端——它 spawn agent、initialize、认证并拿到通信通道（`refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:1`），会话级更新经 `x.ai/session/update` 这类扩展方法进入 TUI（`:20`）。键位文档区分 Simple 与 Vim 两种输入模式与完整键位表（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:1`），并明确 `@` 文件搜索、slash 菜单、补全下拉会"占用自己的导航键"（`:50`）。状态栏是一个可选底行，展示 model/context/cost/git 等（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/25-status-line.md:1`）。plan 模式是"先探索、把方案写入 plan 文件、`exit_plan_mode` 求批准"的只读阶段（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/19-plan-mode.md:1`）。rewind UI 以 `RewindPointInfo`/`RewindResponse` 描述可回滚点、目标索引、被回退/干净/冲突文件（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/rewind.rs:1`）。inline diff 由专门的 `xai-grok-pager-diff` 产出 `DiffHunk` 供 pager 渲染（`refs/grok-build/crates/codegen/xai-grok-pager-diff/src/lib.rs:1`）。主题集中在一个 `Theme` 结构、颜色不在别处硬编码（`refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1`）。
- **pi**：`packages/tui` 是一个"差分渲染 + 同步输出（CSI 2026）"的终端 UI 框架，特性含可换渲染器、鼠标/触控板导航、主题接口、内置组件（Text/Markdown/Image/Box/ScrollView 等）、inline 图片、autocomplete（`refs/pi/packages/tui/README.md:1`）。它把"渲染"做成组件树 + `render()`，与业务解耦——这与"UI 只消费事件"的方向一致。
- **claude-code-analysis**：其 REPL 是 Ink/React 全屏 TUI（见 `refs/claude-code-analysis/analysis/01-architecture-overview.md`），但 headless 是包装，UI 与引擎耦合较深——正是我们要避免的形态。
- **deepseek-harness**：ACP 明确"不提供 plan/title/todo/terminal 等展示卡"，把展示留给客户端（`refs/deepseek-harness/packages/acp/acp/README.md:175`）——反向印证"展示属于 UI，不属于协议/引擎"。

小结：grok 提供最完整的 TUI 交互范式（键位/状态栏/plan/rewind/diff/主题），pi 提供最干净的"组件树 + 差分渲染"框架分层。wonderful 取值于两者，但用更强的架构约束：TUI 只读事件、只发控制，不持有引擎逻辑。

## 3. wonderful 的 SOTA 设计

- 数据流单向：`wf-cli`/`wf-acp` 产出 `wf.event.v1` → `wf-tui` 订阅 → 渲染；用户输入变成 `ControlCommand`（steer/follow-up/interrupt/approval/cancel）回发，绝不直接改会话状态。
- 渲染对标 grok：全屏（alt-screen）+ 鼠标/滚轮、主题（`Theme` 集中、无散落颜色）、inline diff（复用工具结果的 `DiffHunk`）、plan 预览（只读渲染 plan 文件）、状态栏（model/context/cost/git/worktree/queue 段）、rewind UI（列出 checkpoint、显示被回退/冲突文件）。
- 键位对标 grok：Simple/Vim 双模式、翻页、turn 跳转、`@` 文件搜索与 slash 菜单各自占用导航键。
- 相对参考更强：以类型保证"UI 不 import engine"——`wf-tui` 的依赖只允许 `wf-core/events` + `wf-interop`，编译期即禁止调用 `wf-engine`。错误码复用 `WF8xxx`（interop 事件解码）。

## 4. 接口与契约

```go
// wf-tui — sketch

type View interface {
    Render(frame *Frame, state *UiState)
}

type UiState struct {
    Events RingBuffer[AgentEvent]
    Status StatusModel
    Plan   *PlanDoc
}

type ControlCommand interface{ isControlCommand() }

type ControlCommandSteer struct{ Text string }
type ControlCommandFollowUp struct{ Text string }
type ControlCommandInterrupt struct{}
type ControlCommandApprove struct{ ID string }
type ControlCommandCancel struct{}

func (ControlCommandSteer) isControlCommand()     {}
func (ControlCommandFollowUp) isControlCommand()  {}
func (ControlCommandInterrupt) isControlCommand()  {}
func (ControlCommandApprove) isControlCommand()   {}
func (ControlCommandCancel) isControlCommand()    {}

// 依赖约束（编译期强制）：wf-tui 不得依赖 wf-engine
func (s *UiState) Ingest(ev AgentEvent) // 只读投影
```

```toml
[plugins.ui.tui]
theme = "grok-night"       # grok-night | tokyo-night | terminal-default
vim_mode = false
mouse = true
status_line = ["model", "context", "cost", "git"]
```

不变量：`ingest` 只 append 到本地投影，不产生副作用；stale `TextDelta`（`gen` 过期）必须丢弃、不并入新 turn（对齐 `docs/002-architecture.md:86` 的 generation tagging）；TUI 崩溃不得影响引擎进程。

## 5. 验证方法

用 `wf-testkit`（#0901）的 PRT/PTY harness 驱动真实 `wf` 二进制：喂入固定 `wf.event.v1` 流，断言渲染出的屏幕单元格包含期望文本/状态栏段/diff 高亮；发送按键序列，断言回发的 `ControlCommand` 正确。另用编译期依赖测试证明 `wf-tui` 的可达依赖集合不含 `wf-engine`。

## 6. 测试方案

- L1 单测：`ingest_drops_stale_delta`、`status_segments_render`、`diff_hunk_to_inline_view`、`plan_preview_readonly`。
- L3 集成：`tui_renders_event_stream`、`tui_rewind_picker_lists_checkpoints`、`keymap_navigation_and_turn_jump`。
- L4 PTY e2e：`pty_alt_screen_enter_exit`、`pty_resize_redraw`、`pty_no_color_keeps_bold_dim`。
- L2 架构一致性：`tui_dep_graph_excludes_engine`（解析 `go list -deps ./...` 断言无 `wf-engine`）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0801-1 | 喂入固定 `wf.event.v1` 流后屏幕渲染出期望文本与工具结果 | `ui_tui::test_renders_event_stream` | ⬜ |
| AC-0801-2 | `wf-tui` 的可达依赖不含 `wf-engine`（架构约束） | `ui_tui::test_dep_graph_excludes_engine` | ⬜ |
| AC-0801-3 | 状态栏按配置渲染 model/context/cost/git 段 | `ui_tui::test_status_segments` | ⬜ |
| AC-0801-4 | 工具结果中的 edit 以 inline diff 渲染（新增/删除行着色） | `ui_tui::test_inline_diff_render` | ⬜ |
| AC-0801-5 | rewind UI 列出 checkpoint 并显示被回退/冲突文件 | `ui_tui::test_rewind_picker` | ⬜ |
| AC-0801-6 | 过期 `TextDelta` 被丢弃、不与新 turn 融合 | `ui_tui::test_drops_stale_delta` | ⬜ |
| AC-0801-7 | PTY 下 alt-screen 进入/退出与 resize 重绘正确 | `ui_tui::test_pty_alt_screen_roundtrip` | ⬜ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D9（工程质量）里的 TUI 维度：参考 TUI 强，但都与其引擎深度耦合（claude-code 尤其）；wonderful 的 TUI 通过**编译期依赖约束**证明自己是纯事件消费者，既获得 grok 级的交互完整度（键位/状态栏/plan/rewind/diff/主题），又保持"引擎可被无 UI 驱动"的 headless-first 承诺。这在四个参考里没有一家能同时声称。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:1` — pager 作为 ACP 客户端（spawn/initialize/channel）。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20` — `x.ai/session/update` 会话更新入 TUI。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:1` — Simple/Vim 双模式与键位表。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:50` — `@` 文件搜索/slash 菜单占用导航键。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/25-status-line.md:1` — 可选状态栏。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/19-plan-mode.md:1` — plan 模式阶段。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/rewind.rs:1` — rewind 点/响应结构。
- `refs/grok-build/crates/codegen/xai-grok-pager-diff/src/lib.rs:1` — inline diff hunk 构造。
- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1` — 主题集中、无散落颜色。
- `refs/pi/packages/tui/README.md:1` — 差分渲染/主题/组件/inline 图片/autocomplete 框架。
- `refs/deepseek-harness/packages/acp/acp/README.md:175` — ACP 不承载展示，展示属 UI。
- `docs/002-architecture.md:86` — 事件 generation tagging（stale delta 丢弃）。

## 10. 风险与回滚

- 风险：TUI 若偷偷直接调用引擎会破坏 headless-first 与可测试性。缓解：CI 的 `tui_dep_graph_excludes_engine` 编译期断言。
- 风险：PTY 渲染对终端能力敏感（NO_COLOR/宽字符/IME）。缓解：PTY e2e 覆盖 alt-screen/resize/NO_COLOR，后续项补 IME 与宽字符。
- 回滚：TUI 是可选插件，`disable=["ui.tui"]` 后 harness 仍以 headless（#0701）完全可用；UI 的任何回归都不影响引擎与契约。后续项：语音输入、minimal 渲染模式由 #0802 与后续 UX issue 承接。
