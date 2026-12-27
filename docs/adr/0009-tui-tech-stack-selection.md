# ADR 0009 — TUI 技术栈与渲染/辅助库选型

Status: accepted · 2026-12-27
关联: ADR 0007、issue 0805、0809（TUI 模块内实现）与 `docs/012-library-decisions.md`。

## Context

TUI 模块需要终端事件循环、屏幕渲染、布局/样式、Markdown 渲染、宽度计算、模糊匹配与测试 PTY。硬约束：
- **Reuse-first（AGENTS.md）**：不手写终端渲染、Markdown 解析、ANSI 截断、模糊匹配、PTY 分配；
- 许可证白名单 **MIT / Apache-2.0 / BSD**，维护期 ≤12 个月，纯 Go（保持 `CGO_ENABLED=0` 单静态二进制）；
- UI 是状态的纯投影（`UiState -> View`），不能是散布回调里直接改共享结构体的命令式写法；
- 支持中文宽字符、CJK 对齐、括号粘贴、鼠标滚轮与 alt-screen，避免闪烁。

## Candidate verification（2026-12-27 实测来源：pkg.go.dev + GitHub `go.mod` / `LICENSE` @ tag）

| 候选 | 最新版本（2026-12-27） | 许可证 | 状态与关键事实 | 结论 |
|---|---|---|---|---|
| `charm.land/bubbletea/v2` | **v2.4.1**（非 prerelease tag；GitHub tag `v2.4.1`） | MIT | 官方 `go.mod` `module charm.land/bubbletea/v2`、`go 1.26.0`；依赖 `ultraviolet`、`x/ansi`、`colorprofile`、`muesli/cancelreader`，纯 Go；`Model{Init,Update,View() View}`。`WithOutput`/`WithoutRenderer` 支持无终端测试 | **选用** |
| `github.com/charmbracelet/bubbletea` | v1.3.11 | MIT | pkg.go.dev 明确标注 **deprecated**，指向 `charm.land/bubbletea/v2` | **禁用** |
| `github.com/charmbracelet/bubbletea/v2` | v2.0.0-beta.6 | MIT | 非正式模块路径且为 beta 预发布 | **禁用** |
| `charm.land/lipgloss/v2` | **v2.1.1** | MIT | `NewStyle`/`Place`/`JoinHorizontal`/`Width`/`Height`，处理 ANSI 与 CJK 宽字符测量 | **选用** |
| `charm.land/bubbles/v2` | **v2.2.2** | MIT | `module charm.land/bubbles/v2`，发布 2026-11-20；组件复用 `sahilm/fuzzy`、`go-runewidth`、`uniseg` | **选用**（按需取组件） |
| `charm.land/glamour/v2` | **v2.1.0**（发布 2026-12-01） | MIT | `module charm.land/glamour/v2`，基于 `yuin/goldmark` + `alecthomas/chroma/v2` 渲染终端 Markdown；旧 `github.com/charmbracelet/glamour` v1.0.1 已废弃 | **选用**（缓存块级渲染，避免每帧全文重排） |
| `github.com/rivo/tview` | 最新 tag `v0.42.0` | MIT | 官方 README 指定 `go get github.com/rivo/tview@master`，并明言为兼容可能改变内部行为；回调驱动改 widget | **不选** |
| `github.com/gdamore/tcell/v2` | **v2.13.10** | **Apache-2.0**（`LICENSE` 已核实） | 底层 cell buffer + `SimulationScreen` 很扎实，但需要自己写组件/焦点/布局/输入框 | **备选底层**（仅当 bubbletea 屏幕后端遇到阻塞缺陷时通过渲染适配层引入） |
| `github.com/sergi/go-diff` | v1.4.0（已在 go.mod indirect） | MIT | 已在依赖图；对比 Grok `similar` 的 DiffHunk 概念 | 评估后于 0825 选定（不手写 diff） |

## Decision

1. **核心栈**：`charm.land/bubbletea/v2` v2.4.1 + `charm.land/lipgloss/v2` v2.1.1 + `charm.land/bubbles/v2` v2.2.2。
   - 只使用官方新模块路径（`charm.land/*`），锁 semver 正式版，更新走 `go.mod` 显式 PR。
2. **渲染模型**：遵循 bubbletea v2 `Model` 契约的变体——业务层实现纯函数 `Reduce(state, msg) (state, []Effect)`，`Effect` 由 adapter 翻译成 bubbletea `Cmd`，网络 I/O 永不进 reducer。理由：TUI 的所有正确性都可在无终端单测中机械证明。
3. **辅助库（全部写进 `tui/go.mod`，在 `docs/012` 登记）**：
   - Markdown：`charm.land/glamour/v2` v2.1.0（按块缓存渲染结果；引入前跑 `go-licenses` 与 `govulncheck` 核对全部传递依赖）。
   - ANSI 安全截断/宽度：`github.com/charmbracelet/x/ansi` v0.12.0（bubbletea v2.4.1 解析的精确版本；v0.12.2 在当前 proxy 上 sum.golang.org 查询 Bad Gateway）（`StringWidth`/`Truncate`/`Cut`，绝不按字节截断含 ANSI 字符串）；许可证已在 `charmbracelet/x` 仓库根 `LICENSE` 核实为 MIT。CJK 宽度依赖 bubbletea/lipgloss 已用的 `go-runewidth` 与 `uniseg`。
   - 模糊匹配：优先复用 `tui` 组件内置筛选或仓库已有的 `github.com/sahilm/fuzzy` v0.1.3（bubbles v2.2.2 也用它），不手写模糊算法。
   - PTY 测试：复用仓库已有 `github.com/creack/pty` v1.1.24 + 自写轻量 ANSI 屏幕网格断言（或 bubbletea 自带虚拟 screen 测试 API），不引入 Node/expect 运行时。
4. **终端能力适配**：启动探测颜色能力（TrueColor / 256 / 16）与 OSC 11 背景亮度以自动选 light/dark 主题（对标 Grok `Theme::quantized` 与 `osc11`：`refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:4`–`:8`）；默认 alt-screen 全屏，预留主屏内联 renderer（对标 pi `TUI` 双实现 `refs/pi/packages/tui/README.md:7`）。

## Risks & follow-ups

- bubbletea v2 基于 `ultraviolet`，API 与 v1 有差异（如 `View()` 返回 `View` 结构体而非纯 string），开发 0805 时必须先跑通最小 PTY 样例并 pin 精确版本。
- `govulncheck` / `go-licenses` 工具在本机未安装，落地引入依赖前须安装或通过 CI job 执行（AGENTS.md 硬约束 5）。

## 落地校准（2026-12-27，0805）

实测 Go proxy 解析结果：`x/ansi@v0.12.2` 与 glamour 默认的旧版 `ultraviolet` 在 sum.golang.org 上返回 Bad Gateway；
`tui/go.mod` 锁 `x/ansi v0.12.0` 与 `ultraviolet v0.0.0-20261204153200-39a299002c94`（与 bubbletea v2.4.1 一致），
四个主模块版本（bubbletea v2.4.1 / lipgloss v2.1.1 / bubbles v2.2.2 / glamour v2.1.0）不变。
