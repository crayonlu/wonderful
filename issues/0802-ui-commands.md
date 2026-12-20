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

交互式 harness 的"肌肉记忆"由斜杠命令与命令面板承载：用户输入 `/` 弹出可模糊匹配的命令菜单，输入 `@` 弹出文件选择器。当前参考各有一套命令集，且键位/命令面板分散在 UI 与引擎之间。wonderful 要让这套"命令面"既是 TUI 的一等交互，又能在 headless 下以**等价的 CLI 子命令**复现，使"交互里能做到的动作"在脚本里也有对应，不留只有鼠标能触达的暗角。

目标：实现 slash 命令集（`/help /new /compact /sessions /rewind /model /usage /approvals /copy` 等）、`@` 文件选择器、命令面板模糊搜索；并保证 headless 下有对应 CLI 子命令。

## 2. 参考实现剖析

- **grok-build**：`/` 打开命令菜单并"as you type"模糊匹配、选中即执行（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:3`）。命令来自"shell builtins + pager builtins"两处并共享同一菜单；核心命令含 `/new`（`:13`）、`/resume`（`:17`）、`/compact`（`:27`）、`/rewind`（`:46`，别名 `/undo`）、`/copy`（`:50`）、`/export`（`:63`）、`/model`（`:96`）。模糊匹配用基于 `nucleo` 的 `FuzzyMatcher`，维护 pattern 与 matcher 状态、返回排序结果与高亮索引（`refs/grok-build/crates/codegen/xai-grok-pager/src/slash/matcher.rs:1`）。`@` 文件搜索与 slash 菜单各自"占用自己的导航键"（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:50`）。headless 侧以 CLI flag/子命令暴露能力（如 `--output-format`，`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:30`），并有 `sessions`/`export` 子命令实现（`refs/grok-build/crates/codegen/xai-grok-pager/src/sessions_cmd.rs:1`、`refs/grok-build/crates/codegen/xai-grok-pager/src/export_cmd.rs:1`）。
- **pi**：`slash-commands.ts` 是一个命令表：`settings`/`model`（`refs/pi/packages/coding-agent/src/core/slash-commands.ts:20`）、`copy`（`:29`）、`new`（`:39`）、`compact`（`:40`）、`resume`（`:41`）等。键位由 `keybindings-schema.ts` 用 schema 校验（`refs/pi/packages/coding-agent/src/core/keybindings-schema.ts:1`）。文件补全里 `@` 只触发文件搜索，且模型会把前导 `@` 复制进工具路径（`refs/pi/packages/tui/src/autocomplete.ts:129`，触发常量 `AT_TRIGGER = "@"` 见 `:131`）；模糊排序在 `fuzzy.ts`（`refs/pi/packages/tui/src/fuzzy.ts:1`）。
- **claude-code-analysis**：其命令面是大量 `src/commands/`（约 200 个文件）驱动，命令与 UI 组件交织——功能全但难以在 headless 下等价暴露。
- **deepseek-harness**：ACP 明确"commands"不在其标准面内（`refs/deepseek-harness/packages/acp/acp/README.md:175`），把命令视为客户端展示层——提醒我们命令面属 UI，但"动作本身"应由引擎/SDK 可编程触达。

小结：grok 的 nucleo 模糊匹配 + 双来源命令菜单 + CLI 子命令，和 pi 的 schema 化键位 + `@` 文件补全，是最佳范式。wonderful 取其形，但要求"每个 slash 命令在 headless 有对应子命令"，避免命令只活在 TUI。

## 3. wonderful 的 SOTA 设计

- 命令注册表是数据驱动的 `SlashCommand { name, aliases, description, args }`，TUI 菜单与 headless 子命令都从同一份注册表派生——保证"菜单里有的，CLI 里也有"。
- 模糊匹配：对候选做子序列匹配 + 词边界奖励（对齐 nucleo/pi fuzzy 的打分思想），返回排序结果与高亮区间。
- `@` 文件选择器：只在 `@` 前缀触发文件搜索，支持 `@path`、`@dir/`、n/total 游标；选中后插入路径 token（不把 `@` 混进工具参数）。
- 命令面板：按来源分组（session/context/model/tools），显示 `n/total`，与 slash 菜单共享同一过滤器。
- 相对参考更强：grok/pi 的命令与 CLI 是两套实现；wonderful 用**单一注册表**同时生成 UI 菜单与 CLI 子命令，结构上杜绝"命令只在 UI 可达"。错误码 `WF8xxx`（命令解码）。

## 4. 接口与契约

