# 0829 — tui.commands: TUI slash 命令面板与 @ 文件补全（承接 0802）

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0829 |
| 插件 id | `tui.commands` |
| 插件类型 (PluginKind) | UI Slash Palette & File Autocomplete |
| 里程碑 | M7 |
| 优先级 | P2 |
| 状态 | proposed |
| depends-on | 0817, 0821 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P2` |
| 复用 (reuse) | 模糊匹配复用仓库已有的 `github.com/sahilm/fuzzy` v0.1.3（MIT，也已在 bubbles v2 依赖中）或 bubbles 内置 filter，不自写打分器 |

## 1. 背景与目标

用户在 TUI 输入框敲 `/` 应该弹出可模糊搜索的命令菜单（如 `/compact`、`/model`、`/plan`），敲 `@` 应该弹出工作区文件选择器。
本 issue 把 `issues/deferred/0802-ui-commands.md` 的设计在 C/S 架构下落地：**slash 只是 UI 的语法糖**，命中后一律解析为 `core.control` 的 typed op（经 0817 桥接）或纯 UI 闭集动作，绝不把 `/xxx` 字符串发给模型。

## 2. 参考实现剖析

- **grok-build**：命令来源包含 builtin（agent 与 UI 两侧）与 skill；内置与 skill 重名时内置保留裸名、skill 退到 `/plugin:name` 命名空间；
  菜单按 feature/session state 与 render mode 过滤可见性，显示别名、参数提示和来源 badge（deferred 0802 引用的 `04-slash-commands.md` 细节）。
- **pi**：`BUILTIN_SLASH_COMMANDS` 集中定义 name/description/argumentHint；`@` 触发器常量为 `@`（`refs/pi/packages/tui/src/autocomplete.ts:131`），
  并在 token 边界自然触发、按路径规则过滤（`autocomplete.ts:552` 区域与 `applyCompletion` `:304`）；模糊匹配「字符按序出现即匹配，连续匹配加分、间隔扣分」（`refs/pi/packages/tui/src/fuzzy.ts:1`–`:25`）。
- **claude-code-analysis**：100+ 个 slash 命令直接绑定 UI 处理函数，headless SDK 难以复用（0802 已分析）。
- **deepseek-harness**：`session/prompt` 明确不做 slash 路由（`refs/deepseek-harness/packages/sdk/protocol/README.md:67`），slash 解析归属客户端/命令层而非模型输入面。

小结：命令注册表显式区分 `CommandActionOp`（映射 `core.control` op id）与 `CommandActionUi`（纯 UI 动作闭集，如切主题、切 Vim 模式、打开 dashboard），
可见性由纯函数谓词决定，模糊排序用现成库。

## 3. wonderful 的 SOTA 设计

1. **命令注册表 `CommandSpec`**：
   ```go
   type CommandAction struct {
       OpID   string // 非空 → CommandActionOp，必须存在于 server op.list 返回的目录中
       UIKind string // 否则 → CommandActionUi 闭集："toggle_vim" | "open_dashboard" | "toggle_theme" | "clear_view" | "open_rewind"
       ArgKey string // 参数映射到 args 的 JSON 字段名，如 "model"、"instructions"
   }
   type CommandSpec struct {
       Name        string   // 不含前导 "/"，如 "compact"
       Aliases     []string // 如 ["c"]（精简别名）
       Description string
       ArgHint     string   // 如 "<指令>"；空表示无参数
       Action      CommandAction
       Source      string   // "builtin" | "skill"
       Category    string
   }
   ```
   - 初始内置命令（≤24 个，全对应真实存在的 `core.control` op 或显式 UI 闭集）：`/compact`→`context.compact`、`/model`→`model.set`（需参数）、`/plan`→`plan.enter`、`/status`→`context.status`、`/usage`→`usage.get`、`/session-rename`→`session.rename`（参数映射 title）、`/skills`→`skill.list`、`/mcp`→`mcp.list`、`/hooks`→`hooks.list`、`/doctor`→`doctor.run`、`/new`→UI 动作 `new_session`（调 `session/new`）、`/dashboard`→`open_dashboard`、`/vim-mode`→`toggle_vim`、`/theme`→`toggle_theme`、`/rewind`→`open_rewind` 等（以 `core.control` `ops.snapshot` 实际存在的 ID 为校验基准，不存在的不放进 builtin）。
   - Skill 来源：通过 `skill.list` 拉取用户 skills 追加到菜单，命名规则内置命令优先保留裸名，skill 同名时加前缀 `/<category>:<name>`；`Source = "skill"` 展示 badge。
2. **可见性与执行**：
   - `VisibleCommands(query string, cx CommandCtx) []Ranked`：`query` 为空返回全部可见命令；非空用 `fuzzy.Find` 排序（`Name` 优先于 `Aliases` 匹配），限制最多显示 15 项。
   - 选中执行：`CommandActionOp` 非空 → 校验 `cx.AvailableOps[OpID]`（来自 server `op.list`，server 没声明该 op 则置灰提示不可用）→ 若有 `ArgHint` 且输入框在命令名后还有文字，将文字作为 `args[ArgKey]`（JSON 字符串）；无参数或可选参数用 `{}` → 发 `_com.wonderful/op/call`（0817）。
   - `CommandActionUi` → 返回对应的本地 UI Effect（`toggle_vim` 改 `vimMode` 等），**绝不发网络 prompt**。
   - 提交兜底：输入框 `Enter` 时，若文本以 `/` 开头且第一个 token 精确匹配注册表命令（或唯一别名）→ 拦截走上述命令执行；若 `/` 后带斜杠如 `/usr/local`（像路径）或未匹配任何命令 → 按普通 prompt 发送给 server（不因误触菜单卡住）。
3. **`@` 文件补全**：
   - 光标前一个 token 以 `@` 开头且处于 token 边界（前面是空格/行首，`AT_TRIGGER = "@"` 规则）时激活文件补全浮层；
   - 查询词取 `@` 后到光标前的文本，用 Go 原生 `filepath.WalkDir`（或 `os.ReadDir` 递归）在 session `cwd` 下扫描候选文件（跳过 `.git`、node_modules、`refs/` 等重型目录与符号链接跳出；文件数上限 50,000，结果最多 50 条），用 `fuzzy` 排序；
   - 选中回填时把输入串中原来的 `@token` 整体替换为 `@<相对路径>`（目录路径末尾加 `/`，对标 `applyCompletion` 行为 `autocomplete.ts:304`）；发送给 server 时作为普通文本中的 `@相对路径` 引用（与现有 `@` 文件提及习惯一致；具体模型展开若 core 已有提及解析则复用）。

## 4. 接口与契约

```go
type SlashResolution struct {
    Handled  bool            // false = 当作普通 prompt 发送
    OpID     string          // 非空 → 调 op
    OpArgs   json.RawMessage // args JSON
    UIAction string          // 非空 → 本地 UI Effect
}
func ResolveSlashInput(raw string, commands []CommandSpec, availableOps map[string]bool) SlashResolution
```

不变量：(1) 注册表中所有 `OpID` 非空的命令其 OpID 都属于协议 `op.list` 标准目录（启动测试用 `specs` 中的目录快照断言）；
(2) 能识别的 `/cmd` 输入 `ResolveSlashInput` 返回 `Handled=true` 且 `OpID`/`UIAction` 非空，绝不落入普通 prompt 路径；
(3) `/usr/local/bin` 这类未注册路径不被拦截。

## 5. 验证方法

1. 执行映射测试：对 15 个内置命令逐个调用执行器（用假 `opCaller` 记录收到的 op 名和 args）→ 断言带参数的 op 收到正确 JSON 字符串 args、无参数收到 `{}`、UI 动作收到对应闭集动作且从未调用 `session/prompt`。
2. 未注册与路径字符串测试：`/usr/bin/env`、`/hello-world-not-exist` 不被当成内置命令拦截（作为 prompt 发出）；别名解析正确。
3. 模糊排序测试：用 `fuzzy` 对输入 `mod` 搜索，断言 `model` 排在 `memory-search`（若有）等弱匹配之前，最多返回 15 项。
4. `@` 补全测试：在临时 workspace 建目录与中文名文件，输入 `"帮我看 @re"` 光标在尾部 → 触发补全并列出匹配文件；选中 `@README.md` 回填后原文变为 `"帮我看 @README.md"`（无残留旧字符）。

## 6. 测试方案

- **L1 单测**：`TestBuiltinCommandsMapOnlyToExistingControlOps`、`TestResolveSlashOpArgsAndAliases`、`TestResolveSlashDoesNotInterceptPaths`、`TestFileAtCompletionReplacesToken`。
- **L3 集成**：`TestSlashCommandRoundTripsThroughServerOpBridge`（TUI 选 `/compact` → 真实 server `_com.wonderful/op/call` → fake provider 未见 `/compact` 文本）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0829-1 | 内置命令的 OpID 100% 属于 server `op.list` 目录，不存在悬空 op | `TestBuiltinCommandsMapOnlyToExistingControlOps` | ⬜ |
| AC-0829-2 | 识别出的 `/cmd` 执行时走 op 或闭集 UI 动作，绝不经 `session/prompt` 发给模型 | `TestResolveSlashOpArgsAndAliases`、`TestSlashCommandRoundTripsThroughServerOpBridge` | ⬜ |
| AC-0829-3 | 路径类 `/usr/...` 与未知命令不误拦截 | `TestResolveSlashDoesNotInterceptPaths` | ⬜ |
| AC-0829-4 | `@` 在 token 边界触发文件补全，选中回填精确替换原 token，模糊排序合理 | `TestFileAtCompletionReplacesToken`、`TestSlashCommandRoundTripsThroughServerOpBridge` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok / Claude Code slash | wonderful（本 issue） |
|---|---|---|
| 与模型边界 | slash 可能直接注入文本 | 严格映射 typed op，测试证明模型收不到 `/cmd` |
| 匹配实现 | 各语言自写/引 matcher | 直接复用已有 `sahilm/fuzzy`（bubbles 同款） |

## 9. 溯源

- `refs/pi/packages/tui/src/autocomplete.ts:131` — `AT_TRIGGER = "@"`。
- `refs/pi/packages/tui/src/autocomplete.ts:304` — `applyCompletion` 回填接口。
- `refs/pi/packages/tui/src/autocomplete.ts:552` — token 边界自然触发判断。
- `refs/pi/packages/tui/src/fuzzy.ts:1` — 模糊匹配语义（连续加分、间隙扣分）。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:67` — `session/prompt` 不做 slash 路由。
- `issues/deferred/0802-ui-commands.md` — 前期 slash 来源/别名/可见性设计。

## 10. 风险与回滚

- 风险：大仓库文件遍历慢 → 后台 goroutine 遍历并设 50ms 防抖与 50,000 文件上限，结果通过 channel 发回 reducer。
- 回滚：设置 `ui.slash_menu = false` 关闭补全浮层（用户仍可手打文本）。
