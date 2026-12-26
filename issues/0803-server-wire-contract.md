# 0803 — server.wire: C/S 线协议契约与长度前缀帧

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0803 |
| 插件 id | `server.wire` |
| 插件类型 (PluginKind) | Protocol (C/S wire contract) |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | — |
| blocks | 0804, 0811, 0819 |
| labels | `type:meta`, `area:server`, `priority:P0` |
| 复用 (reuse) | JSON-RPC 2.0（官方规范）+ ACP v1（官方规范）+ 已有 `internal/wfacp` 类型与 `santhosh-tekuri/jsonschema/v6`（已在 go.mod）；不自写 JSON 解析 |

## 1. 背景与目标

C/S server、TUI 以及未来的 GUI 之间需要一份精确、可机械校验的线协议契约。没有统一契约时，
各端容易各自拼 JSON 字段、自定义扩展名撞上协议未来方法、通知误回响应、错误码在 client 侧无法还原。
本 issue 交付 `wf.server.v1` 的规范文档与 JSON Schema 2020-12 文件集（放在 `specs/server/`），
作为后续所有 server 与 client issue 的唯一协议真源。

## 2. 参考实现剖析

- **grok-build**：pager 是 ACP 客户端，但其自定义扩展方法用 `x.ai/session_notification`、`x.ai/session/update`
  （`refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20`），roster 用 `x.ai/sessions/list` 与 `x.ai/sessions/changed`
  （`refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:96`），这些非 `_` 前缀方法偏离了 ACP 官方扩展规则。
  leader IPC 采用 4 字节大端长度头 + JSON，单消息上限 64 MiB（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:10`），
  `FrameReader` 用跨调用缓冲实现 cancel-safe 读取（同文件 `:46`）。
- **pi**：RPC 命令是显式 tagged union（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:20`），
  JSONL 传输按行编码（`refs/pi/packages/coding-agent/src/modes/rpc/jsonl.ts:1`），pi 用自定义联合类型而非标准 ACP。
- **claude-code-analysis**：分析表明无 UI 的执行内核可被独立消费（`refs/claude-code-analysis/analysis/01-architecture-overview.md:239`），
  但其主 REPL 与 React/Ink 耦合（同文件 `:108`）。
- **deepseek-harness**：ACP 自动化面明确把展示卡留给客户端（`refs/deepseek-harness/packages/acp/acp/README.md:175`），
  `session/prompt` 不做 slash 命令路由（`refs/deepseek-harness/packages/sdk/protocol/README.md:67`）。

小结：协议骨架应复用 ACP v1 标准方法以兼容第三方客户端，扩展严格遵守官方 `_` 前缀与 `_meta` 规则
（<https://agentclientprotocol.com/protocol/v1/extensibility>，检索 2026-12-27）；分帧采用 Grok leader 验证过的长度前缀帧而非裸行分隔。

## 3. wonderful 的 SOTA 设计

1. **三层方法面**
   - 标准 ACP 方法/通知：`initialize`、`session/new`、`session/load`、`session/resume`、`session/list`、`session/close`、
     `session/delete`、`session/set_title`、`session/set_mode`、`session/set_config_option`、`session/prompt`、`session/cancel`（通知）、
     `session/update`（通知）、`session/request_permission`（server→client 反向请求）。
   - `_com.wonderful/` 扩展方法与通知：
     `_com.wonderful/roster/list`、`_com.wonderful/roster/subscribe`、`_com.wonderful/roster/changed`（通知）、
     `_com.wonderful/session/steer`、`_com.wonderful/session/follow_up`、`_com.wonderful/session/since_seq`、
     `_com.wonderful/interaction/resolved`（通知）、`_com.wonderful/op/call`（桥接 `wf.control.v1`）、
     `_com.wonderful/rewind/list`、`_com.wonderful/rewind/to`、`_com.wonderful/rewind/undo`。
   - `wf.control.v1` 透传：`_com.wonderful/op/call` 的 `{op, args, sessionId?}` 走 `wfcontrol.Dispatch`。
2. **分帧与连接模型**：本机 Unix socket 用 `uint32` 大端长度头（最大 64 MiB）+ 一个完整 JSON 对象；读取器保留跨取消的未完成缓冲
   （参考 leader `protocol.rs:46`）。`--stdio` 模式兼容换行分隔 JSON（NDJSON，一行一帧，同样 64 MiB 上限）。
3. **字段与命名规则**：
   - 所有 ACP 类型自定义数据只在 `_meta["com.wonderful/..."]` 内；`_meta` 根级 `traceparent/tracestate/baggage` 保留给 W3C trace context。
   - JSON-RPC `id` 只用 String 或整数 Number（禁 `null`、禁小数）；Notification 无 `id` 且 server **绝不回复**。
   - 错误：`error.code` 为整数；业务码放 `error.data.code`（如 `WF8101`），消息简短不含密钥；未知 `_com.wonderful/` 请求回 `-32601`，未知扩展通知按规范忽略。
4. **Schema 资产**：`specs/server/` 发布 `frame.schema.json`、`methods.schema.json`、`roster-entry.schema.json`、`error-data.schema.json`；
   每个公开方法配最小合法 example 与 2 条非法 example；`specs/SPEC_LOCK.json` 同步锁版本（本轮已写入 ACP 各页 2026-12-27 条目）。

## 4. 接口与契约

