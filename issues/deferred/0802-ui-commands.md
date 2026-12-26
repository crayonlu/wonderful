# 0802 — ui.commands: TUI 斜杠命令与命令面板（交互层）

> **deferred — out-of-core（2026-12-20）**：本仓库范围是 core + extensions，不做 UI（`docs/011-scope-and-boundaries.md`）。本 issue 保留作未来 **外部 UI 插件** 的参考设计，不计入 `docs/006` SOTA 门禁。
> **2026-12-27 更新**：用户已批准启动 UI 开发；本稿保留作早期设计参考，正式实现与验收规格由 M7 issue `0829`（slash 命令面板与 `@` 补全，全部经 server 桥接 `core.control`） 承接（`docs/011` 与 ADR 0007 已更新范围）。


| 字段 | 值 |
|---|---|
| ID | 0802 |
| 插件 id | `ui.commands` |
| 插件类型 (PluginKind) | Frontend (UI command surface) |
| 里程碑 | M6 |
| 优先级 | P2 |
| 状态 | deferred (out-of-core) |
| depends-on | #0801, #0004 |
| blocks | — |
| labels | `area:ux`, `type:plugin`, `d8` |

## 1. 背景与目标

**slash command 是交互层概念**：用户在 TUI 输入框里敲 `/` 弹出可模糊匹配的菜单、敲 `@` 弹文件选择器。wonderful 是 headless-first：headless 没有用户，也没有 slash 语法——它的命令面是 0004 的 `core.control` typed operation interface（`op id + 结构化 args → result`）。本 issue 只负责 UI 这一侧：TUI 的 `/` 菜单、命令面板、`@` 文件选择器，以及 `SlashCommand → op id` 的静态绑定。**`ui.commands` 不定义任何语义**，命中后一律走 `core.control.dispatch`。

参考的命令面规模：grok-build 11 个分类、58 个标题、61 个 `/name`（含成对命令与别名）；pi 24 个 builtin；Claude Code `src/commands/` 101 个条目。另外还有多来源（builtin / 用户 skill / 插件 skill / prompt / extension）、可见性谓词（render mode、feature flag、会话状态）、参数提示与动态补全、别名解析与冲突规则。

本 issue 的完整范围：v1 UI 命令目录（§3.4）、来源与命名空间（§3.2）、可见性（§3.3）、别名（§3.5）、参数补全（§3.5）、命令面板与 `@` 选择器（§3.1）。

## 2. 参考实现剖析

