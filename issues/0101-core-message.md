# 0101 — core.message: 消息模型与不变量

| 字段 | 值 |
|---|---|
| ID | 0101 |
| 插件 id | `core.message` |
| 插件类型 (PluginKind) | 内核内建类型（wf-core，非可切换能力插件） |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0001 |
| blocks | #0102, #0103, #0104, #0105 |
| labels | `area:core`, `type:plugin`, `D1.2` |

## 1. 背景与目标

消息模型是 harness 的事实标准：引擎、Provider、会话日志、压缩器、前端都读写同一批结构。若 `ToolCall` 与 `ToolResult` 的配对只靠约定，会出现三种可观察故障：(1) 模型收到孤立的 `tool_call` 而没有对应结果，下一次请求被 Provider 拒绝；(2) 工具抛错、被 hook 拦截、因输出截断而放弃时，调用方忘了产出结果，会话日志里留下永久空洞；(3) 压缩后 `system` 前缀字节变化，导致 Provider prompt cache 全量失效，成本与延迟同时上升。

目标：在 `wf-core` 中定义一组 Go 代数数据类型，使"每个 `ToolCall(id)` 恰有一个 `ToolResult(id)`"在**校验后的投影上不可违背**；错误工具也必须产生 `ToolResult`（无 orphan）；`system` 前缀字节稳定；流式 delta 携带 generation；并提供一个 `projection` 校验函数供日志重放与 Provider 请求构造共用。这是 D1.2 的落点（`docs/006-sota-scorecard.md:19`）。

**统一消息接口（2026-12-20 用户澄清）**：本包是所有下游唯一认识的 **canonical 消息格式**——`Message` / `Conversation`。上游无论来自 OpenAI-compatible 还是 Anthropic Messages 等 wire 格式，都只在 `Codec` 适配器里 decode 成 canonical；任何下游模块（0102 引擎、0103 Provider、0104 事件、0105 会话、0202 压缩）只读写 canonical 类型，不得泄漏 provider-native 结构。
**只做解析与传递**：本 issue 不实现丢弃、过滤、改序、压缩或总结；这些属于 0202 及以后的事。`Project` 对给定 log 逐项照传，绝不 drop；遇到不合法输入返回错误。

**当前 wire 格式矩阵（全量，2026-12-20，`message.AllWireFormats()`）**：`openai-completions`、`openai-responses`、`azure-openai-responses`、`openai-codex-responses`、`anthropic-messages`、`bedrock-converse-stream`、`google-generative-ai`、`google-vertex`、`google-interactions`、`mistral-conversations`、`pi-messages`、`ollama-chat`、`cohere-v2`（前 11 项来自 `refs/pi/packages/ai/src/types.ts:68`–`:78` 的 `KnownApi`；Ollama/Cohere 是 pi 之外的既有 wire）。**一个不能少**；`AllWireFormats()` 返回此清单，每个 family 必须有 Codec 承载。

| wire family | 代表提供方 | canonical 必须承载的差异 |
|---|---|---|
| `openai-completions` | OpenAI Chat Completions + OpenAI-compatible（DeepSeek、Groq、Together、Fireworks、xAI、OpenRouter、vLLM…） | role=system/developer/user/assistant/tool；`assistant.tool_calls[].function.arguments` 是 JSON **字符串**；`tool_call_id` |
| `openai-responses` | OpenAI Responses | input items: message / function_call(`call_id`) / function_call_output / reasoning(`encrypted_content`)；content: input_text/input_image/output_text/refusal |
| `azure-openai-responses` | Azure OpenAI Responses | 同 responses 形状的 Azure 变体 |
| `openai-codex-responses` | OpenAI Codex Responses | 同 responses 的 Codex 变体 |
| `anthropic-messages` | Anthropic Messages | 顶层 `system`；blocks: text/image/tool_use(id,name,input 对象)/tool_result(tool_use_id,content,is_error)/thinking(signature)/redacted_thinking |
| `bedrock-converse-stream` | Amazon Bedrock Converse | blocks: text/image/document/toolUse(toolUseId)/toolResult/reasoningContent；system 列表 |
| `google-generative-ai` | Google Gemini | `contents` role=user/model；parts text/inlineData/fileData/functionCall（**无 id→必须合成 id**）/functionResponse/thought；`systemInstruction` |
| `google-vertex` | Google Vertex AI | 同 Gemini 形状 |
| `google-interactions` | Google Interactions API | stateful steps/part 形状（新） |
| `mistral-conversations` | Mistral Conversations | 自有 conversations 形状 |
| `pi-messages` | pi 内部 transcript | 非 provider wire（对照用） |
| `ollama-chat` | Ollama `/api/chat` | role/content/tool_calls 形状 |
| `cohere-v2` | Cohere Chat v2 | role/content/tool_calls/tool_call_id |

