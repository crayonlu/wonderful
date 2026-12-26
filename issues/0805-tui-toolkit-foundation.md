# 0805 — tui.toolkit: TUI 技术栈落地、终端渲染与宽度基础层

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0805 |
| 插件 id | `tui.toolkit` |
| 插件类型 (PluginKind) | Frontend Toolkit Foundation |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0804 |
| blocks | 0821, 0822, 0828 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | `charm.land/bubbletea/v2` v2.4.1 + `charm.land/lipgloss/v2` v2.1.1 + `charm.land/bubbles/v2` v2.2.2（均 MIT）；宽度用 `x/ansi`；复用 `creack/pty` |

## 1. 背景与目标

UI 开发前必须把 TUI 的运行底座定死并验证：用哪个库、怎么把「纯状态 → 屏幕」做成可单测的纯函数、中文宽字符怎么对齐、
终端不支持 TrueColor 时怎么降级颜色。若随便选库（例如选到官方已弃用的 bubbletea v1 路径），或自己手搓 ANSI 宽度截断把中文切花，后面十几个 TUI issue 都会返工。

## 2. 参考实现剖析

- **grok-build**：颜色全部集中在 `Theme` 结构体，其他地方不硬编码颜色，启动时按终端能力把 RGB 量化到 256/16 色（`refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1`–`:8`），
  并提供背景为 `Reset` 的 `Terminal` 主题以在浅色和深色终端都清晰（同文件 `:35`）。
- **pi**：`pi-tui` 是自带差分渲染与同步输出（CSI 2026）的终端 UI 框架（`refs/pi/packages/tui/README.md:3`），共享 `TUI` 接口支持主屏与 alt-screen 两种可替换 renderer（同文件 `:7`），
  处理大段粘贴的折叠标记（`:11`），并使用 Kitty 键盘协议 flags 查询（`refs/pi/packages/tui/src/terminal.ts:19`）。
- **claude-code-analysis**：Ink/React 加载开销大，普通快速命令刻意不加载它（`refs/claude-code-analysis/analysis/01-architecture-overview.md:108`）。
- **deepseek-harness**：渲染策略完全归客户端自己负责，协议不带展示卡（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：Go 生态里 `bubbletea` v2 + `lipgloss` v2 提供成熟事件循环与宽度安全样式；我们不应自研终端渲染器，但必须把框架封在窄接口之后保证未来可换。

## 3. wonderful 的 SOTA 设计

1. **选型落地（ADR 0009）**：`tui/go.mod` 使用 `charm.land/bubbletea/v2`（v2.4.1）、`charm.land/lipgloss/v2`（v2.1.1）、`charm.land/bubbles/v2`（v2.2.2）；
   Markdown 用 `charm.land/glamour/v2`（v2.1.0）。禁止引入已废弃的 `github.com/charmbracelet/bubbletea`（v1）与 `github.com/charmbracelet/glamour` v1 路径。
2. **三层结构**
   - `view` 纯函数渲染：业务 `Render(state ViewState, size Size, theme Theme) string` 不读环境变量、不读全局变量、不发网络请求。
     所有颜色来自 `Theme` struct（内置 Dark/Light/TerminalDefault 三套）。
   - `term` 能力探测与降级：OSC 11 查询背景亮度（或环境变量回退）判 light/dark；颜色能力 TrueColor → 256 → 16 量化；`NO_COLOR` 时只保留结构排版。
   - `app` 薄 adapter：把 bubbletea `Msg` 映射到业务 `Msg`，`Cmd` 只做 I/O，业务 reducer 纯同步。
3. **宽度与对齐安全层（`textutil`）**：所有截断、水平拼接、padding 封装 `lipgloss.Width`/`Place` 与 `x/ansi` 的 `Truncate`/`Cut`，
   禁止用 `len(s)` 或 `s[:n]` 直接截断字符串。中文按 2 列、组合字符按 0 列计算，截断超出以 `…` 收尾且不残留半个 ANSI 序列。
4. **测试渲染器**：直接调用纯 `Render` 生成字符串做 golden 快照（沿用仓库惯例 `UPDATE_GOLDEN=1`，golden 放 `tui/tests/testdata/`），再加 `creack/pty` 跑真实二进制启动/退出 smoke。

## 4. 接口与契约

```go
type Size struct{ Width, Height int }
type Theme struct {
    Name string
    FG, Muted, Accent, Working, NeedsInput, Success, Danger, Bg string
}
func Render(state ViewState, size Size, theme Theme) string // 纯函数

// textutil 契约
func Width(s string) int                // 可见列宽（忽略 ANSI，CJK=2）
func Truncate(s string, max int) string // 截断补 "…"，列宽 <= max，ANSI 闭合
func Pad(s string, width int) string
```

