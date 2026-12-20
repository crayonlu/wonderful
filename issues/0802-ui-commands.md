# 0802 — ui.commands: 斜杠命令与命令面板

| 字段 | 值 |
|---|---|
| ID | 0802 |
| 插件 id | `ui.commands` |
| 插件类型 (PluginKind) | Frontend (command surface) |
| 里程碑 | M6 |
| 优先级 | P2 |
| 状态 | proposed |
| depends-on | #0801 |
| blocks | — |
| labels | `area:ux`, `type:plugin`, `d8` |

## 1. 背景与目标

交互式 harness 的"肌肉记忆"由斜杠命令与命令面板承载：用户输入 `/` 弹出可模糊匹配的命令菜单，输入 `@` 弹出文件选择器。参考实现的命令面远不止 9 条核心命令——grok-build 的 `/` 菜单有 **11 个分类、58 个标题、61 个 `/name`（含成对命令与别名）**，pi 有 **24 个 builtin**，Claude Code 的 `src/commands/` 有 **101 个条目**。此外命令还有多来源（builtin / 用户 skill / 插件 skill / prompt / extension）、可见性谓词（render mode、feature flag、会话状态）、参数提示与动态补全、别名解析与冲突规则。

本 issue 的目标：实现一套**单一、数据驱动、可快照校验**的命令注册表，覆盖 v1 canonical 目录（§3.4）；命令来源、命名空间冲突、可见性过滤、别名词表、参数补全都纳入类型与测试；并在 headless 下有对应 CLI 子命令，使"交互里能做到的动作"在脚本里也有对应。

## 2. 参考实现剖析

