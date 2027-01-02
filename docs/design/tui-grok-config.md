# Grok Build 风格 TUI 配置兼容

## Problem

`wf-tui` 原先只读取 `~/.wonderful/tui.toml` 里的 3 个 `[ui]` 字段（`theme`、`vim_mode`、
`status_line` 字符串数组），而 Grok Build 用户习惯在 `config.toml` 中配置 `[ui]` / `[keys]` /
`[features]`（含 `[ui.status_line]` 表）、`keybindings.toml` 以及丰富的滚动/显示偏好。用户希望
这些 TUI 配置项在 `wf` 中同样受支持且真正生效，而不是静态解析后闲置。

## Plan

- **配置分层与位置**：`tui/config` 新增 `LoadMerged(tuiPath, mainConfigPath, get)`。先读主配置
  `WF_CONFIG`（默认 `~/.wonderful/config.toml`）的 `[ui]`/`[keys]`/`[features]`/`[scrollback.display]`，
  再用 `WF_TUI_CONFIG`（默认 `~/.wonderful/tui.toml`）逐字段覆盖，最后应用 `WF_*` 环境变量。
  每个文件用指针字段解码以区分“未设置”与“零值”。语法/类型错误返回带 `WF0828` 的错误并在启动横幅展示。
- **支持的配置项（均映射到真实实现）**：
  - `[keys] vim = "off" | "nav" | "all"`（兼容旧 `ui.vim_mode` 布尔值，同文件 `keys.vim` 优先）：
    `nav` 开启滚动区/Dashboard/picker 的 Vim 导航；`all` 额外开启 prompt 的 Insert/Normal 编辑模式
    （`Esc` 进入 Normal，`i`/`a`/`A`/`o`/`O` 回 Insert，支持 `h/j/k/l/w/b/0/$/x` 与 Enter 发送，
    页脚标签显示 `[NORMAL]`）。`/vim-mode [off|nav|all]` 运行时设置，裸 `/vim-mode` 保持 wf 既有的
    Simple↔Vim 导航切换契约。
  - `ui.theme`（`terminal` / `dark` / `light` / `mono` / `auto`）+ `auto_dark_theme` / `auto_light_theme`：
    `auto` 通过 `WF_APPEARANCE`/`GROK_APPEARANCE`/`COLORFGBG`/macOS `defaults AppleInterfaceStyle`
    判断系统深浅色并映射到对应主题；`light` 使用蓝色主强调色保证浅底对比度；`NO_COLOR` 始终强制 Mono。
    `/theme [name]` 支持运行时切换或循环。
  - `ui.compact_mode`（`BlockGap = 0` 去掉条目间空行，`/compact-mode` 运行时切换）、
    `ui.show_thinking_blocks`（`false` 时 thinking 只显示一行无预览的 `◇ thinking`）、
    `ui.tool_call_density`（`compact-all-grouped` 默认保持 wf 现状；`detailed` 默认展开工具输出和 diff；
    `compact-shells` 默认展开 shell 类工具输出；`compact-ungrouped`/`compact-grouped` 紧凑卡片；
    `Enter`/`h`/`l` 手动折叠始终优先于密度默认值，`/density [level]` 运行时切换）、
    `ui.max_thoughts_width`（40–500 限制思考块换行宽度）、`tab_width`（`[ui]` 或 `[scrollback.display]`，
    1–16，作用于代码块 tab 展开）。
  - `ui.page_flip_on_send`（`true` 时发送后把刚发送的用户 prompt 钉在视口顶部且脱离自动吸底，
    使用 `RenderPinnedViewportLines` 支持底部未填满一屏时的顶部钉住；用户一滚动或按 `End` 即恢复正常
    滚动模型）、`ui.multiline_default`（`true` 时 Enter 换行、Shift+Enter/Alt+Enter 发送，作用于会话和
    Dashboard composer）、`ui.follow_up_behavior`（`steer` 默认保持 wf 现状，`queue` 时运行中按 Enter
    改为排队 follow-up，页脚提示同步切换）。
  - `ui.double_escape`（`rewind` 时空闲且空草稿、已有会话条目时 1.5s 内连按两次 `Esc` 打开 `/rewind`，
    `none` 默认保持原行为）、`ui.single_ctrl_c_quit`（`true` 时无面板、无草稿、非运行状态单击 `Ctrl+C`
    直接退出；默认 `false` 保留二次确认）、`ui.default_selected_permission`（`allow_once` 默认不改
    初始第 0 项，`reject`/`allow_command_always`/`always_allow_all_sessions` 预选对应选项）。
  - 滚动参数：`ui.scroll_lines`（1–10）、`ui.scroll_speed`（1–100，50 对应 1.0x，分段映射 0.1x–6.0x）、
    `ui.invert_scroll`（反转滚轮方向）、`ui.scroll_mode`（`auto`/`wheel`/`trackpad` 解析保留）。
  - `ui.shortcut_hints`（`minimal` 时空闲空草稿只显示 `? help`，一旦输入或开始运行自动恢复完整上下文提示）。
  - `[ui.status_line]` 表（同时兼容旧 `status_line = [...]` 数组）：`type = "builtin" | "command" |
    "disabled"`、`items`、`command`、`padding`（0–16）、`refresh_interval`（秒）。
    `command` 类型异步通过 `sh -c` 执行脚本，stdin 传入 Grok 结构的 JSON（`session_id`/`model`/
    `workspace`/`context_window`/`turn`/`trigger` 等，`encoding/json/v2`），10s 超时、64 KiB 输出上限、
    最多 5 行、只保留 SGR 颜色并剔除光标控制序列、剥离 `WF_SERVER_TOKEN`/`BASH_ENV`；状态行渲染在
    composer 上方的独立区域（仅在配置 command 且有输出时出现，不影响默认布局行高）。防抖 300ms、
    运行期间不并发重入，`refresh_interval` 支持定时刷新且刷新失败保留上次输出。另支持
    `WF_STATUS_LINE_TYPE`/`WF_STATUS_LINE_COMMAND` 环境变量。
  - `[features] keybindings = true`（或 `WF_KEYBINDINGS=1`）开启 `keybindings.toml`（默认
    `~/.wonderful/keybindings.toml`，可用 `WF_KEYBINDINGS_FILE` 指定）：支持 Grok 的 `always`、
    `agent_screen`、`scrollback_focused`、`dashboard_focused` 表及其中对应 wf 真实功能的动作（约 30 个），
    键值接受字符串、数组或 `[]`（解绑）。条目按 Grok 规则替换该动作的全部默认按键；同表冲突、未知动作、
    在 `always`/`agent_screen` 绑裸字母等非法配置会拒绝整个文件、保留默认按键并显示 `WF0846` 错误。
    滚动区/Dashboard 的裸字母绑定遵循 Vim 导航开关。