不变量：(1) 对任意 `size.Width >= 1`，`Render` 输出的每一行 `Width(line) <= size.Width`；
(2) 任意 Unicode 字符串（含 emoji、组合音标、中文、ANSI 色码）经 `Truncate(s, n)` 后列宽 `<= n` 且 ANSI 闭合；
(3) 业务渲染源码禁止出现 `\x1b[` 颜色字面量。

## 5. 验证方法

1. Property 测试：随机生成 500 个混合中文/emoji/ANSI 的字符串与宽度 1..200，断言 `Width(Truncate(s,n)) <= n` 且 ANSI 闭合。
2. 金标渲染测试：固定 `ViewState`（中英混排、长路径、多状态颜色）在 80×24、40×12、120×40 三种尺寸渲染 golden，断言每行宽度不超上限。
3. 静态源码扫描测试：`view/` 目录除白名单文件外零 `\x1b[` 颜色字面量。
4. 真实 PTY smoke：用 `creack/pty` 启动 TUI 占位二进制，发送 `q`，断言 2 秒内 exit 0 且终端模式恢复。

## 6. 测试方案

- **L1 单测**：`TestTextUtilWidthAndTruncateCJK`、`TestRenderUsesOnlyThemeColors`、`TestRenderLinesFitWidth`、`TestToolkitModuleUsesOfficialPaths`。
- **L5 golden**：`TestRenderGoldenAcrossSizes`（80/40/120 列）。
- **L7 property**：`TestProptestTruncatePreservesANSIAndWidth`（500 组）。
- **L4 二进制 e2e**：`TestTuiBinaryPtyStartupQuit`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0805-1 | `tui/go.mod` 使用 `charm.land/bubbletea/v2`、`lipgloss/v2`、`bubbles/v2` 正式版本且零废弃模块路径 | `TestToolkitModuleUsesOfficialPaths` | ⬜ |
| AC-0805-2 | 任意 Unicode/ANSI 输入经 `Truncate` 后列宽 ≤ 上限且 ANSI 闭合 | `TestProptestTruncatePreservesANSIAndWidth`、`TestTextUtilWidthAndTruncateCJK` | ⬜ |
| AC-0805-3 | 80/40/120 三种宽度下渲染每行均不超宽且 golden 字节一致 | `TestRenderGoldenAcrossSizes`、`TestRenderLinesFitWidth` | ⬜ |
| AC-0805-4 | 颜色只来自 `Theme` 并支持 TrueColor/256/16 量化，业务代码零硬编码 ANSI 颜色 | `TestRenderUsesOnlyThemeColors` | ⬜ |
| AC-0805-5 | 真实 PTY 中 TUI 启动并响应 `q` 干净退出，终端状态恢复 | `TestTuiBinaryPtyStartupQuit` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok pager (ratatui) | pi (自研 pi-tui) | wonderful（本 issue） |
|---|---|---|---|
| 渲染框架 | Rust ratatui | 自写差分渲染（维护面大） | 成熟 Elm bubbletea v2 + 纯函数状态包装 |
| 主题与能力 | Theme 集中 + 启动量化（`theme/mod.rs:7`） | 主题接口 | 同等 Theme 集中 + 量化 + 宽度安全 golden |
| 中文宽度 | unicode-width | 宽度工具 | property 测试强制 CJK/emoji/ANSI 不变量 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1` — 颜色只来自 Theme。
- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:4` — 按终端能力量化。
- `refs/pi/packages/tui/README.md:3` — 差分渲染与同步输出。
- `refs/pi/packages/tui/README.md:7` — 可互换渲染器接口。
- `refs/pi/packages/tui/README.md:11` — bracketed paste。
- `refs/pi/packages/tui/src/terminal.ts:19` — Kitty 键盘协议 flags。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:108` — Ink/React 加载开销。
- 库元数据：<https://pkg.go.dev/charm.land/bubbletea/v2>、<https://github.com/charmbracelet/bubbletea/blob/v2.4.1/go.mod>（2026-12-27 检索）。

## 10. 风险与回滚

- 风险：bubbletea v2 `View()` 返回 `View` 结构体 API 与 v1 不同 → 先 pin v2.4.1 并跑通 PTY smoke。
- 风险：glamour 传递依赖较多 → 隔离在独立 `tui` module，不进 `wf` 主二进制；引入前跑 `govulncheck` 与 `go-licenses`。
- 回滚：代码全在独立 `tui/` module 内，删除即完全回滚。
