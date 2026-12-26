# 0830 — tui.subagent-panel: TUI 子代理活动展示与只读子会话查看

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0830 |
| 插件 id | `tui.subagent-panel` |
| 插件类型 (PluginKind) | Subagent Activity & Child Session Viewer |
| 里程碑 | M7 |
| 优先级 | P2 |
| 状态 | proposed |
| depends-on | 0815, 0820, 0821 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P2` |
| 复用 (reuse) | 纯函数视图与状态归约；复用 0821 转录组件渲染子会话条目，不引新库 |

## 1. 背景与目标

Agent 并行派生多个子代理（subagent）处理调研、写测试、审查时，用户需要在不离开主对话的前提下看清「派了几个、谁在跑、谁卡住了等人输入、结果如何」，
并且能点进去查看子代理的完整过程或取消卡住的子代理。但按 ACP 官方规则，**子会话不能被随意 `session/prompt`**，所以 UI 上必须明确区分「主会话可输入」与「子会话只读观察（仅可 cancel）」。

## 2. 参考实现剖析

- **grok-build**：用户指南明确区分 agent 定义、persona 与 subagent（子代理是独立的子会话，拥有自己的上下文窗口，把总结回报父会话，不消耗父上下文）：
  `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/16-subagents.md:3`；后台子代理默认 `run_in_background` 运行（同文件 `:154`）。
- **pi**：子代理任务通过 spawn/wait 工具在会话中以任务形式展示，主视图保持精简。
- **claude-code-analysis**：Task 工具调用在 REPL 中以子代理卡片展示进度与最终 summary。
- **deepseek-harness**：区分父 root 会话与 managed descendant 的活动状态（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`）。

ACP 官方 subagent 规则（<https://agentclientprotocol.com/protocol/v1/subagents>，检索 2026-12-27）：
- `subagent_update` 的 `state` 四态：`running` / `requires_action` / `idle` / `unknown`；`idle` 可带 `stopReason`（`end_turn`、`cancelled`、`error`）；`state: null` 表示清除快照（**未确认**，不是 `idle`）。
- `state` 为 `null` 或 `unknown` 时**不得当作 running、idle、failed 或 cancelled** 处理。
- 子会话显示在其自身的 `session/update` 流上（`params.sessionId = child sessionId`）；客户端只能对 child 发 `session/cancel`（需 `capabilities.cancel`）；**不可**对 child 发 `session/prompt`（也不可 `load/resume/close`）。

## 3. wonderful 的 SOTA 设计

1. **状态模型（在 0820 `SessionModel` 中集成）**：
   - 在父 `SessionModel` 中维护 `Subagents map[childID]SubagentView`：`{ID, Title, Description, State, StopReason, HasCancelCap, LastSeq}`，并维护有序 `SubagentIDs`（首次公告顺序，不重复插入）。
   - 同时维护 child 自身的 `SessionModel`（挂在 `UiState.Sessions[childID]` 下，标 `IsChild = true`），子会话的所有 `session/update` 归约到 `UiState.Sessions[childID]`，不混进父会话的主文本转录！
   - `state` patch 规则严格实现：`Msg.State` 字段缺失 → 保留原 state；`null` → 设为 `StateUnknown`（显示「状态未确认」）；完整 `StateUpdate` 对象 → 替换整个 `State`/`StopReason`（不会残留旧的 `StopReason`）。
2. **转录中的子代理卡片（父会话内）**：
   - 在 spawn 工具卡片下方或会话侧边栏显示子代理徽标行：`◌ reviewer · 审查鉴权逻辑  [running]`（`running` 动态符号、`requires_action` 琥珀色 `● needs input`、`idle` 空心/完成、`unknown` `? unknown`）。
   - 点击或选中子代理行按 `Enter`：把 `ActiveSessionID` 切到 `childID`（详情视图顶部明确显示 `子会话（只读观察）· 按 Esc 返回父会话`）。
3. **子会话只读控制**：
   - 当 `ActiveSessionID` 对应的 `SessionModel.IsChild == true` 时，输入框禁用 prompt 发送（输入框 placeholder 显示「子会话只读观察；按 Ctrl+C/X 取消子代理，Esc 返回父会话」，或者把输入框区域替换为「子会话观察中」操作条）；
   - 即使键盘敲字符也**绝不向 child 发 `session/prompt`**；提供 `Cancel 子代理` 按钮（快捷键 `Ctrl+X`）——仅当 `SubagentView.HasCancelCap` 为 true 时显示可用，点击发送 `session/cancel {sessionId: childID}`。
   - 回到父会话：按 `Esc` 或 `Backspace`（非输入态）回到外层 `params.sessionId` 的父会话（从 `subagent_update` 的外层 ID 记录的 `ParentSessionID` 字段找直接父，支持多层嵌套逐级回退）。