统一模型必须无损承载：text/image/file/audio/refusal/reasoning，任何 family 特有字段进 `ProviderOptions`，未知块走 **`ItemUnknown{Provider,Kind,Raw}` 原样透传（不丢）**。
**实现不造轮子**：wire 适配见 `docs/adr/0004-message-normalization-library.md` — 用 `github.com/zendev-sh/goai` v0.11.0（MIT，25+ providers，`provider.Message/Part`）做 substrate；`message/goai_bridge.go` 只做字段级映射，per-vendor SDK 为 fallback；禁止手写 wire。

## 2. 参考实现剖析

- **pi**：`refs/pi/packages/ai/src/types.ts:470` 定义 `ToolCall`，其 `id: string` 在 `:472`，参数非法时设置 `argumentsError`（`:482`）并把 `arguments` 置为 `{}`。消息联合 `Message = SystemMessage | UserMessage | AssistantMessage | ToolResultMessage` 在 `:691`；`ToolResultMessage` 用 `toolCallId` 关联（`:675`）并带 `isError: boolean`（`:683`）。`SystemMessage` 在 `:593`，其注记说明 system 消息可分批出现、重放所有 system 消息得到当前 prompt 与工具集（`:585`–`:592`）。`AssistantMessage.stopReason` 在 `:631`，取值集合含 `length`/`toolUse`/`error`/`aborted`（`:521`）。关键的容错实践：输出被 token 上限截断时，`failToolCallsFromTruncatedMessage()` 对每个调用都生成错误结果（`refs/pi/packages/agent/src/agent-loop.ts:480`–`:513`），`createToolResultMessage()` 把 `content` 为 null 的第三方工具结果归一化为 `[]`，避免脏值进入会话与 Provider 载荷（`:933`–`:945`）。并行执行时结果按 assistant 源序发出而非完成序（`refs/pi/packages/agent/src/types.ts:43`–`:46`）。

- **grok-build**：`Agent` 是编译期构造、基本不可变的定义体（`refs/grok-build/crates/codegen/xai-grok-agent/src/agent.rs:14`），其系统提示缓存于构造时（`agent.rs:23`），通过 `finalize_prompt()` 重渲染（`:187`）。这给出"前缀字节稳定"的工程前提：提示只由受控的 `PromptContext::render()` 生成，而不是散落拼接。

- **claude-code-analysis**：从 `tool_use` 到 `tool_result` 的链路被拆成多层 pipeline（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:31`–`:59`）；schema 校验失败不退出系统，而是把异常交回 LLM 纠正重试（`:289`–`:292`）；工具异常由 `generateErrorResult(error, toolUse.id)` 统一包装（`:330`），下一轮请求拿到标准化 `tool_result`（`:346`）。这是"错误必须产出结果"的行为证据（Claude Code 闭源，属第三方反编译分析）。

- **deepseek-harness**：`Session` 是 append-only 的 `SessionEvent` 日志，LLM 历史由 `deriveMessages()` 派生而非单独存储（`refs/deepseek-harness/docs/subsystems/core.md:409`–`:410`）。`ToolCallId` 是 branded ID，用于关联调用与结果（`:472`）。`tool/call` 事件明确 `callId` 与 `tool/result` 配对（`refs/deepseek-harness/docs/subsystems/session.md:104`–`:106`），`tool/result` 带 `isError` 且错误身份字段仅允许在 `isError: true` 时出现（`:120`–`:126`）。`deriveMessages()` 是缓存的纯投影：尾部增长 O(新节点)，内容替换触发重建（`:653`–`:668`）。格式版本由单一常量 `SESSION_FORMAT_VERSION` 决定（`refs/deepseek-harness/docs/session-format-status.md:20`）。

小结：pi 的类型最贴近 Provider 载荷但把不变量交给约定；dsh 用日志派生投影，方向正确却允许插件声明合并扩展事件类型（`core.md:430`–`:441`），不变量无法类型化；Claude Code 的行为证明错误结果必须规范化。wonderful 采用 dsh 的"日志派生"方向，但把配对约束收进 Go 类型与投影校验。

## 3. wonderful 的 SOTA 设计

在 `wf-core/message` package 定义 sum type，校验后投影只暴露安全视图：

```go
// sketch: package message (wf-core)
type Conversation struct {
    System SystemPrompt            // frozen bytes, cache key 的一部分
    Turns  []Turn
}

// Item is a closed sum type.
type Item interface{ item() }
type ItemUser struct {
    ID      MessageId
    Content []Content
    Gen     Generation
}
type ItemAssistant struct {
    ID      MessageId
    Content []AssistantBlock
    Stop    StopReason
    Gen     Generation
}
type ItemToolCall struct {
    ID        ToolCallId
    Name      string
    Arguments JsonValue
    Gen       Generation
}
type ItemToolResult struct {
    ID      ToolCallId
    Content []Content
    IsError bool
    Gen     Generation
}
type ItemSummary struct {
    FirstKept int
    Text      string
}

