# 0702 — interop.acp-sdk: ACP 服务端 + JSON-RPC SDK

| 字段 | 值 |
|---|---|
| ID | 0702 |
| 插件 id | `interop.acp-sdk` |
| 插件类型 (PluginKind) | Interop (ACP server + SDK) |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | #0102, #0701 |
| blocks | — |
| labels | `area:interop`, `type:plugin`, `d8` |

## 1. 背景与目标

一旦 harness 能被"另一个程序"驱动，它就能当编辑器后端、CI runner 的子进程、或另一个 agent 的子代理。这类集成的行业事实标准是 **Agent Client Protocol（ACP）**（编辑器/客户端侧）与 **newline-delimited JSON-RPC SDK**（脚本侧）。当前参考各有一套互不兼容的实现：grok 用内部 `xai-acp-lib` 自建 ACP 通道，DeepSeek Harness 有独立的 `dsh-acp` 服务端与 `sdk` 协议栈，但没有一家把"同一个引擎同时以 ACP 与 SDK 暴露、且与 headless `wf.event.v1` 同源"做成一等能力。

`interop.acp-sdk` 目标：在同一个 `wf-engine` 之上暴露两个入口——(1) **ACP 服务端**，走 stdio JSON-RPC，可被编辑器或其它 agent 驱动；(2) **JSON-RPC SDK**，供脚本创建/列出/恢复/关闭会话、发送 prompt、取消、接收事件。两者都把内部 `AgentEvent` 映射为标准 `session/update`（或 SDK 的 `session.event`）通知，并把 `RunResult` 映射为 prompt 结果 / `session.query.completed`。

## 2. 参考实现剖析

- **deepseek-harness（ACP）**：`dsh-acp` 是"automation-only ACP server"，可 create/resume/close 会话、选 model/reasoning、挂 MCP、发 prompt、收语义 update、应答权限、取消（`refs/deepseek-harness/packages/acp/acp/README.md:12`）。方法与语义：`session/prompt` 逐 session 串行、结算在 root 及后代完成与有序 update 之后（`:71`）；`session/update` 承载"已提交的 assistant 消息/思考、通用 tool 生命周期、配置变更、context usage"，逐 session 序列化（`:73`）。它明确**只暴露标准语义 update**，把 raw provider delta、重试尝试、DSH 专有展示数据挡在线外（`:102`），且刻意不支持 `session/load`/fork/plan/terminal（`:175`）。这是很好的"最小标准面"参照。
- **deepseek-harness（SDK）**：SDK 协议是"每个 `\n` 一行、一条 JSON-RPC 2.0 消息"，有 `id+method`=请求 / `id`=响应 / `method`=通知的判别，未注册 handler 回 `-32601`、handler 失败回 `-32603`（`refs/deepseek-harness/packages/sdk/protocol/README.md:34`）。方法表含 `initialize`、`session/prompt`、`session/query`、`session/resume`、`session/wait`、`shutdown`（`:40`），服务端通知含 `session.event`（每条 session 事件）与 `session.query.completed`（携带 `finishReason`）（`:53`、`:57`）。
- **grok-build**：`xai-acp-lib` 是自建 ACP 传输库，模块含 `channel/gateway/message/line_reader/normalize/stdin_reader`（`refs/grok-build/crates/codegen/xai-acp-lib/src/lib.rs:1`）；`gateway` 用 `mpsc` + `oneshot` 把消息转发到连接（`refs/grok-build/crates/codegen/xai-acp-lib/src/gateway.rs:1`）；`AcpClientMessage` 的一批方法（`RequestPermission`/`ReadTextFile`/`WriteTextFile`/`SessionNotification`/终端等）实现 `AcpMethod`（`refs/grok-build/crates/codegen/xai-acp-lib/src/message.rs:199`）。pager（TUI）本身就是 ACP 客户端：spawn agent、initialize、认证、拿到通信通道（`refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:1`），并用 `x.ai/session/update` 这类扩展方法承载会话级更新（`:20`）。
- **pi**：其 RPC（#0701 已述）是另一种 JSON-lines 协议，但非 ACP；可作为"SDK 侧要简单、要串行化 per-session"的横向对照（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:4`）。