- **grok-build**：命令来自**两类 builtin**（shell builtins = agent backend `xai-grok-shell`，pager builtins = pager frontend `xai-grok-pager`），且任何 `user-invocable: true` 的 skill 也进入同一菜单；skill 与内置重名时内置保住裸名，skill 退到 `/plugin-name:login`，菜单两者都标 badge（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:5`）。每条命令列别名，部分命令仅当 feature/session state 启用才出现，菜单还按 render mode 过滤（`:7`）。范围横跨 Session Management（`:11`）、Model and Mode（`:94`）、Memory（`:181`）、Hooks and Plugins（`:216`）、Media Generation（`:242`）、Scheduling（`:262`）、Workflows and Goals（`:277`）、Other（`:333`）、Agents and Personas（`:401`）、Account and Billing（`:415`）、Configuration and UI（`:451`）共 11 个二级分类。别名示例：`/new` 的 `/clear`（`:13`）、`/rewind` 的 `/undo`（`:46`）、`/model` 的 `/m`（`:96`）、`/multiline` 的 `/ml`（`:135`）、`/fullscreen` 的 `/full`（`:161`）、`/memory` 的 `/mem`（`:185`）、`/view-plan` 的 `/show-plan`/`/plan-view`（`:175`）、`/session-info` 的 `/status`/`/info`（`:38`）、`/rename` 的 `/title`（`:81`）、`/quit` 的 `/exit`（`:67`）、`/home` 的 `/welcome`（`:71`）。可见性谓词：`/context-window` 只在模型支持多个窗口时列出（`:115`）、`/auto` 只在 auto-review 开启时出现（`:124`）、`/theme` 等 6 个 fullscreen-only 而 `/expand` minimal-only（`:165`）。参数提示与来源在补全菜单显示（`:484`）；skill 命名空间 `/local:`/`/user:`（`:471`）与"built-in always win the bare name"（`:478`）。模糊匹配用 `nucleo` 的 `FuzzyMatcher`（`refs/grok-build/crates/codegen/xai-grok-pager/src/slash/matcher.rs:1`）。
- **pi**：`BUILTIN_SLASH_COMMANDS` 共 24 条（`refs/pi/packages/coding-agent/src/core/slash-commands.ts:19`），每条有 `name`/`description`/`argumentHint`（如 `model <provider/model>`、`thinking <level>`，`:20`–`:43`）。命令来源是一个显式类型：`SlashCommandSource = "extension" | "prompt" | "skill"`（`:4`），`SlashCommandInfo` 带 `source`/`sourceInfo`（`:6`）——说明命令表必须能表达**来源**。键位由 `keybindings-schema.ts` 用 schema 校验（`refs/pi/packages/coding-agent/src/core/keybindings-schema.ts:1`）。`@` 只触发文件搜索（`refs/pi/packages/tui/src/autocomplete.ts:129`，`AT_TRIGGER = "@"` 见 `:131`）；fuzzy 打分在 `fuzzy.ts`（`refs/pi/packages/tui/src/fuzzy.ts:1`）。
- **claude-code-analysis**：命令面由 `src/commands/` 的 101 个条目驱动，`COMMANDS = memoize(...)` 集中注册（`refs/claude-code-analysis/src/commands.ts:258`），同一列表还合并 `getSkillDirCommands`（`:157`）与 `getPluginCommands`（`:164`）；命令类型有 `builtin`/`prompt` 等来源与 internal-only 名单。命令与 UI 组件交织、内部命令众多——功能全，但 headless 下难等价暴露。
- **deepseek-harness**：ACP 明确把 commands 划出协议面（`refs/deepseek-harness/packages/acp/acp/README.md:175`），视为客户端展示层——提醒我们：命令面属 UI，但"动作本身"应由引擎/SDK 可编程触达。

小结：grok 提供了最完整的**命令目录覆盖**（来源、别名、可见性、skill 命名空间），pi 提供了最干净的**类型化来源模型**与 schema 化键位，claude code 展示了命令面的体量。wonderful 取其全，再把"单一注册表派生 UI 菜单 + headless 子命令"作为结构性保证。

## 3. wonderful 的 SOTA 设计

### 3.1 单一注册表（source of truth）

`CommandSpec` 是唯一数据源：TUI 的 `/` 菜单、命令面板、`wf help`、`wf <sub>` 的 CLI 解析**全部**从 `wf-core::commands::registry()` 派生。注册表是静态数组 + 快照文件（`registry.snapshot`），CI 比对快照；任何命令增删改必须改快照并附 issue 链接（见 §5）。命令的**具体执行**归其 owner issue（下表）；ui.commands 只做解析、可见性、补全、分发，**不重实现**任何子系统。

### 3.2 命令来源与命名空间

`CommandSource = Core | Skill(scope) | PluginSkill(plugin) | Prompt | Extension`。
- `Core` 名字占裸名空间；`Skill` 从 `user-invocable: true` 的 SKILL.md frontmatter 发现（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:465`）；`PluginSkill` 来自插件。
- 冲突规则对齐 grok：builtin 永远拿裸名；重名 skill 退到 `/local:<name>` / `/user:<name>`（`:471`）或 `/plugin:<name>`（`:478`），菜单同时展示两者并带 source badge（`:5`）。
- 菜单每一项显示 name、description、argument hint、source（`:484`）。

### 3.3 可见性谓词

`Availability = Always | RenderMode(Mode) | Feature(feature-id) | When(pred)`。不可见的命令不出现在菜单/补全；用户硬打出来时给出"为什么 + 如何切到可见模式"的解释（grok `:7`、`:165` 的语义）。例：`/theme` fullscreen-only；`/context-window` 只在模型有多个窗口时出现；`/auto` 只在 feature 开时出现。

### 3.4 v1 canonical 命令目录（必须齐）