type Generation uint64 // 单调，per session
```

- **配对不可违背**：`Turn` 只能由 `TurnBuilder.Finish()` 构造；builder 持有 `map[ToolCallId]struct{}`，只有收到同 id 的 `ToolResult` 才从集合移除。`Finish()` 在集合非空时返回 `WF4001` 而非产出 `Turn`。错误、hook 拦截、中断、参数解析失败都走同一个 `ToolResult{IsError: true}` 构造路径（对齐 pi 的 `createErrorToolResult` 与 Claude 的 `generateErrorResult`）。
- **前缀稳定**：`SystemPrompt` 保存冻结的 `[]byte`，一旦构造不可变；比较用字节相等而非语义相等。本 issue **不做压缩，也不做丢弃**——后续 0202 若在其后插 `Summary`，不得改写 system bytes。
- **generation 归属**：每条流式 delta 带 `Generation`；message 层只记录并原样传递 generation，**不做丢弃**（丢弃陈旧 delta 是 0104/消费者以后的事）。
- **统一封装**：canonical `Message` 是唯一接口；provider-specific wire 只能在 `Codec`（`Name/Decode/Encode`）里出现，下游禁止直接处理 wire 结构。
- **投影校验**：`Project(log) (Projection, error)`（违反返回 `WF4001`）同时被会话重放（0105）与 Provider 请求构造（0103）调用，保证"真正发出的消息"与"重放得到的消息"走同一函数。
- **相对参考更强**：pi 的配对靠 loop 约定，dsh 的投影靠运行时 fold 且可扩展；wonderful 把配对、前缀、generation 变成构造期/类型期约束，违反者无法生成合法 `Conversation`。

错误码（message 专属 `WF4xxx`，避免与 0001 的 kernel `WF1xxx` 撞号）：`WF4001` 未配对工具调用、`WF4002` 重复 tool result id、`WF4003` system 前缀字节漂移、`WF4004` 陈旧 generation delta。

## 4. 接口与契约

```go
// sketch: package message (wf-core)
type Projection interface {
    Messages() []Message
}

func Project(log []SessionEvent) (Projection, error) // MessageError
func ValidateTurn(turn *Turn) error                  // MessageError
func IsPaired(turn *Turn) bool

