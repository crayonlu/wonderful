# 0834 — server.event-fidelity: 全保真 live 与 replay ACP 事件投影及流式工具输出

> M8 — Harness 全栈 SOTA 精修（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0834 |
| 插件 id | `server.event-fidelity` |
| 插件类型 (PluginKind) | C/S Event Projection & Replay |
| 里程碑 | M8 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0810, 0813, 0820 |
| blocks | — |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 复用 `server/hub`、`internal/wfdurable` 与 ACP v1 `session/update` 规范，不引入新依赖 |

## 1. 背景与目标 (Problem)

当前 `internal/wfshell/tools.go` 已通过 `wfcore.ReportToolProgress(ctx, "output_chunk", ...)` 节流推送长命令的实时输出，`wfcore` 也定义了 `ToolProgressed`、`ErrorEvent`、`CompactionApplied` 等事件，但 `server/app/types.go` 的 `sessionUpdateFromEnvelope` 只映射了 `text_delta`、`tool_started`、`tool_finished`、`tool_content`、`user_image_chunk`，其余事件全部落入空操作 `session_info_update`。同时 `server/app/session_registry.go` 的 `buildReplayUpdates` 在 `session/load` 重放时只回放了 `ItemUser`、`ItemAssistant`（纯文本）和裸 `ItemToolCall`，丢弃了 `ItemToolResult`、推理 thinking 与工具入参。用户运行 `go test`/构建命令或重连历史会话时看不到实时日志流与完整历史。

## 2. 参考实现剖析 (How the references do it)

- **ACP v1 规范**（<https://agentclientprotocol.com/protocol/v1/tool-calls>，检索 2026-12-27）：`tool_call` 携带 `toolCallId`、`title`、`kind`、`status`、`rawInput`；后续 `tool_call_update` 支持增量更新 `status` 与 `content` 数组；`agent_thought_chunk` 承载推理过程文本，`plan` 承载任务清单。
- **grok-build / pi / deepseek-harness**：[unverified]（当前工作区未 materialize `refs/`，以本仓已落地的 `internal/wfcore/events.go`、`internal/wfshell/tools.go` 与 `issues/0820-tui-state-reducer.md` 契约为直接依据）。

小结：核心引擎和 TUI reducer（`EntryThinking`、`EntryToolCall`、`EntryCompaction`、`EntryPlan`、`EntryError`）都已就绪，真正的断层在 server 的 live 投影与 durable 重放投影。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Live 投影补全（`server/app/types.go`）**：
   - `thinking_delta` → `{"sessionUpdate": "agent_thought_chunk", "content": {"type": "text", "text": ...}}`
   - `tool_progressed`（含 `kind == "output_chunk"` / `payload.text`）→ `{"sessionUpdate": "tool_call_update", "toolCallId": id, "content": [{"type": "content", "content": {"type": "text", "text": chunk}}], "_meta": {"com.wonderful/append": true}}`
   - `tool_started` → 透传 `toolCallId`、`title`、`kind`（经 `MapACPToolKind`）、`status: "in_progress"`，有 `rawInput` 时一并透传。
   - `tool_finished` → 透传 `status: "completed"|"failed"`，携带可选输出摘要。
   - `compaction_applied` → `{"sessionUpdate": "compaction", "summary": ...}`（带 `_meta["com.wonderful/type"] = "compaction"`）
   - `error`（`ErrorEvent`）→ `{"sessionUpdate": "error", "code": code, "message": msg}`
2. **Replay 保真补全（`server/app/session_registry.go:buildReplayUpdates`）**：
   - `message.ItemAssistant`：同时重放 `Thinking`（`agent_thought_chunk`）与 `Text`（`agent_message_chunk`）。
   - `message.ItemToolCall`：重放 `toolCallId`、`title`、`rawInput` 与 `status`。
   - `message.ItemToolResult`：重放 `tool_call_update`，含 `status`（`failed` 若 `IsError` 否则 `completed`）与截断保护后的输出 `content`（单条重放文本上限 32 KiB，避免爆内存）。
