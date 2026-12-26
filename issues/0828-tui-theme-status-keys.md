# 0828 — tui.theme-status-keys: 主题量化、状态栏与 Simple/Vim 键位系统

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0828 |
| 插件 id | `tui.theme-status-keys` |
| 插件类型 (PluginKind) | Theme, Status Line & Keymap System |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0805, 0820, 0821 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `charm.land/lipgloss/v2` 颜色 profile 能力；配置解析用已有 TOML 支持（tui 内独立 go.mod 可引 `pelletier/go-toml/v2` MIT） |

## 1. 背景与目标

好看的 TUI 不能是写死的配色与零散的快捷键判断。用户可能用浅色终端、16 色老终端、tmux/SSH，或者习惯 Vim 键位；
状态栏要展示模型、上下文占用、耗时、目录/git，且长字段不能挤爆一行。本 issue 统一 Theme 量化、状态栏 items 配置与 Simple/Vim 键位上下文系统。

## 2. 参考实现剖析

- **grok-build**：`Theme` 集中全部颜色并在启动按终端能力 `quantized` 量化（`refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1`–`:8`），
  主题枚举含多套暗色主题、`Auto`（跟随系统外观）、`Terminal`（背景用 `Reset`，深浅终端通用）（同文件 `:29`–`:39`）。
  键位系统：`Simple` 默认（方向键导航、Shift+Arrow 跳 turn、空格聚焦输入框、任意字母自动聚焦输入框）与 `Vim`（`j/k` 导航、`h/l` 折叠展开、`H/L` 跳 turn、`i`/`Tab`/`Space` 聚焦输入框）；
  单字母绑定仅在 Vim 模式生效，方向键、Tab、Esc、Space、PageUp/Down、所有 Ctrl+字母在两种模式都生效（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:9`–`:23`）。
  状态栏：可选底行，内置项按用户列出顺序展示、超长省略 `…`（目录/会话名上限 40 列、模型名上限 30 列）；`cost` 低于 $0.005 隐藏以免显示误导的 `$0.00`；`context` 接近自动压缩阈值或 80% 时变琥珀色（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/25-status-line.md:10`–`:24`）。
- **pi**：主题接口传给各组件（`refs/pi/packages/tui/README.md:13`），组件本身不绑死主题色。
- **claude-code-analysis**：主题与键位设置在设置层管理，与 REPL 组件耦合较深。
- **deepseek-harness**：主题/键位纯属 UI 层（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：Theme 量化在入口处一次完成（View 里只拿 `Theme` 值），键位解析是**按上下文分层的纯函数 `ResolveKey(key, ctx) Action`**，状态栏是字符串 item 数组拼接 + 逐项截断。

## 3. wonderful 的 SOTA 设计

1. **Theme 与量化**：
   - 在 0805 基础上提供 4 套内置主题：`wonderful-night`（默认深色）、`wonderful-day`（浅色）、`tokyo-night`、`terminal`（背景 Reset 通用）+ `auto`（根据 OSC 11 或环境探测结果映射到 night/day）。
   - `Quantize(theme, profile)`：`profile` 取 `truecolor` / `ansi256` / `ansi16` / `mono`，用 lipgloss/colorprofile 或纯映射表把颜色降级（所有 `Theme` 字段仍是非空字符串）。
   - 配置在 `tui` 的 `config.toml`：`[ui] theme = "auto"`、`vim_mode = false`、`status_line = ["model","context","turn-timer","cwd"]`。
2. **状态栏纯函数 `RenderStatusLine`**：
   - 支持 item 集合：`model`（模型名，超 30 列截断）、`context`（如 `34% ctx`，>80% 或超阈值时用 `NeedsInput`/琥珀色高亮）、`cwd`（basename，超 40 列截断）、`git`（当前分支，server 在 roster 或 session meta 提供；未知则省略该项）、`turn-timer`（运行中且 ≥1s 显示如 `12s`）、`session-name`（有 title 才显示）、`connection`（非 Ready 时强制在左侧显示 `[reconnecting…]` 或 `[offline]` 徽章，即便其它项被省略也不省掉连接状态）。
   - 所有 item 之间以 ` │ ` 分隔；总长度超过终端宽度时从低优先级 item 开始丢弃（顺序：`git` → `turn-timer` → `cwd` → `session-name` → `model` → `context`），始终保留连接徽章（若有）且不超宽；不要直接粗暴切尾造成 `context` 被截半。