小结：dsh 展示了"标准 ACP 最小面 + 独立 SDK 协议"的清晰分层；grok 展示了 ACP 通道工程化的细节（gateway/channel、扩展 session update）。wonderful 借鉴两者，但要求 ACP 与 SDK **共用同一 `AgentEvent`→`session/update` 映射**，从根上避免两套事件语义漂移。

## 3. wonderful 的 SOTA 设计

- 单一映射层：`wf-interop` 提供 `AgentEvent -> SessionUpdate` 与 `RunResult -> PromptOutcome` 的纯函数映射，ACP 服务端与 SDK 服务端都调用它；头less `wf.event.v1`（#0701）与 `session/update` 共享同一事件源，杜绝"headless 与 ACP 看到不同真相"。
- ACP 服务端实现标准 v1 子集：`initialize` / `session/new` / `session/prompt` / `session/cancel` / `session/close` / `session/update`（通知）/ `session/request_permission`。显式声明**不支持**的扩展（fork/plan/terminal）返回方法级错误而非静默。
- SDK 服务端：JSON-RPC 2.0，每行一条；请求/响应/通知三态判别，未注册方法 `-32601`、内部错误 `-32603`（对齐 dsh 的错误码约定）。
- 并发：每 session 一个串行队列（一次一个 in-flight prompt），不同 session 并行；取消通过 `context.Context`（#0104）级联。
- 相对参考更强：dsh 的 ACP 与 SDK 是两套独立协议栈、语义靠人力对齐；wonderful 用一个映射层 + 同源事件，结构上保证一致。错误码统一 `WF8xxx`（interop）。

## 4. 接口与契约

```go
// package acp (wf-interop/acp)
type AcpServer interface {
	Serve(ctx context.Context, stdin io.Reader, stdout io.Writer) error
}

func MapEvent(ev *AgentEvent) (*SessionUpdate, bool)
func MapResult(r *RunResult) PromptOutcome // { stop_reason, usage }

// ACP 方法（stdin/stdout，JSON-RPC 2.0，每行一条）
// request:  {"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{...}}
// response: {"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}
// notify:   {"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"..","update":{...}}}
```

```toml
[plugins.interop.acp-sdk]
transport = "stdio"        # stdio | (future) tcp
max_inflight_per_session = 1
```

不变量：一次 `session/prompt` 的 `session/update` 通知严格按事件发生顺序发出，且在 prompt 响应之前；未知 ACP 方法返回 `-32601`；取消后迟到的 update 被丢弃。

## 5. 验证方法

用 `wf-testkit` 起 SDK/ACP 服务端，作为客户端逐行收发 JSON-RPC：断言握手（`initialize` 返回 capabilities）、`session/new`→`session/prompt`→一串 `session/update`→终态响应；`session/cancel` 后不再有该 turn 的 update；未知方法返回 `-32601`。映射层用 golden：固定 `AgentEvent` 序列 → 期望 `session/update` JSON，逐字节比对。

## 6. 测试方案

- L1 单测：`map_event_covers_all_variants`、`map_result_stop_reasons`、`jsonrpc_frame_classify`（request/response/notification）、`unknown_method_returns_32601`。
- L2 一致性：`acp_server_conformance`（initialize/new/prompt/cancel/close 契约）。
- L3 集成：`acp_prompt_streams_updates`、`sdk_client_prompt_streams_events`、`cancel_drops_late_updates`。
- L4 e2e：`acp_stdio_handshake_and_prompt`（真实二进制 + 行缓冲）、`session_resume_restores_log`。
- L5 golden：`acp_session_update_mapping_golden`（`testdata/acp/*.json`）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0702-1 | `initialize` 返回 ACP v1 capabilities 且列出支持的 `session/*` 方法 | `TestInitializeCapabilities` | ✅ |
| AC-0702-2 | `session/new`→`session/prompt` 期间顺序发出 `session/update`，且都在 prompt 响应之前 | `TestPromptStreamsOrderedUpdates` | ✅ |
| AC-0702-3 | `session/cancel` 之后该 turn 不再产生任何 `session/update`（迟到 delta 被丢弃） | `TestCancelDropsLateUpdates` | ✅ |
| AC-0702-4 | 未注册方法返回 JSON-RPC `-32601`，handler 失败返回 `-32603` | `TestJSONRPCErrorCodes` | ✅ |
| AC-0702-5 | `AgentEvent`→`session/update` 映射与 golden 逐字节一致 | `TestUpdateMappingGolden` | ✅ |
| AC-0702-6 | 同一会话两次 prompt 串行（第二次在第一次结算后才开始） | `TestSessionPromptsSerialize` | ✅ |
| AC-0702-7 | SDK 面的 `op/list`/`op/call` 与 `wf op` 共用 `wfcontrol.Dispatch` | `TestSDKControlSharesDispatch` | ✅ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D8.4（ACP server + JSON-RPC SDK，parity 于 dsh/grok）。dsh 需要维护两套协议栈（ACP 与 SDK）并靠文档保证语义一致；grok 的 ACP 库服务其单一 TUI 客户端。wonderful 以**一个同源事件映射层**同时供给 ACP 与 SDK，结构性地消除 drift，并把 "不支持的方法显式报错" 作为契约（dsh 也是显式省略，方向一致）。这使编辑器、脚本、子代理三种消费方看到**完全相同**的会话真相。

