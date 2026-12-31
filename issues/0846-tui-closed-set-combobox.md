# 0846 — tui.closed-set-combobox: 闭集参数一律走可过滤选择器，真实 server 的 /model 必须列出可用模型

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0846 |
| 插件 id | `tui.closed-set-combobox` |
| 插件类型 (PluginKind) | TUI Combobox & Live Model Catalogue |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0829, 0837, 0841, 0845 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用既有 `pickerModal`、`github.com/sahilm/fuzzy`、`wfprovider.LoadProviderConfig` / `DiscoverFromEnv`，零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-27 实机复现：在真实 `wf-server`（仅 `OPENAI_API_KEY` 零配置）上打开会话后输入 `/model` 并回车，圆角弹窗标题是 `Choose model`，正文却是 `(no matching items)`。用户只能 Esc 后手打完整模型 ID。slash 面板把 `/model` 标成 `<model>`，Tab 补全后输入框变成 `› /model ▏`，参数列表不会出现。`/theme` 只会静默轮换，没有可选列表。0841 的测试全部打在假 RPC 上，0845 真实全链路套件没有覆盖 `/model`，所以这条日常路径从未被门禁拦住。

目标：凡是闭集参数（模型、effort、theme），TUI 必须给出可过滤 combobox；真实 server 的 `model.list` 必须返回当前配置/环境里真正能切的模型，禁止空列表把用户逼回手打。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / claude-code / pi**：`[unverified]`（`refs/` 未 materialize）。通用交互是：无参命令打开可过滤列表，↑/↓ + Enter 确认，输入即过滤；自定义值仍可提交。
- **本仓既有基础**：`tui/app/picker.go` 已有 model/effort 弹窗；`internal/wfcontrol/catalog.go:117-122` 在 `cx.Models == nil` 时返回空数组；`server/app/control.go` 与 `runtime.BindControlSeams` 从未给 `cx.Models` 赋值；`tui/app/commands.go:121-127` 在 slash 草稿出现空格后直接关掉面板。

小结：弹窗壳已经在，缺的是真实目录、参数阶段继续出列表、以及闭集命令的统一入口。

## 3. wonderful 的 SOTA 设计 (Design)

1. **真实 `model.list` 目录（server + control seam）**：
   - 新增纯函数收集可用模型 ID（去重、稳定排序）：显式 `config.toml` 的 `default_model` 与各 provider `model`；否则 `DiscoverFromEnv` 得到的厂商默认模型；再并上 server `DefaultModel` 与当前会话模型。
   - `handleOpCall` / `BindControlSeams` 必须设置 `cx.Models`。`cx.Models == nil` 时不得再假装成功返回空数组；应走同一收集函数，保证零配置也能列出至少当前默认模型（例如 `gpt-4o`）。
2. **slash 参数阶段继续当 combobox**：
   - 面板选中 `/model`、`/effort`、`/theme` 后，Tab 或 Enter 直接打开对应 picker，禁止只把草稿改成 `/model `。
   - 用户手打 `/model `（命令名后出现参数前缀）时，在输入框上方继续显示该命令的参数候选，过滤词取空格后的文本；Enter 应用高亮项。
   - `/model <id>`、`/effort <level>`、`/theme <name>` 带完整参数时仍直达执行。
3. **picker 是 combobox，不是死列表**：
   - 列表为空或过滤无匹配时，Enter 把当前 Filter 当作自定义值提交（模型 ID / theme 名）；Filter 为空则保持打开并提示可输入自定义 ID。
   - `/theme` 打开本地闭集：`wonderful-night` / `wonderful-day` / `tokyo-night` / `terminal`，标出当前主题；不再靠反复执行来轮换碰运气。
   - `/effort` 保持 0841 的四档列表。
4. **0845 真实全链路补上门禁**：真实 `app.Model` ↔ 真实 `wf-server` 上，裸 `/model` 必须看到至少一个真实模型名（零配置 OpenAI 路径为 `gpt-4o`），Enter 后状态栏模型名更新。

## 4. 接口与契约 (Interface & contracts)

```go
// server 或 internal/wfrun：为 ControlCtx.Models 提供目录
func AvailableModels(configPath, defaultModel, sessionModel string, getenv func(string) string) []string

// tui/app：闭集 slash 命令打开 picker，而不是留下待手打参数
func (m *Model) pickerCommand(sid, text string) (tea.Cmd, bool)
```