## 4. 接口与契约

```go
type SubagentView struct {
    ID           string
    ParentID     string // 直接父（来自外层 params.sessionId）
    Title        string
    Description  string
    State        string // running | requires_action | idle | unknown
    StopReason   string
    HasCancelCap bool
}
// CanPromptSession 纯函数：决定详情页输入框是否允许提交 prompt
func CanPromptSession(sm SessionModel) bool { return !sm.IsChild }
```

不变量：(1) 子会话的所有实时文本 `TextDelta` 只出现在 `Sessions[childID]`，父会话 `SessionModel` 的 assistant 文本总字节不含子代理文本；
(2) 对 `IsChild=true` 的 session 模拟输入 `Enter` 发送时 `session/prompt` effect 数量为 0；
(3) 无 `capabilities.cancel` 的子会话发送 `session/cancel` 的快捷键不生效。

## 5. 验证方法

1. 状态 patch 测试：先发 `{state:{state:"running"}}` → 再发只含 `title` 的 patch（state 省略）断言仍为 `running`；再发 `state: null` 断言变为 `unknown`（不是 `idle`）；再发 `{state:{state:"idle", stopReason:"error"}}` → 再发 `{state:{state:"idle"}}` 断言旧 `stopReason` 被清除为空。
2. 隔离流测试：模拟 `subagent_update`（外层 `p1`、内层 `c1`）与随后外层 `params.sessionId = "c1"` 的 `agent_message_chunk` "child-secret-text"，断言父 `Sessions["p1"]` 转录文本不含 `"child-secret-text"`，而 `Sessions["c1"]` 含该文本。
3. 只读交互测试：切到 `c1` 详情视图，模拟输入 `"help me"` 并按 `Enter` → 断言零 `session/prompt` effect；按 `Ctrl+X`（在有 `cancel` 能力时）→ 断言恰好发出一次 `session/cancel` 携带 `sessionId: "c1"`。
4. 嵌套回退测试：`root → sub1 → sub2` 三层公告，在 `sub2` 按 Esc 回到 `sub1` 再按回到 `root`。

## 6. 测试方案

- **L1 单测**：`TestSubagentStatePatchNullVsOmittedAndReplace`、`TestChildEventsNeverMixIntoParentTranscript`、`TestChildSessionReadOnlyNeverSendsPrompt`、`TestChildCancelOnlyWithCapability`。
- **L5 golden**：`TestParentWithSubagentCardsAndChildDetailGolden`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0830-1 | `state` 省略/null/完整对象三种 patch 严格按 ACP 规则更新，null 显示 `unknown` 而非 `idle` | `TestSubagentStatePatchNullVsOmittedAndReplace` | ⬜ |
| AC-0830-2 | 子会话事件独立流式更新到 `Sessions[childID]`，不混入父会话文本 | `TestChildEventsNeverMixIntoParentTranscript` | ⬜ |
| AC-0830-3 | 子会话只读：`session/prompt` 永不发送；`session/cancel` 仅在声明能力时可用 | `TestChildSessionReadOnlyNeverSendsPrompt`、`TestChildCancelOnlyWithCapability` | ⬜ |
| AC-0830-4 | 父详情内子代理卡片与多层嵌套逐级返回视图渲染正确 | `TestParentWithSubagentCardsAndChildDetailGolden` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 自造子代理面板 | wonderful（本 issue） |
|---|---|---|
| 协议合规 | 常允许向子会话自由 prompt（违反 ACP） | 严格只读 + 仅 cancel（ACP 官方规则内建到 reducer） |
| 状态准确性 | 把 state:null 当 idle | 显式区分未确认与 idle |

## 9. 溯源

- <https://agentclientprotocol.com/protocol/v1/subagents>（2026-12-27）— `subagent_update` patch 语义、state 四态、只许 cancel 禁 prompt 规则。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/16-subagents.md:3` — 子代理独立上下文与 summary 回报定义。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/16-subagents.md:154` — `run_in_background` 默认后台运行。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — managed descendant 活动跟踪。

## 10. 风险与回滚

- 风险：重连/回放时 `subagent_update` 早于 child 普通 update 到达的保证 → 依赖 0815 与 EventHub 公告屏障，并在 reducer 中即使遇到未知 child 事件也创建占位容器（不崩溃），公告到达后补填标题/状态。
- 回滚：关闭 `subagents` 客户端能力声明（0815）则 server 不发子代理协议更新，界面自动退回普通工具卡片展示。
