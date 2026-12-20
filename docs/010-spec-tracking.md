# 010 — Specification tracking（紧跟最新规范）

Status: accepted · 2026-12-20

“最新规范”不是一句口号：任何涉及外部协议的行为，必须引用**官方当前文档**并记下抓取日期。

## 权威来源（按领域）

| 领域 | 官方来源 | 我们关心的部分 |
|---|---|---|
| OpenAI API | <https://platform.openai.com/docs/api-reference> | Responses API（推荐的新项目入口）与 Chat Completions 的 wire、SSE、usage、reasoning |
| Anthropic API | <https://docs.anthropic.com/en/api/messages> | Messages API、streaming events、cache usage |
| MCP | <https://modelcontextprotocol.io/specification> | JSON-RPC 方法、tools、初始化握手 |
| ACP | <https://agentclientprotocol.com/> | session/*、session/update、权限请求 |
| JSON-RPC 2.0 | <https://www.jsonrpc.org/specification> | 请求/响应/通知的错误码 |
| JSON Schema | <https://json-schema.org/draft/2020-12> | tool args schema / OpSpec |
| Server-Sent Events | WHATWG HTML §9.2.6 `text/event-stream` | SSE 分帧、重连 |
| AGENTS.md | <https://agents.md/> | 本仓库 AGENTS.md 的约定 |

## 规则

1. **快照登记**：每份规范在 `specs/SPEC_LOCK.json` 记 `{name, url, retrieved_at, sha256}`。
   引用时写 `spec:<name>@<date>`。
2. **每个里程碑 exit 前复核**：维护者重新抓取并更新 SPEC_LOCK；变更写 `docs/007-references.md` 的日期节。
3. **默认用最新**：新代码允许用供应商当前推荐入口（例如 OpenAI 新项目从 Responses API 起步；Anthropic
   用 Messages API）。不得针对已废弃字段写新代码。模型目录快照带 `snapshot_date` 和 `retired_at`。
4. **不凭记忆**：协议细节要指向官方文档 URL（或 `refs/` 内已固定的 checkpoint），否则标 `[unverified]`。
5. **变体集中**：三种 wire 协议实现共用一个 seam（issue 0103），新规范差异只改 adapter，不改内核。
6. **变更影响**：新规范若改变 schema/exit semantics，先开 ADR + issue，再动代码；`wf.event.v1` 与
   `wf.control.v1` 是版本化契约，只能加字段（前向兼容），不得破坏已有字段。

## SPEC_LOCK（初始，2026-12-20）

`specs/SPEC_LOCK.json` 记录这些 URL 的抓取时间与 sha256。任何 protocol PR 必须核对该文件。
