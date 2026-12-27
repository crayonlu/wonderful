# 0847 — cli.init-select: `wf init` 用编号列表选择厂商与默认模型，禁止逼用户默写 kind/model

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0847 |
| 插件 id | `cli.init-select` |
| 插件类型 (PluginKind) | Headless CLI Onboarding Select |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0839, 0103 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `wfprovider.Kinds` / `LookupKind` 与 0839 的 `initVendorDefaults`，零新依赖；`cmd/wf` 保持零 UI 库 |

## 1. 背景与目标 (Problem)

2026-12-27 实机运行 `wf init`，交互提示是：

```
Provider [openai]:
Model [gpt-4o]:
Base URL (optional) []:
API key env var (never paste a secret) [OPENAI_API_KEY]:
```

注册表里有 31 个 provider kind，用户必须默写 `anthropic` / `openrouter` 这类内部名字，再默写模型 ID。输错就 `WF2006`。这不是向导，是填空题。`cmd/wf` 必须保持零 TUI/GUI 依赖，所以这里用编号列表 + 回车接受默认，而不是引入 Bubbletea。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / claude-code**：`[unverified]`（`refs/` 未 materialize）。CLI 向导的最低标准是列出可选项并允许序号选择。
- **本仓既有基础**：`internal/wfcli/init.go:179` 的 `promptLine` 只做自由文本；`wfprovider.Kinds()` 已能返回全部 canonical kind；`initVendorDefaults` 已有 7 个常用厂商的默认模型与 env 名。

小结：不新增 TUI 库，把 `wf init` 的闭集字段改成编号选择，自由文本只留给真正开放的 Base URL。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Provider 编号列表**：交互模式打印全部 `wfprovider.Kinds()`（常用 7 厂商置顶并标注 `detected` 若对应 env 已存在），用户输入序号、kind 名或直接回车接受默认。
2. **Model 编号列表**：按所选 kind 列出该厂商已知默认模型（至少 `initVendorDefaults` 中的那一项；若该 kind 无默认，允许输入自定义 ID）。回车接受第一项。
3. **API key env**：给出该 kind 的默认 env 名，回车接受；仍禁止把密钥本身贴进向导。
4. **Base URL**：保持可选自由文本，因为这是开放字符串；有默认时回车接受。
5. **非交互与 flags 不变**：`--non-interactive`、`--provider`、`--model` 等现有自动化路径完全保留。
6. **`cmd/wf` 零 UI**：只使用 stdin/stdout 文本列表，不 import Bubbletea/Lipgloss。

## 4. 接口与契约 (Interface & contracts)

```go
// 交互选择：空输入返回 def；纯数字按 1-based 选中 items；否则按原文返回（随后仍走 LookupKind / 非空模型校验）
func promptSelect(reader *bufio.Reader, stdout io.Writer, label, def string, items []string) string
```

不变量：(1) 交互 `wf init` 的 stdout 必须出现编号 provider 列表；(2) 输入 `1` 或合法 kind 都能继续；(3) 写出的 TOML 仍是 `0600`、零明文密钥；(4) `--non-interactive` 输出与 0839 保持兼容；(5) `cmd/wf` 不引入 UI 依赖。

## 5. 验证方法 (Verification)

- 向 `wf init` 喂入编号选择脚本，断言写出的 provider/model 正确。
- `--non-interactive` 回归 0839 测试。
- `cmd/wf` 依赖扫描确认无 Bubbletea。

## 6. 测试方案 (Test plan)

- L2：`TestWFInitInteractiveSelectsProviderAndModelByNumber`
- L2：既有 `TestWFInitGeneratesValidConfigWithoutPlaintextSecrets`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0847-1 | 交互 `wf init` 打印编号 provider 列表，输入序号即可选定厂商与默认模型并写出合法配置 | `TestWFInitInteractiveSelectsProviderAndModelByNumber` | ✅ |
| AC-0847-2 | `--non-interactive` 与 flags 路径仍写出 `0600` 合法 TOML，且不含明文密钥 | `TestWFInitGeneratesValidConfigWithoutPlaintextSecrets` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 当前 `wf init` | wonderful（本 issue） |
|---|---|---|
| 厂商选择 | 默写 31 个 kind 名 | 编号列表，常用厂商置顶，检测到的 env 带标记 |
| 模型选择 | 默写模型 ID | 按厂商给出默认可选项，仍允许自定义 ID |
| 模块边界 | 已是 headless | 继续零 UI 库，只用文本编号列表 |

## 9. 溯源 (Sources & traceability)

- `internal/wfcli/init.go:91` — Provider 自由文本提示。
- `internal/wfcli/init.go:108` — Model 自由文本提示。
- `internal/wfprovider/kinds.go:513` — `Kinds()` 返回全部 canonical kind。
- `internal/wfcli/init.go:26` — 7 厂商默认模型表。
- [unverified] 未 materialize `refs/`，需求来自本仓实机 `wf init` 复现。

## 10. 风险与回滚 (Risks & rollback)

- 风险：脚本/CI 若向交互 `wf init` 喂空行，行为必须仍等于接受默认，避免破坏现有管道。
- 回滚：恢复 `promptLine` 即可回到 0839 行为；编号选择是纯 CLI 增量。