```rust
// wf-tui::commands
pub struct SlashCommand { pub name: &'static str, pub aliases: &'static [&'static str], pub desc: &'static str }
pub fn registry() -> &'static [SlashCommand];
pub fn rank(query: &str, cands: &[SlashCommand]) -> Vec<(usize, u32)>; // index, score
pub enum FilePick { Path(String), Dir(String) }
pub fn at_file_picker(prefix: &str, cwd: &Path) -> Vec<FilePick>;
```

```text
// headless 子命令与 slash 命令一一对应
wf sessions list           # ↔ /sessions
wf export --format html    # ↔ /export
wf compact                 # ↔ /compact
wf rewind --to <n>         # ↔ /rewind
wf run --model <name> ...  # ↔ /model
```

不变量：`registry()` 里每个命令必须有一个对应 CLI 子命令（由一致性测试强制）；`@` 选择器输出路径 token 时不携带 `@`。

## 5. 验证方法

对注册表做一致性测试：遍历 `registry()`，断言每个命令名都能映射到某个 `wf <sub>`（通过 CLI 帮助解析或显式映射表）。对模糊匹配做排序断言（给定 query 的 top-k 顺序固定）。对 `@` 选择器在临时目录构造文件树，断言 `@dir/`、n/total、Tab 完成行为。

## 6. 测试方案

- L1 单测：`registry_has_core_commands`、`rank_fuzzy_order_stable`、`at_file_picker_dir_and_cursor`、`keybinding_schema_validates`。
- L3 集成：`slash_menu_groups_and_counts`、`at_picker_completes_on_tab`。
- L4 e2e：`headless_subcommand_parity`（每个 slash 命令存在对应 `wf` 子命令）、`copy_writes_file_in_headless`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0802-1 | 注册表包含 `/help /new /compact /sessions /rewind /model /usage /approvals /copy` | `ui_commands::test_registry_core_set` | ⬜ |
| AC-0802-2 | 每个注册命令都有对应 headless CLI 子命令（一致性） | `ui_commands::test_headless_subcommand_parity` | ⬜ |
| AC-0802-3 | 模糊匹配对给定 query 返回稳定 top-k 顺序与高亮 | `ui_commands::test_rank_fuzzy_order` | ⬜ |
| AC-0802-4 | `@` 选择器支持 `@path`/`@dir/`/n-total/Tab 完成，且不把 `@` 带入路径 | `ui_commands::test_at_file_picker` | ⬜ |
| AC-0802-5 | 命令面板按来源分组并显示 `n/total` | `ui_commands::test_palette_grouping` | ⬜ |
| AC-0802-6 | 键位配置通过 schema 校验，非法键位被拒 | `ui_commands::test_keybinding_schema` | ⬜ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D8（interop）：命令面既是 UX 又应可编程。参考里 grok/pi 的 slash 与 CLI 是分别实现的（易漂移），claude-code 的命令深绑 UI（headless 难等价），dsh 直接把 commands 划出协议面。wonderful 用**单一注册表同时生成菜单与子命令**，是唯一能机械保证"UI 可达 == 脚本可达"的设计，兼顾 UX 完整度与 headless-first。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:3` — `/` 模糊匹配菜单。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:13` — `/new`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:27` — `/compact`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:46` — `/rewind`（别名 `/undo`）。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:50` — `/copy`。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:63` — `/export`。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/slash/matcher.rs:1` — nucleo 模糊匹配器。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:50` — `@` 文件搜索占用导航键。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md:30` — headless CLI flag。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/sessions_cmd.rs:1` — `sessions` 子命令。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/export_cmd.rs:1` — `export` 子命令。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:20` — 命令表（settings/model…）。
- `refs/pi/packages/coding-agent/src/core/slash-commands.ts:39` — `new`/`compact`/`resume`。
- `refs/pi/packages/coding-agent/src/core/keybindings-schema.ts:1` — 键位 schema 校验。
- `refs/pi/packages/tui/src/autocomplete.ts:129` — `@` 只触发文件搜索。
- `refs/pi/packages/tui/src/autocomplete.ts:131` — `AT_TRIGGER = "@"`。
- `refs/pi/packages/tui/src/fuzzy.ts:1` — 模糊打分工具。

## 10. 风险与回滚

- 风险：命令注册表与 CLI 子命令映射表手工维护易漏。缓解：`test_headless_subcommand_parity` 遍历注册表强制一致性，缺失即 CI 失败。
- 风险：`@` 选择器在超大目录下卡顿。缓解：异步列举 + 上限截断 + n/total 提示；后续项接 `xai-fuzzy-file-search` 式索引。
- 回滚：`disable=["ui.commands"]` 后 TUI 仍可手动输入文本，headless 子命令仍可用；命令面的缺失不影响引擎。后续项：命令参数的动态补全（如 `/model <name>` 的 provider/model 候选）由 #0103 模型目录提供。