- 新增独立小包 `tui/keybinds` 与 `tui/statusline`，`go-toml/v2` 从间接依赖提升为直接依赖（版本不变，
  不新增第三方依赖）。不触碰 `wf.server.v1` 协议与 `wf-core`。

### 交互式设置面板 `/settings`

参考 Grok Build 的 Settings 弹窗（官方文档 + 本机 Grok 二进制字符串核实分类与快捷键提示）：

- **入口与别名**：`/settings`（别名 `/config`、`/preferences`、`/prefs`，均可带可选初始过滤词如
  `/settings theme`）、`F2` / `Ctrl+,`（Agent 屏幕，再按一次或按 `Esc` 关闭），以及
  `keybindings.toml` 里的 `open_settings` 动作（`agent_screen` 表）。帮助页新增 `F2 · Ctrl+,` 条目。
- **布局（对照本机 Grok Build 2.0.31 实际渲染截图重做）**：
  - 方角卡片 `┌─ Settings ───... [✗] ─┐`（选择器详情页面包屑标题 `┌─ Settings › <名称> ─... [✗] ─┐`），
    右上角 `[✗]` 可点击关闭；卡片固定占满 composer 上方高度，不随内容多少忽高忽低。
  - 顶部 `/ to search` 搜索行 + 通栏分隔线（按 `/` 进入 `search: <query>▏` 输入态），下方为**单一
    连续滚动列表 + 内联分组标题**（`  Appearance ──────`、`  Mouse ──────`、`  Editor & Input ──────`），
    不用顶部分段 Tab 栏。
  - 行前缀 `▸`；选中行在彩色模式下用 accent 粗体 `▸` + 粗体标签（无背景色块，保持 `wf` 透明画布契约），
    NO_COLOR 下用 `❯` 区分且整屏 0 SGR 转义。值列严格右对齐：Bool 只显示 `On`/`Off`（无 `›`），枚举显示
    `值  ›`，尾部留白与 Grok 一致（值尾到右边框固定 6 列）。
  - **二级选择器详情页**（`Enter` 或 `→` 打开枚举项）：顶部面包屑 + 加粗设置名 + 多行灰色说明段落 +
    `●`（当前已生效值）/`○`（其他选项）`名称 · 描述` 单选列表（光标所在标签加粗，描述悬挂缩进对齐）。
    `Enter`/`Space` 应用并回到主列表，`Esc` 取消不写盘。
  - 卡片底部内置 Grok 式居中的 `|` 分隔按键提示行（键名加粗、描述置灰，搜索/选择器模式提示词同步切换），
    上方显示 `Tip · <当前行说明>`（保存后短暂显示 `Saved · tui.toml`），全局底栏只保留状态元数据。