- **grok-build**：命令来自**两类 builtin**（shell builtins = agent backend `xai-grok-shell`，pager builtins = pager frontend `xai-grok-pager`）——后者是 UI 层；任何 `user-invocable: true` 的 skill 也进同一菜单；skill 与内置重名时内置保住裸名，skill 退到 `/plugin-name:login`，菜单两者都标 badge（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:5`）。每条命令列别名，部分命令仅当 feature/session state 启用才出现，菜单还按 render mode 过滤（`:7`）。范围横跨 11 个二级分类：Session Management（`:11`）、Model and Mode（`:94`）、Memory（`:181`）、Hooks and Plugins（`:216`）、Media Generation（`:242`）、Scheduling（`:262`）、Workflows and Goals（`:277`）、Other（`:333`）、Agents and Personas（`:401`）、Account and Billing（`:415`）、Configuration and UI（`:451`）。别名例：`/new` 的 `/clear`（`:13`）、`/rewind` 的 `/undo`（`:46`）、`/model` 的 `/m`（`:96`）、`/multiline` 的 `/ml`（`:135`）、`/fullscreen` 的 `/full`（`:161`）、`/memory` 的 `/mem`（`:185`）、`/view-plan` 的 `/show-plan`/`/plan-view`（`:175`）、`/session-info` 的 `/status`/`/info`（`:38`）、`/rename` 的 `/title`（`:81`）、`/quit` 的 `/exit`（`:67`）、`/home` 的 `/welcome`（`:71`）。可见性：`/context-window` 只在多窗口模型列出（`:115`）、`/auto` 只在 auto-review 开时出现（`:124`）、`/theme` 等 6 个 fullscreen-only 而 `/expand` minimal-only（`:165`）。补全菜单每项显示 name/description/argument hint/source（`:484`）；skill 命名空间 `/local:`/`/user:`（`:471`）与 built-in always win the bare name（`:478`）。模糊匹配用 `nucleo` 的 `FuzzyMatcher`（`refs/grok-build/crates/codegen/xai-grok-pager/src/slash/matcher.rs:1`）。
- **pi**：`BUILTIN_SLASH_COMMANDS` 24 条（`refs/pi/packages/coding-agent/src/core/slash-commands.ts:19`），每条有 `name`/`description`/`argumentHint`（`:20`–`:43`）。命令来源是显式类型 `SlashCommandSource = "extension" | "prompt" | "skill"`（`:4`），`SlashCommandInfo` 带 `source`/`sourceInfo`（`:6`）。键位由 `keybindings-schema.ts` schema 校验（`refs/pi/packages/coding-agent/src/core/keybindings-schema.ts:1`）。`@` 只触发文件搜索（`refs/pi/packages/tui/src/autocomplete.ts:129`，`AT_TRIGGER = "@"` 见 `:131`）；fuzzy 打分在 `fuzzy.ts`（`refs/pi/packages/tui/src/fuzzy.ts:1`）。pi 的 headless 面是另一套 typed RPC（`RpcCommand` union）——UI 的 slash 与 headless 的 interface 是分开的。
- **claude-code-analysis**：命令面由 `src/commands/` 的 101 个条目驱动，`COMMANDS = memoize(...)` 集中注册（`refs/claude-code-analysis/src/commands.ts:258`），同一列表还合并 `getSkillDirCommands`（`:157`）与 `getPluginCommands`（`:164`）；命令与 UI 组件交织——该“UI 命令即一切”的形态正是 our separation 的反面。
- **deepseek-harness**：ACP 明确把 commands 划出协议面（`refs/deepseek-harness/packages/acp/acp/README.md:175`），并说 `session/prompt` “without native slash-command routing”（`refs/deepseek-harness/packages/sdk/protocol/README.md:67`）——commands 只是客户端展示层；headless 动作应由 SDK 的 typed 方法触达。

小结：grok 是最完整的 **UI slash 目录**（来源、别名、可见性、skill 命名空间），pi 有干净的**类型化来源模型**与 schema 化键位。wonderful 取其全，但把边界写死：**slash 归属 `ui.commands`（0802），语义与 headless 面归 `core.control`（0004）**。

## 3. wonderful 的 SOTA 设计

### 3.1 Slash 只是 UI 的语法糖

`SlashCommand` 是 UI 注册表的条目；执行时先 resolve → 解析 args → `core.control.dispatch(*op, args)`（0004）→ 展示结果。UI-only 的命令（theme/vim-mode/multiline 等）走 `CommandActionUi{Action: UiAction}`，在 `ui.commands` 内用闭集 sealed interface 定义——**不经 0004**，也永不可从 headless 触达。两类必居其一：

```go
type CommandAction interface{ isCommandAction() }

type CommandActionOp struct{ ID string }
type CommandActionUi struct{ Action UiAction }

func (CommandActionOp) isCommandAction() {}
func (CommandActionUi) isCommandAction() {}

type SlashCommand struct {
    Name        string
    Aliases     []string
    Description string
    ArgHint     *string
    Action      CommandAction       // CommandActionOp.ID must exist in core.control.ops(); CommandActionUi is UI-local
    Source      CommandSource
    VisibleWhen VisibleWhen         // UI 显示谓词，不是 core.control 的 op availability
}

func Registry() []SlashCommand
func Visible(q string, cx *UiCtx) []Ranked
```

- 没有任何引擎语义在 0802 中：dispatch 的 schema 校验、权限、replay 都在 0004。
- 静态绑定必须完整：`CommandActionOp` 的 `ID` 必须存在于 `ops()`；orphan → CI fail（AC-0802-2）。
- headless 路径完全不经过此模块：没有 `wf slash`，`wf run --prompt "/compact"` 的 `/compact` 是普通文本（0004 AC-0004-4）。

### 3.2 命令来源与命名空间（UI 菜单来源）

`CommandSource = Core | Skill(scope) | PluginSkill(plugin) | Prompt | Extension`。
- `Core` 占裸名空间；`Skill` 从 `user-invocable: true` 的 SKILL.md frontmatter 发现（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:465`）；`PluginSkill` 来自插件。
- 冲突对齐 grok：builtin 永远拿裸名，重名 skill 退到 `/local:<name>` / `/user:<name>`（`:471`）或 `/plugin:<name>`（`:478`），菜单同展示两者并带 source badge（`:5`）。
- 菜单每项显示 name、description、argument hint、source（`:484`）。