// Codec is the ONE wire boundary: everything above speaks canonical Message.
// Provider-native shapes (OpenAI-compatible, Anthropic Messages, ...) stay inside.
type Codec interface {
    Name() string                                  // "openai-compatible" | "anthropic-messages" | ...
    Decode(raw []byte) ([]Message, error)          // wire -> canonical
    Encode(msgs []Message) ([]byte, error)         // canonical -> wire
}
```

不变量（由构造与 fuzz 双重保证）：
1. 对任意 `ToolCall{id}`，同 turn 内恰有一个 `ToolResult{id}`；`IsError` 不影响配对。
2. `ToolResult` 无对应 `ToolCall` 时 `Project` 返回 `WF4002` 错误；**不丢弃**、不静默保留（模型层只解析与传递）。
3. `SystemPrompt` 构造后 `System.Bytes()` 永远逐字节不变（拷贝进出）；后续压缩不得改写。
4. `generation` 在 session 内严格递增；delta 的 generation 必须等于当前 turn 的 generation（message 层只校验，不丢弃）。

配置：本 issue 无独立配置节；通过 `core.message` 的固定 ABI 暴露给其他插件。

## 5. 验证方法

用 L1 单测覆盖 builder 状态机与 `Project()` 的四个不变量；用 L7 fuzz 随机生成工具调用/结果序列（含乱序、重复、错误、缺失），断言投影中无 orphan、无重复；用 L5 golden 固定一组历史字节。核心断言："对任意生成的调用序列，`IsPaired(Project(log))` 为真或返回 `WF4001`"。另测 `Codec` 的 canonical 出入口（`AllWireFormats()` 全部 family 只 decode 成同一 canonical），以及 **Project 不丢项**：输入多少项输出多少项。**L4 live**：用真实 `qiniu/conatus-free`（env-gated，仅此模型）跑一次 `GenerateText` 与一次 `StreamText`，用 goai `OnRequest` 捕获 Provider 实际收到的消息，断言其非 system 部分与 `Project()` 逐字段一致。

## 6. 测试方案

- **L1** `message::tests::tool_call_without_result_is_rejected`、`message::tests::errored_tool_still_produces_result`、`message::tests::duplicate_result_id_is_wf4002`、`message::tests::system_prefix_bytes_stable_across_summary`。
- **L2** `message::conformance::project_is_pure`（同日志两次投影字节相等）。
- **L3** `integration::provider_sees_only_paired_calls`（fake provider 记录请求，断言无孤立 tool_call）。
- **L4 live** `live::provider_sees_only_paired_calls`（真实 `qiniu/conatus-free`，env-gated；OnRequest 捕获 == Project；只使用该模型）。
- **L5** `golden::message_projection_v1`（`testdata/message/projection-v1.json`）。
- **L6** `fault::truncated_arguments_yield_error_result`（截断时仍产出 `ToolResult`）。
- **L7** `proptest::no_orphan_tool_calls_over_random_histories`、`fuzz::validate_turn_no_orphan`、`proptest::parallel_results_reordered_to_call_order`。
- **L8** 不单独跑；由 `wf-core` 基准覆盖投影开销。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0101-01 | 任意缺失 `ToolResult` 的 turn 在 `Finish()` 返回 `WF4001`，不能构造 | `message::tests::tool_call_without_result_is_rejected` | ✅ |
| AC-0101-02 | 错误/截断/hook 拦截的工具均产出 `IsError=true` 的 `ToolResult`，零 orphan | `fault::truncated_arguments_yield_error_result` | ✅ |
| AC-0101-03 | `SystemPrompt` 构造后 `System.Bytes()` 逐字节稳定（外部改原 slice 不影响） | `message::tests::system_prefix_bytes_stable_across_summary` | ✅ |
| AC-0101-04 | 随机历史 10k 例无 orphan、无重复 result id；fuzz 输入不产生非法 paired turn | `proptest::no_orphan_tool_calls_over_random_histories`、`fuzz::validate_turn_no_orphan` | ✅ |
| AC-0101-05 | 同日志两次 `Project()` 输出字节相等，且等于 Provider 实际收到的消息（fake + live qiniu/conatus-free） | `message::conformance::project_is_pure`、`integration::provider_sees_only_paired_calls`、`live::provider_sees_only_paired_calls` | ✅ |
| AC-0101-06 | 下游只接受 canonical `message.Message`；`AllWireFormats()` 全部 13 个 family 都有 Codec 承载、decode 成同一 canonical，无 provider-native 类型泄漏；`Project` 不丢项（输入项数 == 输出项数） | `message::tests::codec_canonical_roundtrip`、`message::tests::all_wire_formats_cover_major_families`、`message::tests::project_never_drops_items` | ✅ |

## 8. 为什么这是 SOTA

对应 D1.2（无 orphan tool call，目标 0 违规，`docs/006-sota-scorecard.md:19`）。参考实现中，pi 依赖 loop 约定（`agent-loop.ts:480`–`:513` 是补丁式防护），dsh 的 `SessionEventMap` 可声明合并扩展（`core.md:430`–`:441`），Claude Code 为闭源行为观察。wonderful 把不变量下沉到构造器与类型，违反即编译/构造失败，并用 fuzz 把"0 违规"变成可复现的机械证据。这是**结构性更强**，而不是"更小心"。

## 9. 溯源

- `refs/pi/packages/ai/src/types.ts:470`, `:472`, `:482`, `:521`, `:593`, `:611`, `:617`, `:631`, `:672`, `:675`, `:683`, `:691` — 消息类型与配对字段。
- `refs/pi/packages/agent/src/agent-loop.ts:480`, `:502`, `:508`, `:933`, `:939` — 错误结果兜底与 null 归一化。
- `refs/pi/packages/agent/src/types.ts:43`, `:58`, `:139` — 并行结果按源序发出。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/agent.rs:14`, `:23`, `:187` — 系统提示缓存与稳定前提。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:57`, `:289`, `:330`, `:346` — 错误结果包装与回流（闭源第三方分析）。
- `refs/deepseek-harness/docs/subsystems/core.md:409`, `:410`, `:472`, `:430` — 日志派生与 branded ID。
- `refs/deepseek-harness/docs/subsystems/session.md:104`, `:120`, `:653` — `tool/call`/`tool/result` 契约与投影缓存。
- `refs/deepseek-harness/docs/session-format-status.md:20` — 单一格式版本权威。

## 10. 风险与回滚

风险：`TurnBuilder` 过严可能拒绝合法的历史（例如 fork 截断处故意缺失结果）；缓解方案是 `Project()` 对历史日志生产合成错误结果（对齐 pi durable 的 `Synthesize an error result for every call without one`，`refs/pi/packages/durable/docs/spec.md:325`），但合成事件必须标记 `synthetic` 且不改写原日志。回滚：本 issue 是内核类型，不能通过 enable/disable 关闭；回滚需回退 ABI 并让 0102–0105 同步适配。后续项：把 generation 字段与 0104 的 `AgentEvent` 对齐；把 summary 的插入位置与 0202 压缩器统一。