- **21 个真实配置项**：
  - `Appearance`：Theme、Auto dark theme、Auto light theme、Compact mode、Show thinking blocks、
    Tool call density、Snap prompt to top on send、Shortcut hints、Status line（builtin/disabled，
    配置了外部脚本时提供 command 项）、Max thoughts width（0 或 40–500）、Code tab width（1–16）。
  - `Mouse`：Scroll speed、Scroll input（auto/wheel/trackpad；trackpad 在未设 scroll_lines 时按
    1 行平滑滚动）、Scroll lines（0 表示用速度倍率）、Invert scroll。
  - `Editor & Input`：Vim keys（off/nav/all，写入 `[keys] vim`）、Start in multiline、Follow-up behavior、
    Double Esc、Single Ctrl+C quit、Default selected permission。
- **交互（与 Grok Settings 一致）**：
  - `↑/↓` 或 `j/k` 移动（分组标题不参与选择），`g/G` 顶/底，`Tab`/`Shift+Tab` 跳到下一/上一分组的第一个设置。
  - `Space` 快速切换/步进当前值（立即写盘），`Enter`/`→` 打开详情选择器（Enum）、数字输入（Int）或切换（Bool），
    `←/→` 在普通模式步进。
  - 按 `/` 进入搜索输入态：`Backspace` 编辑、`Enter` 提交过滤（回到快捷键模式）、`↑/↓` 可边输入边移动、
    `Esc` 清空过滤（再按 `Esc` 关闭弹窗）。因为平时不处于输入态，`d` 可像 Grok 一样直接重置选中项
    （`Ctrl+R` 也作为别名保留），重置即从 `tui.toml` 删除该键并重载合并配置。
  - 鼠标：第一次点击行选中、再次点击编辑/切换；详情选项单击直接应用；滚轮移动；点 `[✗]` 或卡片外关闭。
- **实时生效与持久化**：任何修改立即应用到当前 Model（含主题、渲染缓存、Vim 模式、多行输入、
  滚轮参数等），并原子写入 `WF_TUI_CONFIG`（默认 `~/.wonderful/tui.toml`，0600 权限，临时文件 +
  rename）。写入时保留文件里已有的其他表和键（如 `[ui.status_line]`、`[features]`），若原文件
  TOML 损坏则拒绝覆盖并报 `WF0828`。保存后重新调用 `loadUIConfig` 加载合并配置，保证与启动时行为一致。

