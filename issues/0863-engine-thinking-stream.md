# 0863 — engine.thinking-stream: 推理增量实时投影到 headless 与 TUI

> M10 — Harness 与 TUI 继续优化（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0863 |
| 插件 id | `engine.thinking-stream` |
| 插件类型 (PluginKind) | TurnEngine live event |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0103, 0701, 0834 |
| blocks | 0864 |
| labels | `type:plugin`, `area:engine`, `priority:P0` |
| 复用 (reuse) | 复用 `wfcore.Delta.Reasoning`、`server` 已有 `thinking_delta`→`agent_thought_chunk` 投影；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-31 对 magpie 网关实测：`wf run --output-format stream-json` 只发出 `text_delta`，没有推理事件；TUI 在 215×59 读文件回合也看不到 thinking 卡片。`internal/wfengine/turn.go` 把 `d.Reasoning` 累加进最终 assistant 块，但流式循环只把 `d.Text` 交给 `agentSink`。`server` 与 TUI reducer 已经能处理 `thinking_delta` / `agent_thought_chunk`（0834），断层在引擎没有发出 live 事件。目标：每个非空 reasoning delta 立即成为 `wf.event.v1` 的 `thinking_delta`，headless stream-json、server ACP 与 TUI 都能看到。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：TUI 把 thinking 当作可折叠块，`Ctrl+E` 展开/折叠全部 thinking（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:65`）。
- **ACP v1**：`agent_thought_chunk` 是 Agent 推理的流式块（<https://agentclientprotocol.com/protocol/v1/prompt-turn>，检索 2026-12-31）。
- **pi / claude-code-analysis / deepseek-harness**：[unverified] 本轮未逐行核对它们的 reasoning 事件名；以本仓 `internal/wfprovider/provider.go:331` 已把 `ChunkReasoning` 映射为 `Delta.Reasoning` 为直接依据。

小结：参考产品把推理当作一等流式内容。我们已有 provider 映射和 server/TUI 消费端，缺的是引擎发射。

## 3. wonderful 的 SOTA 设计 (Design)

1. 在 `internal/wfcore` 增加 `ThinkingDelta{Gen, Text}`，`MarshalAgentEvent` 序列化为 `type=thinking_delta`。`events.go` 已 396 行，新类型放独立文件，避免超过 400 行软上限。
2. `Engine.request` 在 `d.Reasoning != ""` 时调用 `agentSink.OnAgent(..., ThinkingDelta)`，与 `TextDelta` 对称。
3. 不改 durable log：推理仍随 assistant 块提交；live 事件只服务前端。
4. server `PublishAgent` 已按 `type` 转发；`sessionUpdateFromEnvelope` 已把 `thinking_delta` 投影为 `agent_thought_chunk`。本 issue 不改投影契约，只补发射。
5. 相对参考更严：headless `stream-json` 与 ACP 共用同一 `wf.event.v1` 类型名，脚本和 TUI 看到同一条推理流。

## 4. 接口与契约 (Interface & contracts)

```go
type ThinkingDelta struct {
    Gen  message.Generation
    Text string
}
```

`wf.event.v1` 增量：

```json
{"schema":"wf.event.v1","type":"thinking_delta","generation":1,"text":"..."}
```

不变量：空 reasoning 不发事件；每个非空 delta 发一次；最终 assistant 块仍包含完整 reasoning 文本。

## 5. 验证方法 (Verification)

- 假 provider 先发 reasoning 再发 text：`MarshalAgentEvent` 得到 `thinking_delta`；引擎测试收集到 `ThinkingDelta`。
- headless stream-json 集成：事件序列含 `thinking_delta` 且 `run_result.text` 仍是可见回复。
- server 投影：`PublishAgent(ThinkingDelta)` 产出 `agent_thought_chunk`。

## 6. 测试方案 (Test plan)

- L1：`TestMarshalThinkingDelta`
- L3：`TestEngineEmitsThinkingDeltaBeforeText`
- L3：`TestHeadlessStreamJSONIncludesThinkingDelta`
- L3：`TestServerProjectsThinkingDeltaFromAgentEvent`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0863-1 | `ThinkingDelta` 序列化为 `wf.event.v1` / `thinking_delta` | `TestMarshalThinkingDelta` | ✅ |
| AC-0863-2 | 引擎在 text 之前把非空 reasoning 发给 `agentSink` | `TestEngineEmitsThinkingDeltaBeforeText` | ✅ |
| AC-0863-3 | `wf run --output-format stream-json` 含 `thinking_delta` | `TestHeadlessStreamJSONIncludesThinkingDelta` | ✅ |
| AC-0863-4 | server 把 `ThinkingDelta` 投影为 `agent_thought_chunk` | `TestServerProjectsThinkingDeltaFromAgentEvent` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

D8.1 要求 headless 三种格式共享版本化事件流。推理若只存在最终消息里，脚本和 TUI 都无法在回合进行中观察模型思考。本 issue 把已有 provider delta 接到同一事件总线，闭合 0834 的消费端。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:65` — thinking 块是一等 UI。
- <https://agentclientprotocol.com/protocol/v1/prompt-turn> — `agent_thought_chunk`（检索 2026-12-31）。
- `internal/wfengine/turn.go:418-423` — 当前只转发 text。
- `server/app/types.go:151-154` — 投影端已就绪。

## 10. 风险与回滚 (Risks & rollback)

新增事件类型对旧客户端是未知 `type`；headless 消费者应忽略未知事件。回滚：去掉 `ThinkingDelta` 发射即可，durable 消息不变。