```go
// 协议常量与帧接口（公开类型放公开包或 server/proto；tui 独立按 schema 定义同构 DTO）
const (
    WireSchema          = "wf.server.v1"
    ServerProtocolVer   = 1
    MaxFrameBytes uint32 = 64 * 1024 * 1024
)
const (
    CodeParseError     = -32700
    CodeInvalidRequest = -32600
    CodeMethodNotFound = -32601
    CodeInvalidParams  = -32602
    CodeInternalError  = -32603
    CodeServerBase     = -32000 // error.data.code 携带 WFxxxx
)
type FrameWriter interface { WriteFrame(ctx context.Context, v any) error }
type FrameReader interface { ReadFrame(ctx context.Context) (json.RawMessage, error) } // cancel-safe，半帧保留在缓冲
```

```json
{"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object",
 "required": ["jsonrpc", "method"], "properties": {"jsonrpc": {"const": "2.0"}}}
```

不变量：(1) 任何帧为对象且 `jsonrpc == "2.0"`；(2) 响应与请求 `id` 严格相等且同类型；
(3) 自定义方法名匹配 `^_com\.wonderful/[a-z_/]+$`；(4) schema 文件自身合法且能被 `jsonschema/v6` 编译。

## 5. 验证方法

1. 用 `santhosh-tekuri/jsonschema/v6` 编译 `specs/server/*.schema.json` 并断言零错误。
2. 正反 example 测试：每个公开方法的最小合法 example 校验通过；反例（缺 `sessionId`、ACP 类型根级塞自定义字段、方法名用 `x.` 前缀、`id: null`）必须被拒。
3. 长度帧流测试：把一条 10 MB 合法消息按随机 1 B–64 KB 切片喂入 Reader，断言还原字节一致；中途 cancel 后继续读，后续帧仍能正确读出。
4. 检查 `specs/SPEC_LOCK.json` 中 `acp-v1-*` 条目 `retrieved_at` 为 2026-12-27 且 URL 属于 `agentclientprotocol.com`。

## 6. 测试方案

- **L1 单测**：`TestWireFrameRoundTrip`、`TestWireFrameRejectsOversize`、`TestWireRejectsNullOrFloatID`、`TestWireNotificationNeverGetsResponse`。
- **L2 契约一致性**：`TestWireSchemasCompile`、`TestWireSchemaRejectsRootExtraField`、`TestWireExtensionNamesUseUnderscore`。
- **L6 故障注入**：`TestWireCancelSafePartialFrame`（200 种随机断点）、`TestSpecLockRecordsACPRetrievalDate`。
- **L5 golden**：`TestWireExamplesMatchGolden`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0803-1 | `specs/server/` 下全部 JSON Schema 可编译，所有正 example 通过、反 example 被拒 | `TestWireSchemasCompile`、`TestWireExamplesMatchGolden` | ⬜ |
| AC-0803-2 | 4 字节长度帧在任意字节切片与任意位置 cancel 下正确还原后续帧；超 64 MiB 拒绝且不预分配大缓冲 | `TestWireFrameRoundTrip`、`TestWireCancelSafePartialFrame`、`TestWireFrameRejectsOversize` | ⬜ |
| AC-0803-3 | Notification（无 `id`）不产生任何响应帧；`id:null` 与浮点 `id` 按非法请求拒绝 | `TestWireNotificationNeverGetsResponse`、`TestWireRejectsNullOrFloatID` | ⬜ |
| AC-0803-4 | 自定义方法/字段命名 100% 符合 `_com.wonderful/` 与 `_meta` 反向 DNS，ACP 类型根节点无自定义字段 | `TestWireExtensionNamesUseUnderscore`、`TestWireSchemaRejectsRootExtraField` | ⬜ |
| AC-0803-5 | `specs/SPEC_LOCK.json` 记录 ACP 各页官方 URL 与 2026-12-27 检索日期 | `TestSpecLockRecordsACPRetrievalDate` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader / pager | wonderful（本 issue） |
|---|---|---|
| 扩展命名 | `x.ai/...` 非 `_` 前缀，可能撞官方未来方法（`acp/mod.rs:20`） | 严格 `_com.wonderful/` 与 `_meta` 反向 DNS，官方规范明文合规 |
| 帧安全 | 长度帧 + 取消安全缓冲（`protocol.rs:46`） | 同等机制 + 随机断点 property 验证 |
| 可校验性 | 手写 serde 类型 | 公开 JSON Schema 2020-12 + 正反 examples，GUI 可直接按 schema 生成类型 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:10` — 4 字节帧头与 64 MiB 上限。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:46` — cancel-safe FrameReader。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20` — Grok `x.ai/session/update` 扩展前缀。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:96` — `x.ai/sessions/list` 命名。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:20` — pi RPC tagged union。
- `refs/pi/packages/coding-agent/src/modes/rpc/jsonl.ts:1` — pi JSONL 传输。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:67` — slash 不在 prompt 协议内路由。
- <https://agentclientprotocol.com/protocol/v1/extensibility>（2026-12-27）— `_` 前缀、反向 DNS `_meta`、能力广告、未知通知忽略。
- <https://www.jsonrpc.org/specification>（2026-12-27）— Request/Notification/Response/Error 结构与错误码区间。

## 10. 风险与回滚

- 风险：64 MiB 上限过大被恶意本机进程撑爆内存 → server 读头即判长度上限，超限直接断开（测试覆盖）。
- 风险：schema 与 Go struct 标签漂移 → 正反 example 测试同时跑在 schema 校验与 Go 结构体反序列化上。
- 回滚：本 issue 只新增 `specs/server/` 规范与纯契约测试，不改运行时行为。