| 家族 | v1 命令（owner issue） |
|---|---|
| Session | `/new`(0105) `/clear` alias `/resume`(0105) `/sessions`(0105) `/fork`(0401) `/clone`(0105) `/rename`(0105) `/delete`(0105) `/export`(0701) `/import`(0105) `/quit` `/home` `/session-info`→`/status` `/context`(0201) `/compact`(0202) |
| Model & mode | `/model`(0103) `/effort`(0103) `/context-window`(0103) `/thinking`(0103) `/plan`(0305) `/view-plan`(0305) `/always-approve` `/auto`(0501) `/multiline` `/history` `/compact-mode` `/vim-mode` `/edit-prompt` `/minimal` `/fullscreen` `/theme` `/settings`(0002) `/timestamps` |
| Memory | `/memory` `/flush` `/dream` `/remember`(0203) |
| Extensions | `/hooks`(0601) `/plugins`(0001) `/marketplace`(0001) `/skills`(0206) `/mcps`(0603) `/config-agents` `/personas` `/trust`(0602) `/reload` |
| Orchestration | `/goal` `/loop`(0403) `/workflow` `/workflows` `/deep-research`(0402) |
| Diagnostics | `/doctor` `/usage` `/cost`(0201) `/stats` `/release-notes` `/docs` `/tutorial` `/feedback` `/bug` `/changelog` `/hotkeys` `/version` `/btw` |
| Account | `/login` `/logout`(0505) `/privacy`(0003) |
| Project & permissions | `/init` `/add-dir` `/permissions` `/sandbox-toggle`(0502) `/agents`(0401) `/review` `/security-review` `/keybindings` `/statusline` `/color` |

**明确不做（host-specific，留 backlog）**：`/imagine` `/imagine-video` `/voice` `/teleport` `/chrome` `/desktop` `/mobile` `/stickers` `/thinkback` 等。
以上 v1 目录是本 issue 的**完整规格**（此前只写"等"和 9 条核心命令，是缺漏）。参考的 60+ 条不要求逐条同构，但 **v1 家族必须齐**（AC-0802-1 的判据）。

### 3.5 别名 / 参数 / 未知命令

- `aliases` 是 `CommandSpec` 的一等字段；别名表见 §2（`/clear` `/undo` `/m` `/ml` `/full` `/mem` `/show-plan` `/status` `/info` `/title` `/exit` `/welcome` 等）。重复 alias 在启动时报 `WF8003`（硬错）。
- `argumentHint` + 动态候选：`/effort low|medium|high|xhigh`（`:107`）、`/model <name>` 先 model 再 window 再 effort（`:96`、`:115`）、`/context-window 500k|256000`（`:115`）。
- 未知 `/xxx` 不落模型：返回 `WF8001` + 最近的 k 个建议（编辑距离），不静默当普通文本发出去。
- headless 映射：每个 `Core` 命令必须有一条 `wf <sub>`（或显式 `headless: exempt` 注明为何不适用）。

## 4. 接口与契约

```rust
// wf-core::commands
pub struct CommandSpec {
    pub name: &'static str,
    pub aliases: &'static [&'static str],
    pub description: &'static str,
    pub arg_hint: Option<&'static str>,
    pub source: CommandSource,          // Core | Skill(scope) | PluginSkill(plugin) | Prompt | Extension
    pub availability: Availability,     // Always | RenderMode(Mode) | Feature(&'static str) | When(fn(&Ctx)->bool)
    pub owner: &'static str,           // owning issue id, e.g. "0202"
    pub headless: HeadlessMap,          // Sub(&'static str) | Exempt(&'static str)
}
pub fn registry() -> &'static [CommandSpec];
pub fn visible(q: &str, cx: &Ctx) -> Vec<Ranked>;  // filter availability + score
pub fn resolve(input: &str) -> Result<Invocation, CommandError>; // name|alias -> spec + args
```

不变量：`name` 在全 registry 唯一；`aliases` 不与其他 spec 的 name/alias 冲突（启动校验 `WF8003`）；
`visible` 只返回 `availability` 为真的项；`resolve` 未知即 `WF8001`，绝不 fallthrough 到模型；
每个 spec 的 `owner` 必须是已存在的 issue id；`headless` 为 Sub 的必须能在 `wf <sub> --help` 找到。

