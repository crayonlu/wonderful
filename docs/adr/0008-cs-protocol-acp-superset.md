# ADR 0008 — C/S 线协议选型：JSON-RPC 2.0 + ACP v1 子集 + `_` 规范扩展

Status: accepted · 2026-12-27
关联: ADR 0007、issue 0803、issue 0811、`docs/010-spec-tracking.md`、`specs/SPEC_LOCK.json`。

## Context

C/S server 与 TUI/GUI 之间需要一条稳定、可扩展、支持流式事件和反向交互（审批/问答）的协议。候选：

- **A. 全新自造 `wf.rpc.v1` 协议**：自由度高，但放弃已有的 ACP 资产，且第三方 ACP 编辑器（如 Zed）无法直接接入。
- **B. 纯 ACP v1**：标准 `session/new`、`session/load`、`session/resume`、`session/list`、`session/prompt`、`session/cancel`、`session/update`、`session/request_permission` 已有官方规范，但缺少多客户端扇出、断线续传 `seq`、roster 状态、dashboard pin 排序等 daemon 能力。
- **C. ACP v1 子集 + 官方扩展机制（推荐）**。

关键事实（官方文档，检索日期 2026-12-27）：
- ACP 官方扩展规范要求自定义方法以 **`_` 前缀**（推荐反向 DNS `_com.example/<name>`），自定义数据只放 **`_meta`** 且 key 用反向 DNS（如 `com.wonderful/...`），自定义能力在 `initialize` 的 `agentCapabilities._meta` 广告（<https://agentclientprotocol.com/protocol/v1/extensibility>，2026-12-27）。
- Grok Build 的 pager 是 ACP 客户端，但扩展方法用的是 `x.ai/...`（例如 `x.ai/session_notification`、`x.ai/sessions/list`，见 `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/mod.rs:20`、`refs/grok-build/crates/codegen/xai-grok-shell/src/agent/roster.rs:96`），**偏离了官方 `_` 前缀规则**，未来可能和 ACP 新加标准方法冲突。
- ACP 官方 subagent 协议规定子代理的 prompt/load/close **不允许**客户端调用（只许 `session/cancel`），权限选项 `kind` 为 `allow_once/allow_always/reject_once/reject_always` 且取消回合必须回 `outcome: "cancelled"`（<https://agentclientprotocol.com/protocol/v1/subagents>、<https://agentclientprotocol.com/protocol/v1/tool-calls>，2026-12-27）。
- JSON-RPC 2.0 规定 Notification 不得回复、Error `code` 必须是整数、`-32700/-32600/-32601/-32602/-32603` 与 `-32000` 至 `-32099` 区间语义（<https://www.jsonrpc.org/specification>，2026-12-27）。

## Decision

1. **线协议为方案 C**，内部版本名 `wf.server.v1`：
   - **标准方法/通知**：直接采用 ACP v1 语义（`initialize` 广告 `loadSession`、`sessionCapabilities.list/resume/close/delete`、`_meta` 自定义能力；`session/*` 与 `session/update`、`session/request_permission`）。已有 `internal/wfacp` 的映射与测试资产可复用。
   - **扩展方法与通知**：一律 `_com.wonderful/<name>`（如 `_com.wonderful/roster/list`、`_com.wonderful/roster/changed`、`_com.wonderful/session/steer`、`_com.wonderful/interaction/resolved`），自定义字段只放 `_meta` 下 `com.wonderful/...` key，绝不往 ACP 类型根节点塞自定义字段。
   - **非交互操作**：通过 `_com.wonderful/control/call`（或 `_com.wonderful/op/call`）桥接 `wf.control.v1` 的 41 个 op，复用 `core.control` 的 JSON Schema 与 `WF8101/8102/8104` 错误码。

2. **传输与分帧**：
   - 默认本机 **Unix domain socket**（目录 0700、socket 0600），后续远程 GUI 可在同一分帧上加 TCP/TLS。
   - **分帧选 4 字节大端长度前缀 + JSON payload**（上限 64 MiB），不选裸 `
` 分隔：Grok leader IPC 的 `FrameReader` 验证了「缓冲跨帧保留 + 取消安全读取」可避免多路复用下读到半截帧导致流失步（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:10`、`:46`）。
   - 另提供 `--stdio` 的 NDJSON 行模式供外部编辑器或脚本直连（此时用标准 ACP stdio 语义）。

3. **错误映射**：JSON-RPC 标准码不变（`-32700/-32600/-32601/-32602/-32603`）；业务 `WFxxxx` 错误放入 `error.data.code`（`-32000` 起始映射约定写进 0803），未知扩展请求回 `-32601`，未知扩展通知忽略（官方规范要求）。

4. **版本与锁**：所有 ACP 页面与 JSON-RPC 2.0 记录入 `specs/SPEC_LOCK.json`，`retrieved_at = 2026-12-27`；协议方法表以 JSON Schema 2020-12 发布到 `specs/server/`，用仓库已有的 `github.com/santhosh-tekuri/jsonschema/v6` 校验，禁止手写 JSON 解析。

## Consequences

- 比 Grok 更合规：扩展名不污染 ACP 未来命名空间；标准 ACP 客户端可直接完成基础对话与审批。
- TUI 只实现协议的一个客户端即可，未来 GUI 复用同一协议与 schema 生成类型（或直接手写轻量类型并跑 schema 契约测试）。