### 3.3 可见性谓词（UI 显示）

`VisibleWhen = Always | RenderMode(Mode) | Feature(feature-id) | When(pred)`。不可见的命令不出现在菜单/补全；硬打出来时给"为什么 + 如何切到可见模式"的解释（grok `:7`、`:165`）。例：`/theme` fullscreen-only；`/context-window` 只在多窗口模型出现；`/auto` 只在 feature 开时出现。这与 0004 的 op availability 是两回事：前者决定**菜单是否显示**，后者决定**op 能不能调**。

### 3.4 v1 UI 命令目录（必须齐）

| 家族 | v1 命令 |
|---|---|
| Session | `/new` `/clear` `/resume` `/sessions` `/fork` `/clone` `/rename` `/delete` `/export` `/import` `/quit` `/home` `/session-info` `/status` `/context` `/compact` |
| Model & mode | `/model` `/effort` `/context-window` `/thinking` `/plan` `/view-plan` `/always-approve` `/auto` `/multiline` `/history` `/compact-mode` `/vim-mode` `/edit-prompt` `/minimal` `/fullscreen` `/theme` `/settings` `/timestamps` |
| Memory | `/memory` `/flush` `/dream` `/remember` |
| Extensions | `/hooks` `/plugins` `/marketplace` `/skills` `/mcps` `/config-agents` `/personas` `/trust` `/reload` |
| Orchestration | `/goal` `/loop` `/workflow` `/workflows` `/deep-research` |
| Diagnostics | `/doctor` `/usage` `/cost` `/stats` `/release-notes` `/docs` `/tutorial` `/feedback` `/bug` `/changelog` `/hotkeys` `/version` `/btw` |
| Account | `/login` `/logout` `/privacy` |
| Project & permissions | `/init` `/add-dir` `/permissions` `/sandbox-toggle` `/agents` `/review` `/security-review` `/keybindings` `/statusline` `/color` |

**明确不做（host-specific）**：`/imagine` `/imagine-video` `/voice` `/teleport` `/chrome` `/desktop` `/mobile` `/stickers` `/thinkback` 等。

### 3.5 别名 / 参数 / 未知命令

- `aliases` 是 `SlashCommand` 的一等字段；别名表见 §2（`/clear` `/undo` `/m` `/ml` `/full` `/mem` `/show-plan` `/status` `/info` `/title` `/exit` `/welcome` 等）。重复 alias 启动时报 `WF8003`（硬错）。
- `argumentHint` 与动态补全：`/effort low|medium|high|xhigh`（`:107`）、`/model <name>` 先 model 再 window 再 effort（`:96`、`:115`）、`/context-window 500k|256000`（`:115`）。候选来自 0004 的 `args_schema`。
- 未知 `/xxx`：在 UI 显示 command-not-found + 最近 k 个建议（编辑距离）；不派发、**不**当普通文本进入模型（headless 侧的同一保证见 0004 AC-0004-4）。
- 命令面板（Ctrl+P）与 slash 菜单共享同一 `registry()` 与过滤器，按 source 分组，显示 `n/total`。

## 4. 接口与契约

```go
// wf-tui/commands — sketch  (UI 层；不 import wf-engine)
type CommandAction interface{ isCommandAction() }

type CommandActionOp struct{ ID string }
type CommandActionUi struct{ Action UiAction }

func (CommandActionOp) isCommandAction() {}
func (CommandActionUi) isCommandAction() {}

type UiAction interface{ isUiAction() }

type UiActionSetTheme struct{ Theme ThemeID }
type UiActionToggleVim struct{}
type UiActionToggleMultiline struct{}
type UiActionSetCompactMode struct{}
type UiActionOpenSettings struct{}
// ... 其余 UI-only 动作同模式

func (UiActionSetTheme) isUiAction()       {}
func (UiActionToggleVim) isUiAction()      {}
func (UiActionToggleMultiline) isUiAction() {}
func (UiActionSetCompactMode) isUiAction() {}
func (UiActionOpenSettings) isUiAction()   {}

type SlashCommand struct {
    Name        string
    Aliases     []string
    Description string
    ArgHint     *string
    Action      CommandAction
    Source      CommandSource
    VisibleWhen VisibleWhen
}

func Registry() []SlashCommand
func Visible(q string, cx *UiCtx) []Ranked
func Resolve(input string) (Invocation, error) // 只做 UI 解析；调 0004 dispatch
```

