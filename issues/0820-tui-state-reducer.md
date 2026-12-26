# 0820 — tui.reducer: 纯函数状态归约器与转录模型

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0820 |
| 插件 id | `tui.reducer` |
| 插件类型 (PluginKind) | Pure State Reducer & Transcript Model |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0805, 0819 |
| blocks | 0821, 0822, 0824 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 纯 Go struct/切片，不依赖 bubbletea 类型（保持纯函数可测性）；Markdown 用 glamour v2 仅在渲染阶段 |

## 1. 背景与目标

TUI 最容易腐化的地方就是状态散落：回调里直接 append 到 `messages` 切片、工具完成时不知道改哪一条、重连补拉导致同一句话出现两遍、
切 session 时串显示。本 issue 建立一个纯函数 reducer：所有服务端事件与用户意图统一变成 `Msg`，经 `(State, Msg) -> (State, []Effect)` 归约，
同一事件序列无论实时到达还是断线后重放，最终得到的 `UiState` 必须完全一致。

## 2. 参考实现剖析

- **grok-build**：dashboard 视图明确「每帧从 agent 列表重建行，不缓存（Rows are rebuilt every render frame off `app.agents`）」的派生思想（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/mod.rs`），
  且区分 `isReplay` 扩展标记来标记回放更新（`refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20` 区域处理 `x.ai/session/update` 分类）。Acm 事件转换器把 `ToolCall` 按 `toolCallId` 更新而不是新建重复卡片（ACP 标准 `tool_call_update` 语义）。
- **pi**：pi 的组件 `render()` 是纯展示，状态由上层会话状态驱动（`refs/pi/packages/tui/README.md:12` 的 Component 接口思想）。
- **claude-code-analysis**：`QueryEngine` 与状态层解耦（`refs/claude-code-analysis/analysis/01-architecture-overview.md:239`），UI 只是消费消息流。
- **deepseek-harness**：`session/update` 的工具更新规则（ACP 官方：除 `toolCallId` 外只含要改的字段，省略/`null` 表示保持原值）在 C/S 桥接里最容易被写错成全量覆盖丢失 `title`（见下条契约）。

小结：reducer 是纯函数 + 每个 session 独立的 `SessionModel` 分片（多会话互不污染）+ 增量字段合并（而非整条覆盖）是三个关键设计点。

## 3. wonderful 的 SOTA 设计

1. **多会话状态分片**：顶层 `UiState` 含：
   - `Conn`：连接状态（Ready/Reconnecting/Failed）、server 版本、当前焦点视图（`ViewDashboard` / `ViewSession`）；
   - `Roster map[string]RosterRow` + `PinnedOrder []string`：来自 server `_com.wonderful/roster/changed` 与快照；
   - `Sessions map[string]*SessionModel`：每个已打开 session 独立的转录模型；切换当前查看的 session 只改 `ActiveSessionID`，不清空其他会话的流式缓冲或草稿。
2. **`SessionModel` 转录条目（`Entry`）**：
   - 闭集 `Kind`：`user` / `assistant_text` / `thinking` / `tool_call` / `plan` / `subagent_ref` / `compaction` / `notice`（hook/系统提醒）/ `error`。
   - 字段：`ID`、`ToolCallID`、`Title`、`ToolKind`（read/edit/execute...）、`ToolStatus`（pending/in_progress/completed/failed）、`Text`、`RawInput`、`RawOutput`、`Diffs []DiffItem`、`Children []SubagentInfo`、`UpdatedSeq uint64`。
3. **事件归约规则（严格对齐 ACP `session/update` 字段更新规则）**：
   - `agent_message_chunk`：追加到当前 turn 末尾的 `assistant_text` 条目（若末尾不是 `assistant_text` 或已被用户/工具条目打断则新开一条）。
   - `tool_call`：新建 `tool_call` 条目（`toolCallId` 唯一索引）；若已存在同 `toolCallId` 的条目（重连重放）则走合并逻辑而不新增。
   - `tool_call_update`：找到 `toolCallID` 对应条目，**只更新消息里非 `nil`/非缺省出现的字段**（`title` 省略则保留原标题，`status` 更新，`content` 非 nil 时按 ACP 规则整体替换 content 数组并解析其中 `diff`/`text`/`terminal` 项），绝不把没传的字段清空。
   - `plan`：更新或新建当前 plan 卡片。
   - 交互撤销 `_com.wonderful/interaction/resolved`：清除 `UiState` 中该 `interactionId` 的 modal/peek 状态（未知 `interactionId` 无操作，对标 Grok 测试语义 `refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/tests/interactions.rs:5`）。
   - **幂等与乱序防护**：实时事件带 `seq`（从 `_meta["com.wonderful/seq"]` 取），`seq <= lastAppliedSeq` 的重复事件直接忽略；跨 turn 的 `generation` 较旧 delta 忽略；切换 `ActiveSessionID` 不影响其他 session。
4. **草稿与视图状态**：每 session 维护 `Draft string`、`Cursor`、`ViewportScroll`、`FollowTail bool`（用户上滚看历史时暂停自动吸底，滚到底自动恢复吸底）。

## 4. 接口与契约

```go
// 纯归约函数（无 goroutine、无 I/O、无时间随机源；时间由 Msg.NowMs 传入）
type Msg interface{ isMsg() } // 或 tagged struct
type Effect interface{ isEffect() }