3. **Simple/Vim 键位上下文解析器 `ResolveKey`**：
   - 上下文优先级（从高到低）：`CtxModal`（权限/ask/plan 弹窗）→ `CtxAutocomplete`（slash/`@` 补全下拉）→ `CtxDashboard`（dashboard 列表/dispatch，有自己的规则见 0822/0823）→ `CtxPrompt`（详情页输入框聚焦）→ `CtxScrollback`（详情页转录导航）。
   - 通用键（所有模式有效）：`Ctrl+C`（双击或当前无弹窗时退出 TUI——第一次按提示 `Press Ctrl+C again to quit` 1.5s 内有效，避免误触退出丢失交互）、`Esc`（各层自定义，绝不误清草稿）、`PageUp`/`PageDown`、`Tab`、`Ctrl+L`（强制全屏重绘）。
   - `Simple`（`vim_mode=false`）：`CtxScrollback` 中 `↑/↓` 移动选择、`Shift+↑/↓` 跳上/下 turn、`Space` 聚焦输入框；普通可打印字母键**自动聚焦输入框并把该字符写入草稿开头**（对齐 Grok Simple 模式习惯 `03-keyboard-shortcuts.md:11`）。
   - `Vim`（`vim_mode=true`）：`CtxScrollback` 中 `j/k` 下/上选、`h/l` 折叠/展开当前工具卡片、`H/L` 上/下 turn、`Home`/`End` 顶部/底部、`i`/`Tab`/`Space` 聚焦输入框；输入框聚焦时 `j/k` 等恢复为普通输入字符（绝不在打字时触发 Vim 动作！）。

## 4. 接口与契约

```go
type KeyContext int
const (
    CtxModal KeyContext = iota
    CtxAutocomplete
    CtxDashboard
    CtxPrompt
    CtxScrollback
)
type KeyStroke struct{ Key string; Rune rune; ModCtrl bool; ModShift bool; ModAlt bool }
type KeyAction int // 枚举：ActMoveUp, ActMoveDown, ActFold, ActExpand, ActFocusPrompt, ActInsertRune, ActCancel, ActQuit, ...
func ResolveKey(ks KeyStroke, ctx KeyContext, vimMode bool) KeyAction
```

不变量：(1) `CtxPrompt` 下任何普通字母（含 `j/k/i/h/l`）都返回 `ActInsertRune` 而非导航动作；
(2) `Vim` 专属单字母动作在 `vimMode=false` 的 `CtxScrollback` 中绝不触发折叠/Vim 动作（普通字母按 Simple 规则转 `ActFocusPromptAndInsert`）；
(3) `RenderStatusLine` 在任意宽度 ≥10 下输出列宽 `<= width` 且换行数为 0。

## 5. 验证方法

1. 模式矩阵测试：遍历所有内置字母与组合键在 5 个 `KeyContext` × 2 个 `vimMode` 组合下的动作，断言符合规则表（特别是 `CtxPrompt` 永不触发导航、`Simple` 不触发 `j` 移动而选择聚焦输入）。
2. 状态栏截断测试：构造超长模型名（60 字）、超长中文目录名，在宽 20、60、100 列下断言列宽 ≤ width、单行、`context` 项始终优先于 `git` 保留。
3. 主题量化测试：同一深色 `Theme` 分别量化到 truecolor/ansi256/ansi16/mono，断言字段非空、无异常转义，且 mono 下无颜色码。

## 6. 测试方案

- **L1 单测**：`TestKeymapContextsAndModesExhaustive`、`TestStatusLineOverflowDropsLowPriorityFirst`、`TestThemeQuantizeProfiles`。
- **L5 golden**：`TestStatusLineGoldenWithAndWithoutGit`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0828-1 | Simple/Vim 在 5 个上下文中的键位映射符合定义，`CtxPrompt` 输入 `j/k` 永远作为文字输入 | `TestKeymapContextsAndModesExhaustive` | ⬜ |
| AC-0828-2 | 状态栏超宽时按优先级丢弃 item 而非截坏关键项，任意宽度单行且不超宽 | `TestStatusLineOverflowDropsLowPriorityFirst`、`TestStatusLineGoldenWithAndWithoutGit` | ⬜ |
| AC-0828-3 | 颜色按 TrueColor/256/16/mono 量化且所有颜色来自 `Theme` | `TestThemeQuantizeProfiles` | ⬜ |
| AC-0828-4 | 内置主题（night/day/terminal/auto）与 `theme`/`vim_mode`/`status_line` 配置解析正确 | `TestThemeConfigAndAutoResolve` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok 键位表与状态栏 | wonderful（本 issue） |
|---|---|---|
| 键位规则 | 文档规则清晰，Rust 多处 match | 集中纯函数 `ResolveKey` + 全矩阵穷举测试 |
| 状态栏超宽 | 目录/模型单项截断 | item 优先级丢弃 + 单项截断，连接状态永不丢 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1` — 颜色集中 Theme。
- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:7` — 启动按终端能力量化。
- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:35` — `Terminal` 背景 Reset 主题。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:9` — Simple/Vim 模式定义。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:18` — 单字母绑定只在 Vim 模式生效。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/25-status-line.md:15` — 状态栏排序与截断宽度。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/25-status-line.md:21` — context 80% 琥珀色提示。
- `refs/pi/packages/tui/README.md:13` — 主题接口。

## 10. 风险与回滚

- 风险：双键序列（如 `gg`）在纯单次 `ResolveKey` 中需要等待状态 → 首版顶部/底部直接用 `Home`/`End`，减少状态面；后续需要 Vim `gg` 时在 reducer 内加显式 prefix 状态与超时测试。
- 回滚：状态栏配置空列表只显示连接状态与快捷键提示。