不变量：(1) 真实 server 上 `model.list` 的 `models` 非空，且包含当前默认模型；(2) Tab 完成 `/model` 必须打开 picker，不得只留下 `/model `；(3) `/theme` 必须能从列表选定主题；(4) 自定义模型 ID 仍可通过 Filter + Enter 提交；(5) `tui/` 不 import `internal/` 或 `server/`。

## 5. 验证方法 (Verification)

- 真实 server E2E：零配置启动 → 建会话 → `/model` → 屏幕出现 `gpt-4o`（或当前默认模型）且不出现 `(no matching items)` → 选中另一项或确认当前项 → roster `ModelID` 更新。
- 假 RPC 集成：slash 面板对 `/model` 按 Tab 打开 `Choose model`；输入 `/model ` 后仍能看到模型候选；`/theme` 打开主题列表并切换。
- 单测：`AvailableModels` 在仅 `OPENAI_API_KEY` 时包含 `gpt-4o`；显式 config 的多个 provider model 全部出现。

## 6. 测试方案 (Test plan)

- L1：`TestAvailableModelsFromEnvAndConfig`
- L2：`TestAppSlashTabOpensModelPicker`、`TestUXThemeColoringAndMono`、`TestAppModelPickerAcceptsCustomFilter`
- L3：`TestRealServerTUIModelPickerListsConfiguredModels`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0846-1 | 真实 wf-server 上裸 `/model` 列出至少当前默认模型，不出现空列表 `(no matching items)` | `TestRealServerTUIModelPickerListsConfiguredModels` | ✅ |
| AC-0846-2 | slash 面板对 `/model` 按 Tab 或 Enter 打开 Model Picker，不得只把草稿补成 `/model ` | `TestAppSlashTabOpensModelPicker` | ✅ |
| AC-0846-3 | （已由单一 terminal-native 主题方案替代，移除 `/theme` 切换器）终端原生主题始终生效且遵循 `NO_COLOR` | `TestUXThemeColoringAndMono` | ✅ |
| AC-0846-4 | Model Picker 在无匹配项时可用 Filter 文本作为自定义模型 ID 提交 `model.set` | `TestAppModelPickerAcceptsCustomFilter` | ✅ |
| AC-0846-5 | `AvailableModels` 在仅 OpenAI env 时包含 `gpt-4o`，在显式多 provider config 时包含各 provider 的 model | `TestAvailableModelsFromEnvAndConfig` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 当前 0841 假绿 | wonderful（本 issue） |
|---|---|---|
| 真实目录 | 假 RPC 有模型，真 server 返回空数组 | `model.list` 接上 config/env 目录，真实 E2E 看见模型名 |
| 参数输入 | 面板暗示手打 `<model>`，Tab 后只剩空白参数 | 闭集命令 Tab/Enter 直接进 combobox，自定义值仍可提交 |
| 主题 | `/theme` 盲轮换 | 四主题列表点选，当前项可见 |

## 9. 溯源 (Sources & traceability)

- `internal/wfcontrol/catalog.go:117` — `cx.Models == nil` 时返回空 `models`。
- `server/app/control.go:29` — `ControlCtx` 未设置 `Models`。
- `internal/wfrun/runtime_turn.go:149` — `BindControlSeams` 未设置 `Models`。
- `tui/app/commands.go:121` — slash 草稿含空格即关闭面板。
- `tui/app/commands.go:167` — Tab 对带 `ArgHint` 的命令只补全命令名加空格。
- `tui/app/picker.go:194` — 无匹配项时 Enter 直接忽略。
- `tui/tests/app/picker_test.go:37` — 0841 只覆盖假 RPC。
- [unverified] 未 materialize `refs/`，交互标准来自本仓实机复现与既有 Grok Build TUI 最低标准。

## 10. 风险与回滚 (Risks & rollback)

- 风险：目录收集若误读密钥字段会泄漏 → 只收集 model ID / provider 名，测试断言结果不含 `API_KEY` 值。
- 风险：自定义 Filter 提交可能把过滤词误当成模型 → 仅在过滤结果为空时把 Filter 当自定义 ID；有匹配项时 Enter 仍提交高亮项。
- 回滚：恢复 `cx.Models` 空实现会让本 issue 的真实 E2E 失败，不得在未修目录前把 0846 标 done。