3. **Reducer 增量追加与错误/压缩归约（`tui/reducer/reducer.go`）**：
   - `tool_call_update` 若携带 `_meta["com.wonderful/append"] == true`（或 `append: true`），向既有 `Entry.RawOutput` **追加**流式输出（带每卡片 256 KiB 内存上限），而非覆盖前序 chunk。
   - 归约 `sessionUpdate == "compaction"` 为 `EntryCompaction`，`sessionUpdate == "error"` 为 `EntryError`。
   - 保持 `Reduce` 100% 纯函数与 replay-equals-live 不变量。

## 4. 接口与契约 (Interface & contracts)

```go
// server/app/types.go
// sessionUpdateFromEnvelope maps thinking_delta, tool_progressed,
// compaction_applied, error in addition to existing text/tool/image events.

// tui/reducer/reducer.go
// mergeToolCall supports appendOutput=true for streaming tool_call_update chunks
// with a bounded 256 KiB cap per tool card.
```

不变量：(1) 连续多个 `tool_progressed` chunk 按序无损拼接到同一 `toolCallId` 卡片中；(2) `session/load` 重放后的 `SessionModel` 保留思考块、工具入参与工具结果；(3) 单条重放结果或流式卡片永不超出内存上限。

## 5. 验证方法 (Verification)

- L1/L2 单测校验 live 投影表与 reducer 增量追加/压缩/错误归约；
- L3 集成测试用真实 `wf-server` + `wfdurable` 验证带 `Thinking`、`ItemToolCall`、`ItemToolResult` 的会话重放与实时 `ToolProgressed` 推送。

## 6. 测试方案 (Test plan)

- L1：`TestServerProjectsThinkingProgressCompactionAndError`、`TestReducerAppendsStreamingToolOutputAndHandlesErrorCompaction`
- L3：`TestReplayPreservesThinkingToolInputAndToolResult`、`TestLiveShellOutputStreamsToAttachedClient`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0834-1 | `thinking_delta`、`tool_progressed`、`compaction_applied`、`error` 均投影为对应 ACP `session/update` 而非空 `session_info_update` | `TestServerProjectsThinkingProgressCompactionAndError` | ⬜ |
| AC-0834-2 | 连续 `tool_progressed` 分片流式追加到同一 `EntryToolCall.RawOutput`（不覆盖前序分片，且遵守 256 KiB 上限） | `TestReducerAppendsStreamingToolOutputAndHandlesErrorCompaction` | ⬜ |
| AC-0834-3 | `session/load` 重放完整恢复 `Thinking`、`ItemToolCall.rawInput` 与 `ItemToolResult` 输出及成败状态 | `TestReplayPreservesThinkingToolInputAndToolResult` | ⬜ |
| AC-0834-4 | 真实 `wf-server` 运行输出分片的 shell 工具时，订阅客户端在 turn 结束前收到增量 `tool_call_update` | `TestLiveShellOutputStreamsToAttachedClient` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 仅结束时一次性展示 | wonderful（本 issue） |
|---|---|---|
| 长命令反馈 | 跑测试期间屏幕静默 | 毫秒级增量 stdout/stderr 流进工具卡片（有界防 OOM） |
| 重放等价性（D1） | 重连后丢失工具输出与 thinking | live 与 `session/load` 重放同样保留 thinking + 入参 + 出参 |

## 9. 溯源 (Sources & traceability)

- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— ACP `tool_call` / `tool_call_update` / `agent_thought_chunk`。
- `internal/wfshell/tools.go:105` — `wfcore.ReportToolProgress(ctx, "output_chunk", ...)`。
- `server/app/types.go:100` — 当前 `sessionUpdateFromEnvelope` 映射。
- `server/app/session_registry.go:372` — 当前 `buildReplayUpdates` 逻辑。
- [unverified] 未 materialize `refs/`，参考行为依据本仓既定规格 `issues/0820-tui-state-reducer.md`。

## 10. 风险与回滚 (Risks & rollback)

- 风险：高噪音 shell 输出撑爆单条卡片内存 → 在 `mergeToolCall` 实施 256 KiB 尾部保留窗口，重放单条截断 32 KiB。
- 回滚：增量 `append` 标记通过 `_meta` 可选承载，旧客户端忽略时自动回退为最后一次更新。