### 页面左右留白配置与 Grok 风格 `/` 面板

- **页面两侧留白（`[ui]`）**：
  - `ui.outer_hpad`（整数 `-1`–`64`，默认 `-1` 表示 `Auto`）：`0` 贴边，`1` 两侧各留 1 格，以此类推。
    单独设置 `outer_hpad` 时默认取消 128 列居中上限，让内容真正铺满到指定边距；也可搭配 `ui.max_content_width`。
  - `ui.max_content_width`（整数，默认 `128`，`0` 表示铺满两侧留白内的全部宽度）：限制居中画布的最大列宽。
  - 环境变量 `WF_OUTER_HPAD`、`WF_MAX_CONTENT_WIDTH` 可覆盖文件值。布局计算改为 `Model` 方法（
    `m.layoutPad` / `m.contentWidth`），header、transcript、composer、footer、`/` 面板共享同一列网格，
    无全局可变状态、无测试竞态。两项也已加入 `/settings` 的 Appearance 分组（`Page outer padding`、
    `Max content width`），可实时调整并写盘。
- **`/`、`@`、参数补全面板改为 Grok Build 内联列表样式**（对照本机 Grok 2.0.31 实拍）：
  - 去掉浮层圆角框和 `"/ commands"` 大标题行；列表左右边缘与 composer 输入框严格对齐，上下各一条通栏细横线，
    下横线紧贴 composer 顶边框。
  - 顶部横线右端嵌入当前匹配总数（如 `──...──15─`）；参数面板和 `@` 面板在横线左端保留 `/ model`、
    `@ files` 上下文标签。
  - 行格式：选中行 `  ❯ `（accent 粗体）+ 命令名，未选中行等宽空格缩进，命令名严格左对齐；不再显示 `[c]` 方括号
    别名（别名仍参与模糊搜索）；参数提示 `ArgHint` 用灰色；命令名中匹配到的查询子串用 accent 色高亮；描述列在固定
    列偏移处对齐并用灰色显示（左侧超宽名称截断为 `…` 不会挤乱描述列）。最多同时显示 8 项，键盘选择越界时窗口滚动。
  - 面板底部全局快捷键提示保持 `↑/↓ select · Tab complete · Enter run · Esc close` 上下文提示。

## Verification

- 新增测试（均在 `tests/` 目录树）：
  - `tui/tests/uiconf/grok_config_test.go`：主配置/`tui.toml`/env 分层覆盖、`keys.vim` 优先级与旧别名、
    `status_line` 数组/表双格式与边界钳制、`theme=auto` 深浅色与 `NO_COLOR`。
  - `tui/tests/keybinds/keybinds_test.go`：字符串/数组/空数组解析、表上下文与 Vim 开关门控、冲突与非法项拒绝。
  - `tui/tests/statusline/statusline_test.go`：JSON stdin 内容、padding、空输出移除行、SGR 保留与控制序列
    剔除、非零退出报错、超时占位行。
  - `tui/tests/transcript/cache_opts_test.go`：新 RenderCache 选项下 Layout 与高度索引一致。
  - `tui/tests/app/grok_config_behavior_test.go`：多行默认输入与 follow-up 排队 RPC、双击 Esc 打开 rewind、
    思考显隐正反例、详细工具密度与 minimal 页脚、`/compact-mode`、F6 自定义绑定替换 Ctrl+M 默认值、
    Vim `all` Normal/Insert 编辑、权限 Reject 预选与单次 `Ctrl+C` 退出、`page_flip_on_send` 与滚轮参数。
- 全量验证：`gofmt`、`go vet ./...`、`go test -race -count=1 ./...`（`tui` 模块）、
  `./scripts/check-file-size.sh`，并在隔离 tmux + mock 模型环境用自定义 `tui.toml`/`keybindings.toml`
  和外部 status line 脚本实测真实终端渲染与交互。