```toml
[ui.commands]
fuzzy = "nucleo-like"      # 排序+高亮
max_suggestions = 5
```

## 5. 验证方法

- 快照校验：`registry.snapshot`（name|aliases|source|availability|owner|headless）与 `registry()` 逐行比对，改目录必须改快照。
- 目录完整性：v1 canonical 的 8 个家族全部有命令（字符集合覆盖测试）。
- 来源/命名空间：构造 `user-invocable: true` 的临时 skill，与内置同名 → 断言内置胜出、skill 可 `/local:name` 访问、菜单两项都带 source。
- 可见性：用 `Ctx` 构造 render mode/feature/When 组合，断言菜单隐藏 + 硬打时给出可解释错误。
- 参数补全：`/effort` choices、`/model` 的 window/effort 链、`/context-window` 的 size 标签。
- 别名：全 alias 解析到 owner spec；重复 alias 启动失败。
- headless：遍历 `Core` 命令，断言 `wf <sub>` 存在或显式 Exempt。

## 6. 测试方案

- L1 单测：`registry_catalog_snapshot`、`v1_family_coverage`、`rank_fuzzy_order_stable`、`alias_resolution`、`alias_conflict_startup_error`、`availability_gating`、`command_source_namespace`、`argument_completion`、`unknown_slash_suggests`。
- L3 集成：`slash_menu_groups_and_counts`、`at_picker_completes_on_tab`、`skill_command_namespacing`。
- L4 e2e：`headless_subcommand_parity`（Core 命令 ↔ `wf <sub>` 穷举）、`copy_writes_file_in_headless`、`unknown_slash_is_error_not_prompt`。
- L6 故障注入：坏 alias 配置、缺 owner、缺 headless 映射 → 启动硬错误。
- L7 快照回归：`registry.snapshot` byte-diff。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0802-1 | `registry()` 覆盖 §3.4 的 8 个 v1 家族全部命令（≥60 个 name），`registry.snapshot` 与 registry 逐行一致 | `ui_commands::test_registry_catalog_snapshot` | ⬜ |
| AC-0802-2 | 每个 Core 命令都有 `headless: Sub` 的 `wf <sub>`（或显式 Exempt 注明），穷举一致 | `ui_commands::test_headless_subcommand_parity` | ⬜ |
| AC-0802-3 | 模糊匹配对给定 query 返回稳定 top-k 顺序与高亮 | `ui_commands::test_rank_fuzzy_order` | ⬜ |
| AC-0802-4 | `@` 选择器支持 `@path`/`@dir/`/n-total/Tab 完成，且不把 `@` 带入路径 | `ui_commands::test_at_file_picker` | ⬜ |
| AC-0802-5 | 命令面板按来源分组并显示 `n/total`，每项带 source badge | `ui_commands::test_palette_grouping` | ⬜ |
| AC-0802-6 | 键位配置通过 schema 校验，非法键位被拒 | `ui_commands::test_keybinding_schema` | ⬜ |
| AC-0802-7 | 命令来源含 Core/Skill/PluginSkill/Prompt/Extension；同名 skill 退到 `/local:<name>`/`/plugin:<name>`，builtin 保裸名，菜单两项都可见 | `ui_commands::test_command_source_namespace` | ⬜ |
| AC-0802-8 | availability 谓词生效：`/theme` 等 fullscreen-only、`/context-window` 仅多窗口模型、`/auto` 仅 feature 开；隐藏项硬打给出可解释错误 | `ui_commands::test_availability_gating` | ⬜ |
| AC-0802-9 | 别名全解析：`/clear`→`/new` `/undo`→`/rewind` `/m`→`/model` `/ml`→`/multiline` `/full`→`/fullscreen` `/mem`→`/memory` `/show-plan`→`/view-plan` `/status`→`/session-info` `/title`→`/rename` `/exit`→`/quit` `/welcome`→`/home`；重复 alias 启动 `WF8003` | `ui_commands::test_alias_resolution` | ⬜ |
| AC-0802-10 | argumentHint 与动态补全：`/effort` 四档、`/model` 的 model→window→effort 链、`/context-window` 的 size 标签 | `ui_commands::test_argument_completion` | ⬜ |
| AC-0802-11 | 未知 `/xxx` 不落模型：返回 `WF8001` + 最近 k 个建议 | `ui_commands::test_unknown_slash_suggests` | ⬜ |
| AC-0802-12 | 每个 spec 的 `owner` 是已存在的 issue id；快照中的字段与 registry 一致 | `ui_commands::test_command_owner_valid` | ⬜ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D8（interop）。参考里 grok/pi 的命令与 CLI 是分别实现的（易漂移），claude-code 的命令深绑 UI（headless 难等价），dsh 直接把 commands 划出协议面。wonderful 用**单一注册表同时生成菜单、补全、`wf help` 与 CLI 子命令**，并给命令带 source/availability/owner 三个 typed 字段 + 快照校验，是唯一能机械保证"UI 可达 == 脚本可达"且能覆盖参考全量命令面的设计。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:5` — 两类 builtin + skill 入菜单 + 冲突名 `/plugin-name:login`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:7` — 别名 / feature|session state / render mode 过滤。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:11` — Session Management 分类。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:94` — Model and Mode 分类。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:165` — fullscreen-only / minimal-only 命令。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:465` — 任何 `user-invocable: true` skill 即 slash 命令。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:471` — `/local:` / `/user:` 命名空间。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:478` — built-in 永远拿裸名。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:484` — 每项显示 name/description/argument hint/source。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/slash/matcher.rs:1` — nucleo FuzzyMatcher。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:50` — `@` 文件搜索/slash 菜单占用导航键。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:30` — headless CLI flag。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/sessions_cmd.rs:1` — `sessions` 子命令。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/export_cmd.rs:1` — `export` 子命令。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:4` — `SlashCommandSource = extension|prompt|skill`。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:19` — `BUILTIN_SLASH_COMMANDS`（24 条）。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:20` — `model` 带 `argumentHint: <provider/model>`。
- `refs/pi/packages/coding-agent/src/core/keybindings-schema.ts:1` — 键位 schema 校验。
- `refs/pi/packages/tui/src/autocomplete.ts:129` — `@` 只触发文件搜索。
- `refs/pi/packages/tui/src/autocomplete.ts:131` — `AT_TRIGGER = "@"`。
- `refs/pi/packages/tui/src/fuzzy.ts:1` — 模糊打分工具。
- `refs/claude-code-analysis/src/commands.ts:258` — `COMMANDS = memoize(...)` 集中注册。
- `refs/claude-code-analysis/src/commands.ts:157` — 合并 `getSkillDirCommands`（skill 命令）。
- `refs/claude-code-analysis/src/commands.ts:164` — 合并 `getPluginCommands`。
- `refs/deepseek-harness/packages/acp/acp/README.md:175` — ACP 明确不含 commands。

## 10. 风险与回滚

- 风险：命令注册表与 CLI 子命令映射手工维护易漏。缓解：`test_headless_subcommand_parity` 穷举 Core 命令强制一致性；`registry.snapshot` 快照回归。
- 风险：skill 命令与内置重名冲突。缓解：§3.2 的命名空间规则 + `test_command_source_namespace`；重复 alias 启动硬错 `WF8003`。
- 风险：可见性谓词失控导致命令凭空消失。缓解：`test_availability_gating` 对所有谓词做真值表断言；菜单与 `wf help` 同源。
- 风险：`@` 选择器在超大目录下卡顿。缓解：异步列举 + 上限截断 + n/total 提示。
- 回滚：`disable=["ui.commands"]` 后 TUI 仍可手动输入文本，headless 子命令仍可用；命令面的缺失不影响引擎。后续项：命令参数动态补全的 provider/model 候选由 #0103 模型目录提供；host-specific 命令候选见 §3.4 末尾。