func Reduce(st *UiState, msg Msg) (next *UiState, effects []Effect)
// 约定：Reduce 不原地修改入参 st（返回新值或不可变拷贝，保证旧快照可安全用于渲染/测试）
```

不变量：(1) `Reduce` 纯函数（同输入必同输出，不修改传入指针指向的数据）；(2) 任意合法事件序列重放两次（实时一遍 + 断线全量 `load` 一遍），最终 `SessionModel` 文本与工具卡片集合等价（幂等去重）；
(3) `tool_call_update` 只携带部分字段时保留原有未指定字段；(4) 每个 `toolCallID` 在 `SessionModel` 中唯一。

## 5. 验证方法

1. 字段合并测试：先发 `tool_call` 含 `title:"写文件"` 和 `rawInput`，再发只带 `{toolCallId, status:"in_progress"}` 的 `tool_call_update`，断言 `title` 与 `rawInput` 未丢；再发带 `content` 的 update，断言 content 更新而 title 仍在。
2. 重放等价 property：构造随机 200 个合法 ACP `session/update` 事件（文本、工具、plan、compaction），一路实时应用得到 `S1`，模拟断线后全量重新回放得到 `S2`，断言 `S1` 的规范化投影与 `S2` 相等（忽略无意义的合并 seq 元数据）；并且重复投递同一批事件 3 次后状态与投递 1 次相同。
3. 不可变性测试：对初始状态调用 `Reduce`，断言原 `UiState` 的字节快照未改变。
4. 多会话隔离测试：session A 流式输出时切换 `ActiveSessionID` 到 B 发 prompt，回到 A 时 A 的流式内容完整无串入 B 的文字。

## 6. 测试方案

- **L1 单测**：`TestReducerToolUpdateMergesPartialFields`、`TestReducerIgnoresDuplicateAndStaleSeq`、`TestReducerInteractionResolvedDismissesModal`。
- **L7 property**：`TestProptestReplayEqualsLiveAndIdempotent`、`TestProptestReducePureDoesNotMutateInput`。
- **L3 多会话测试**：`TestConcurrentSessionsDoNotCrossText`（假事件流并发灌入 A/B，断言各自独立）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0820-1 | `tool_call_update` 仅更新指定字段，省略的 `title`/`rawInput` 原样保留；`toolCallID` 唯一条目 | `TestReducerToolUpdateMergesPartialFields` | ⬜ |
| AC-0820-2 | 重复投递事件幂等、低 `seq` 或旧 `generation` 事件被忽略；实时与断线重放最终状态等价 | `TestReducerIgnoresDuplicateAndStaleSeq`、`TestProptestReplayEqualsLiveAndIdempotent` | ⬜ |
| AC-0820-3 | `Reduce` 纯函数不修改入参；收到撤销广播关闭匹配弹窗、未知 ID 无操作 | `TestProptestReducePureDoesNotMutateInput`、`TestReducerInteractionResolvedDismissesModal` | ⬜ |
| AC-0820-4 | 多会话并行事件与来回切换查看不串文字、不丢草稿 | `TestConcurrentSessionsDoNotCrossText` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok / Claude Code TUI | wonderful（本 issue） |
|---|---|---|
| 状态更新 | 可变结构体回调中各处修改 | 纯函数 `Reduce` + 不可变状态快照，property 可证 |
| 重连一致性 | 易重复或漏帧 | seq 幂等 + replay-equals-live property 机械证明 |
| `tool_call_update` 部分字段 | 易整条覆盖丢 title | 显式字段合并并测试锁定 ACP 语义 |

## 9. 溯源

- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— `tool_call_update` 仅包含变更字段、content 非空则整体替换。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20` — 回放扩展更新与普通更新的统一分类思想。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/tests/interactions.rs:5` — 撤销弹窗对未知 ID 无操作。
- `refs/pi/packages/tui/README.md:12` — Component 纯 render 展示层。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:239` — 无 UI 执行层思想。

## 10. 风险与回滚

- 风险：每 delta 复制整棵 `UiState` 在大历史下 O(N) 分配 → `Reduce` 只浅拷贝顶层 `UiState` 与当前修改的 `SessionModel` 切片头（写时拷贝），工具索引 `map[string]int` 不复制全表（持久化只读 map 或局部 copy-on-write），0805 纯渲染直接读快照。
- 回滚：纯新增 `tui` 内 `state` 包。