不变量：`CommandActionOp` 的 `ID` 必须在 `core.control.ops()` 中存在（无 orphan）；`UiAction` 是闭集 sealed interface（无任意字符串）；
`name`/`aliases` 在全 registry 唯一（重复 → 启动 `WF8003`）；`visible` 只返回 `visible_when` 为真的项；0802 **无任何** headless 入口。

## 5. 验证方法

- 快照：`registry.snapshot`（name|aliases|action|source|visible_when）与 `registry()` 逐行比对，改目录必须改快照。
- 绑定闭环：遍历每个 `CommandActionOp`，断言在 0004 `ops()` 中存在；`UiAction` 的实现类型存在。
- 目录完整性：§3.4 的 8 个家族全部有命令（字符集合覆盖测试）。
- 来源/命名空间：临时 skill 与内置同名 → 内置胜出、skill 可 `/local:name` 访问、菜单两项都带 source。
- 可见性：任选 render mode/feature/When 组合 → 菜单隐藏 + 硬打给出可解释错误。
- 参数补全：来自 0004 `args_schema` 的枚举；`/model` 的 window/effort 链。
- 别名/未知：全 alias 解析到 owner spec；未知 slash 永不进入模型。

## 6. 测试方案

- L1 单测：`registry_catalog_snapshot`、`v1_family_coverage`、`command_action_binding_closure`、`rank_fuzzy_order_stable`、`alias_resolution`、`alias_conflict_startup_error`、`availability_gating`、`command_source_namespace`、`argument_completion`、`unknown_slash_suggests`。
- L3 集成：`slash_menu_groups_and_counts`、`at_picker_completes_on_tab`、`skill_command_namespacing`。
- L4 e2e：`ui_slash_never_used_in_headless`（`wf run --prompt "/compact"` 走 0004 的 no-slash 断言）、`unknown_slash_is_ui_error_not_prompt`。
- L6：坏 alias 配置、缺 op binding、缺 source → 启动硬错误。
- L7：`registry.snapshot` byte-diff 回归。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0802-1 | `registry()` 覆盖 §3.4 的 8 个 v1 家族全部命令（≥60 name），`registry.snapshot` 与 `registry()` 逐行一致 | `ui_commands::test_registry_catalog_snapshot` | ⬜ |
| AC-0802-2 | 每个 `CommandActionOp` 的 `ID` 都在 0004 `ops()` 存在；`UiAction` 是闭集 sealed interface；无 orphan/重复 | `ui_commands::test_command_action_binding_closure` | ⬜ |
| AC-0802-3 | 模糊匹配对给定 query 返回稳定 top-k 顺序与高亮 | `ui_commands::test_rank_fuzzy_order` | ⬜ |
| AC-0802-4 | `@` 选择器支持 `@path`/`@dir/`/n-total/Tab 完成，且不把 `@` 带入路径 | `ui_commands::test_at_file_picker` | ⬜ |
| AC-0802-5 | 命令面板按来源分组显示 `n/total`，每项带 source badge | `ui_commands::test_palette_grouping` | ⬜ |
| AC-0802-6 | 键位配置通过 schema 校验，非法键位被拒 | `ui_commands::test_keybinding_schema` | ⬜ |
| AC-0802-7 | 来源含 Core/Skill/PluginSkill/Prompt/Extension；同名 skill 退到 `/local:<name>`/`/plugin:<name>`，builtin 保裸名，菜单两项都可见 | `ui_commands::test_command_source_namespace` | ⬜ |
| AC-0802-8 | `visible_when` 生效：`/theme` 等 fullscreen-only、`/context-window` 仅多窗口模型、`/auto` 仅 feature 开；隐藏项硬打给可解释错误 | `ui_commands::test_availability_gating` | ⬜ |
| AC-0802-9 | 别名全解析（`/clear`→`/new` … `/welcome`→`/home`）；重复 alias 启动 `WF8003` | `ui_commands::test_alias_resolution` | ⬜ |
| AC-0802-10 | `argumentHint` + 动态补全（来自 0004 args_schema）：`/effort` 四档、`/model` 的 model→window→effort 链、`/context-window` size | `ui_commands::test_argument_completion` | ⬜ |
| AC-0802-11 | 未知 `/xxx`：UI command-not-found + 最近 k 建议，不派发、不进入模型 | `ui_commands::test_unknown_slash_suggests` | ⬜ |
| AC-0802-12 | 0802 无引擎语义、无 headless 入口：不 import wf-engine，唯一出口是 `core.control.dispatch` 或 `UiAction` | `ui_commands::test_slash_is_thin_binding` | ⬜ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D8（interop）。参考里 grok 的 slash 命令与 UI 菜单紧绑，pi 的 slash 与 headless RPC 分离但来源模型简单，claude-code 命令深绑 UI（headless 难等价），dsh 把 commands 划出协议面。wonderful 的结构是 **0802 UI slash（纯交互）→ 0004 core.control typed op（唯一语义 + headless 面）**：UI 只是 `SlashCommand → op` 的静态绑定，headless 没有 slash 语法。因此既能覆盖参考全量 UI 命令面（来源/可见性/别名/补全），又从结构上保证“UI 可达的语义 == 脚本可达的 op”。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:5` — 两类 builtin + skill 入菜单 + 冲突名。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:7` — 别名 / feature|session state / render mode 过滤。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:11` — Session Management 分类。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:94` — Model and Mode 分类。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:165` — fullscreen-only / minimal-only。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:465` — `user-invocable: true` skill 即 slash 命令。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:471` — `/local:` / `/user:` 命名空间。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:478` — built-in 永远拿裸名。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:484` — 每项显示 name/description/argument hint/source。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/slash/matcher.rs:1` — nucleo FuzzyMatcher。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:50` — `@` 文件搜索/slash 菜单占用导航键。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:30` — headless CLI flag。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:4` — `SlashCommandSource = extension|prompt|skill`。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:19` — `BUILTIN_SLASH_COMMANDS`（24 条）。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:20` — `model` 带 `argumentHint: <provider/model>`。
- `refs/pi/packages/coding-agent/src/core/keybindings-schema.ts:1` — 键位 schema 校验。
- `refs/pi/packages/tui/src/autocomplete.ts:129` — `@` 只触发文件搜索。
- `refs/pi/packages/tui/src/autocomplete.ts:131` — `AT_TRIGGER = "@"`。
- `refs/pi/packages/tui/src/fuzzy.ts:1` — 模糊打分工具。
- `refs/claude-code-analysis/src/commands.ts:258` — `COMMANDS = memoize(...)` 集中注册。
- `refs/claude-code-analysis/src/commands.ts:157` — 合并 `getSkillDirCommands`。
- `refs/claude-code-analysis/src/commands.ts:164` — 合并 `getPluginCommands`。
- `refs/deepseek-harness/packages/acp/acp/README.md:175` — ACP 明确不含 commands。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:67` — `session/prompt` 无 native slash-command routing。

## 10. 风险与回滚

- 风险：UI 命令与 op 绑定漂移。缓解：`test_command_action_binding_closure` 全量遍历；`registry.snapshot` 快照回归。
- 风险：skill 命令与内置重名冲突。缓解：§3.2 命名空间规则 + `test_command_source_namespace`；重复 alias 启动硬错 `WF8003`。
- 风险：可见性谓词失控。缓解：`test_availability_gating` 对所有谓词做真值表断言；菜单与 `wf help` 同源。
- 风险：`@` 选择器超大目录卡顿。缓解：异步列举 + 上限截断 + n/total。
- 回滚：`disable=["ui.commands"]` 后 TUI 仍可手动输入文本；0004 的 headless op 完全不受影响（本 issue 无引擎语义）。后续项：命令参数动态补全的 provider/model 候选来自 0103 模型目录；host-specific 命令见 §3.4 末。