## 9. 溯源

- `refs/deepseek-harness/packages/acp/acp/README.md:12` — dsh-acp automation-only 服务端定位。
- `refs/deepseek-harness/packages/acp/acp/README.md:71` — `session/prompt` 串行与结算语义。
- `refs/deepseek-harness/packages/acp/acp/README.md:73` — `session/update` 承载的语义更新集合。
- `refs/deepseek-harness/packages/acp/acp/README.md:102` — 只暴露标准语义 update。
- `refs/deepseek-harness/packages/acp/acp/README.md:175` — 不支持的表面（load/fork/plan/terminal）。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:34` — 每行一条 JSON-RPC 2.0 的分帧与错误码。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:53` — `session.event` 通知。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:57` — `session.query.completed` 携带 `finishReason`。
- `refs/grok-build/crates/codegen/xai-acp-lib/src/lib.rs:1` — ACP 传输库模块划分。
- `refs/grok-build/crates/codegen/xai-acp-lib/src/gateway.rs:1` — gateway/channel 转发。
- `refs/grok-build/crates/codegen/xai-acp-lib/src/message.rs:199` — `AcpClientMessage` 方法集。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20` — `x.ai/session/update` 扩展会话更新。

## 10. 风险与回滚

- 风险：ACP 规范演进（v1→v2）导致方法语义变化。缓解：仅在 `initialize` 中声明支持的版本与方法，客户端按声明协商；未声明的方法一律 `-32601`。
- 风险：stdio 被日志污染破坏帧解析。缓解：stdout 只承载协议流量，日志走 stderr（与 dsh 的约束一致）。
- 回滚：`disable=["interop.acp-sdk"]` 关闭 ACP/SDK 服务端；引擎、headless（#0701）不受影响。后续项：`session/load`、fork、terminal 扩展待 #0503（rewind）与 #0303（shell）落地后再评估。

## 11. 实现差异与遗留

1. **SDK 与 ACP 的关系**：两者共享 `MapEvent` / `MapStopReason` 映射与 `sessionState` 串行状态；SDK 面额外提供 `op/list`、`op/call`，直接调 `wfcontrol.Dispatch`（0004）。SDK 的 `session/*` 方法通过内联调用 ACP handler 实现，因此在 SDK 面内 `session/prompt` 是连接级串行的（ACP 面内是按 session 串行、跨 session 并行）。
2. **prompter 是注入 seam**：`Server` 接收 `Prompter` 函数（与 0701 的 `HeadlessRun` 注入点同构）。AC-1..6 在真流（pipe/stdin/stdout）上测试，但未把 `wf acp` CLI 子命令接到真实 engine——登记为 `BF-0702-WFRUN`。
3. **取消语义**：`session/cancel` 采用 generation gate + context 取消双保险；即使 prompter 在取消后仍推一个迟到 delta，写锁内会再次检查 generation 并丢弃，保证"取消后无 update"（`TestCancelDropsLateUpdates` 里 prompter 故意在 cancel 后再发 `LATE`）。
4. **工具事件的 title**：`wfcore.ToolStarted` 目前只带 `ID`（不带工具名），所以 `tool_call` 的 `title` 暂用 call id。补 `Name` 字段后可改进展示。
