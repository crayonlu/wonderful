# 0841 — tui.interactive-pickers: 交互式 /model 与 /effort 模糊选择弹窗

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0841 |
| 插件 id | `tui.interactive-pickers` |
| 插件类型 (PluginKind) | Interactive Picker Modals |
| 里程碑 | M9 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0829, 0837 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `github.com/sahilm/fuzzy` 与既有 `tui/app/modal_chrome.go` 圆角弹窗框架，零新依赖 |

## 1. 背景与目标 (Problem)

日常使用编码 Agent 时切换模型（`/model`）和推理强度（`/effort`）是最高频操作之一。目前在 `wf-tui` 中输入不带参数的 `/model` 会直接调用 `model.set {"model":""}` 并失败报错；输入不带参数的 `/effort` 同理。用户不得不凭记忆手打完整的模型 ID（如 `claude-sonnet-4-5` 或 `deepseek-reasoner`），体验远不及现代 TUI。

## 2. 参考实现剖析 (How the references do it)

- **claude-code / grok-build / pi**：[unverified]（`refs/` 未 materialize；通用直觉是：无参 `/model` 弹出可模糊过滤的模型列表并标出当前模型，`↑/↓` + `Enter` 即刻切换；带参 `/model <id>` 仍直接生效）。
- **本仓既有基础**：`internal/wfcontrol/ops.snapshot` 已有 `model.list`、`model.set`、`effort.set`；`tui/app/modal_chrome.go` 已有居中圆角弹窗 `frameModal`；`tui/go.mod` 已有 `github.com/sahilm/fuzzy`。

小结：抽象一个轻量的通用 `pickerModal`（复用 `frameModal` + `fuzzy.Find`），同时服务无参 `/model` 与 `/effort`，带参路径保持不变。

## 3. wonderful 的 SOTA 设计 (Design)

1. **通用圆角选择弹窗（`tui/app/picker.go`）**：
   - `pickerModal{kind: "model"|"effort", title, filter, items []pickerItem, selected int, current string}`；
   - 支持键位：`↑/↓` 移动选中、键入可打印字符实时用 `sahilm/fuzzy` 过滤、`Backspace` 删过滤词、`Enter` 选中执行对应 `opCall`（`model.set` / `effort.set`）并关闭弹窗、`Esc` 取消关闭（不发网络请求）。
   - 当前生效项带 `●` 语义标记（`Success` 色），选中项带 `▌ `（`Accent` 粗体）。
2. **无参 `/model` 与 `/effort` 自动触发**：
   - 提交 `/model`（无参数）时调用 `_com.wonderful/op/call {op: "model.list"}`，解码模型列表后打开 Model Picker（支持 `{models: [...]}` / 数组 / `{items: [...]}` 多种结构，空列表时展示清晰提示不崩）。
   - 提交 `/effort`（无参数）时直接打开内置 4 档 Effort Picker（`low` / `medium` / `high` / `max`，附简短说明）。
   - 提交 `/model <id>` 或 `/effort <level>`（带非空参数）仍直接发 `model.set` / `effort.set` 并走 `0837` 转录回显与状态栏刷新。

## 4. 接口与契约 (Interface & contracts)

```go
// tui/app/picker.go
type pickerItem struct {
    ID          string
    Label       string
    Description string
}
type pickerModal struct {
    Kind     string // "model" | "effort"
    Title    string
    Current  string
    Filter   string
    Items    []pickerItem
    Selected int
}
```

不变量：(1) 无参 `/model` 调用 `model.list` 而绝不调用空的 `model.set`；(2) 在 Picker 中输入过滤词实时收窄列表，按 `Enter` 发送所选 `model.set`/`effort.set` 并更新状态栏；(3) 按 `Esc` 关闭弹窗且零副作用；(4) `Mono` 主题无硬编码 ANSI。

## 5. 验证方法 (Verification)

- `tui/tests/app/` 集成测试验证无参 `/model` 触发 `model.list` → 弹窗渲染当前模型标记 → 模糊输入过滤 → `Enter` 发 `model.set` 并刷新状态栏；验证无参 `/effort` 弹窗切换；验证带参 `/model foo` 直通；验证 `Esc` 取消。

## 6. 测试方案 (Test plan)

- L1/L2：`TestAppModelPickerFuzzyFilterAndSelect`、`TestAppEffortPickerSelectAndCancel`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0841-1 | 无参 `/model` 调用 `model.list` 并打开居中圆角 Model Picker，标记当前模型且不发空 `model.set` | `TestAppModelPickerFuzzyFilterAndSelect` | ⬜ |
| AC-0841-2 | Model Picker 支持模糊过滤、`↑/↓` 选择与 `Enter` 确认调用 `model.set` 并即时刷新状态栏模型名 | `TestAppModelPickerFuzzyFilterAndSelect` | ⬜ |
| AC-0841-3 | 无参 `/effort` 打开 4 档 Effort Picker，选择后发 `effort.set`，按 `Esc` 干净取消无副作用 | `TestAppEffortPickerSelectAndCancel` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 手敲模型全名 | wonderful（本 issue） |
|---|---|---|
| 切换效率 | 记不住全名、敲 `/model` 报错 | 无参弹窗模糊即选，带参直接生效，双模式全覆盖 |

## 9. 溯源 (Sources & traceability)

- `tui/commands/commands.go:59` — `/model` 与 `/effort` 命令定义。
- `tui/app/modal_chrome.go:18` — `frameModal` 居中圆角弹窗。
- `internal/wfcontrol/ops.snapshot:15` — `model.list` / `model.set` / `effort.set`。
- [unverified] 未 materialize `refs/`，需求直接来自本仓实查。

## 10. 风险与回滚 (Risks & rollback)

- 风险：`model.list` 返回格式因 provider 插件不同略有差异 → 解析器同时兼容 `[]string`、`[]struct{id,name}` 与 `{models:[...]}`。
- 回滚：纯 TUI 弹窗增量，不影响带参 `/model <id>` 与服务端协议。
