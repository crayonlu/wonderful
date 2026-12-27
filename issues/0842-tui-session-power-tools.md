# 0842 — tui.session-power-tools: 会话内搜索 (Ctrl+F)、全部工具卡片展开 (Ctrl+O) 与 /copy 复制回答

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0842 |
| 插件 id | `tui.session-power-tools` |
| 插件类型 (PluginKind) | Session Navigation & Productivity |
| 里程碑 | M9 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0821, 0825, 0828 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `tui/transcript` 缓存视口与 `tui/reducer` 纯函数消息，零新依赖 |

## 1. 背景与目标 (Problem)

真实长会话（几十轮对话、上百次 tool call 和大段 diff）里，有三个高频痛点尚未解决：
1. 想在长历史里找某个报错或文件名，只能手动一页页翻（缺 `Ctrl+F` 会话内搜索与 `n`/`N` 跳转）；
2. 想看本轮所有 shell 输出、thinking 与展开 diff，只能切到 scrollback 逐张按 `Tab`（缺一键 `Ctrl+O` 全部展开/折叠）；
3. 想复制 Agent 给出的最终代码/命令，在开启鼠标模式的 alt-screen 终端里框选很不顺手（缺 `/copy` 一键复制最近一条 Assistant 回复）。

## 2. 参考实现剖析 (How the references do it)

- **claude-code / grok-build / pi**：[unverified]（`refs/` 未 materialize；`Ctrl+O` 展开全部工具/思考详情、`Ctrl+F` 会话内搜索、`/copy` 复制最后回答均为高频日常能力）。
- **本仓既有基础**：`tui/transcript` 已具备 O(log N) 前缀和视口定位与 `Expanded` 展开 inline diff；`tui/reducer` 具备纯函数状态更新机制。

小结：三项能力全部可以干净地落在 `tui/reducer`（纯 `SetAllExpandedMsg`）与 `tui/app/power_tools.go` 中，零侵入底层引擎。

## 3. wonderful 的 SOTA 设计 (Design)

1. **`Ctrl+O` 全部展开 / 折叠工具与思考卡片**：
   - 在 `tui/reducer` 新增纯消息 `SetAllExpandedMsg{SessionID string, Expanded bool}`，统一翻转当前会话所有 `EntryToolCall` 与 `EntryThinking` 的 `Expanded` 字段（克隆切片保持纯函数不变量）。
   - 在 `tui/app` 会话视图按 `Ctrl+O` 切换全部展开/折叠状态，清除相关 layout 缓存并提示 `Expanded all tool cards` / `Collapsed all tool cards`。
2. **`Ctrl+F` 会话内搜索与跳转（`tui/app/power_tools.go`）**：
   - 会话视图按 `Ctrl+F` 打开搜索条（渲染在 composer 上方：`Find: <query>▏ (2/7) · Enter next · Shift+Enter prev · Esc close`）。
   - 不区分大小写扫描当前会话渲染行（按视口行号记录全部命中），实时跳转到首个命中并设置 `m.followTail = false`、`m.scrollTop = matchLine`；`Enter` / `Down` 跳下一个，`Up` 跳上一个，`Esc` 关闭搜索条。
   - 搜索命中行在视口中以 `NeedsInput` / `Accent` 高亮提示。
3. **`/copy` 复制最近一条 Assistant 回复**：
   - 注册 `/copy`（别名 `/cp`）为本地 UI 动作 `uiKindCopyLast`。
   - 查找当前会话最新一条非空 `EntryAssistantText`：调用可注入的 `CopyFunc`（默认在 macOS 调 `pbcopy`，Linux 依次尝试 `wl-copy`/`xclip`/`xsel`，若系统剪贴板命令不可用则优雅降级或返回清晰提示，测试中注入内存 `CopyFunc` 确定性断言）。
   - 成功后提示 `Copied <N> chars to clipboard`；无 Assistant 回复时提示 `No assistant reply to copy`。

## 4. 接口与契约 (Interface & contracts)

```go
// tui/reducer/types.go
type SetAllExpandedMsg struct {
    SessionID string
    Expanded  bool
}

// tui/app/app.go Config field (injectable for tests)
CopyFunc func(text string) error
```

不变量：(1) `SetAllExpandedMsg` 不修改旧 `UiState`；(2) `Ctrl+O` 两次后恢复原折叠状态；(3) `Ctrl+F` 命中索引循环翻页永不越界，无命中显示 `(0/0)`；(4) `/copy` 绝不发 `session/prompt`，复制文本与最后一条 `EntryAssistantText` 逐字节一致。

## 5. 验证方法 (Verification)

- `tui/tests/app/` 验证 `Ctrl+O` 全部展开/折叠工具与思考卡片（含展开 inline diff）、`Ctrl+F` 多命中搜索跳转与 `Esc` 退出、`/copy` 复制最后一条 Assistant 回复及空会话保护。

## 6. 测试方案 (Test plan)

- L1/L2：`TestAppCtrlOTogglesAllToolAndThinkingCards`、`TestAppCtrlFSearchFindsAndJumpsMatches`、`TestAppCopyCommandCopiesLastAssistantReply`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0842-1 | 会话视图按 `Ctrl+O` 一键展开/折叠全部工具与思考卡片并更新提示，保持 reducer 纯函数不变量 | `TestAppCtrlOTogglesAllToolAndThinkingCards` | ⬜ |
| AC-0842-2 | 会话视图按 `Ctrl+F` 打开搜索条，实时统计 `(cur/total)` 并跳转视口到对应行，按 `Esc` 关闭 | `TestAppCtrlFSearchFindsAndJumpsMatches` | ⬜ |
| AC-0842-3 | `/copy` 将最新一条 `EntryAssistantText` 逐字节送入剪贴板（可注入测试），空回复给出友好提示且不发模型 | `TestAppCopyCommandCopiesLastAssistantReply` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 长会话人肉翻页 | wonderful（本 issue） |
|---|---|---|
| 长会话效率 | 找不到报错、逐张点开 diff、鼠标难复制 | `Ctrl+F` 秒搜、`Ctrl+O` 一键全展 diff/输出、`/copy` 一键复制 |

## 9. 溯源 (Sources & traceability)

- `tui/transcript/transcript.go:200` — `Expanded` 工具卡片展开内联 diff 机制。
- `tui/reducer/types.go` — `EntryAssistantText` / `EntryToolCall` / `EntryThinking`。
- [unverified] 未 materialize `refs/`，需求直接来自日常主力使用审计。

## 10. 风险与回滚 (Risks & rollback)

- 风险：无图形环境的 SSH Linux 主机可能缺 `xclip`/`wl-copy` → 剪贴板写入失败时返回清晰提示并允许用户通过 OSC 52 兜底，绝不崩溃。
- 回滚：三项均为纯 TUI 增量，零影响服务端与核心引擎。
