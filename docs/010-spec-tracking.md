# 010 — Specification tracking (stay on the latest specs)

Status: accepted · 2026-12-20

"Latest spec" is not a slogan: any behaviour involving an external protocol must cite the **current
official documentation** and record the retrieval date.

## Authoritative sources (by domain)

| Domain | Official source | What we care about |
|---|---|---|
| OpenAI API | <https://platform.openai.com/docs/api-reference> | Responses API (the recommended new-project entry) and Chat Completions wire, SSE, usage, reasoning |
| Anthropic API | <https://docs.anthropic.com/en/api/messages> | Messages API, streaming events, cache usage |
| Google Gemini API | <https://ai.google.dev/gemini-api/docs> | generateContent contents/parts, systemInstruction, function calls |
| Google Vertex AI | <https://cloud.google.com/vertex-ai/generative-ai/docs> | same Gemini shape on Vertex |
| Amazon Bedrock Converse | <https://docs.aws.amazon.com/bedrock/latest/userguide/converse-chat.html> | Converse Stream message blocks, toolUse/toolResult |
| Mistral API | <https://docs.mistral.ai/> | Mistral Conversations message shape |
| Cohere API | <https://docs.cohere.com/> | Chat v2 message/tool_calls |
| Ollama API | <https://github.com/ollama/ollama/blob/main/docs/api.md> | /api/chat message shape |
| MCP | <https://modelcontextprotocol.io/specification> | JSON-RPC methods, tools, initialise handshake |
| ACP | <https://agentclientprotocol.com/> | session/*, session/update, permission requests |
| JSON-RPC 2.0 | <https://www.jsonrpc.org/specification> | request/response/notification error codes |
| JSON Schema | <https://json-schema.org/draft/2020-12> | tool args schema / OpSpec |
| Server-Sent Events | WHATWG HTML §9.2.6 `text/event-stream` | SSE framing, reconnect |
| AGENTS.md | <https://agents.md/> | this repo's AGENTS.md convention |

**Wire-format family list**: the complete fixed list is `message.AllWireFormats()` (13 families at 2026-12-20):
`openai-completions`, `openai-responses`, `azure-openai-responses`, `openai-codex-responses`,
`anthropic-messages`, `bedrock-converse-stream`, `google-generative-ai`, `google-vertex`,
`google-interactions`, `mistral-conversations`, `pi-messages`, `ollama-chat`, `cohere-v2`.
Source of the first 11: `refs/pi/packages/ai/src/types.ts:68`–`:78` (`KnownApi`). Wire adapters
come from an existing SDK (`docs/adr/0004-message-normalization-library.md`, `zendev-sh/goai`).

## Rules

1. **Snapshot lock**: each spec is recorded in `specs/SPEC_LOCK.json` as `{name, url, retrieved_at,
   sha256}`. Cite as `spec:<name>@<date>`.
2. **Re-check before every milestone exit**: the maintainer re-fetches and updates SPEC_LOCK; note
   the change in the dated section of `docs/007-references.md`.
3. **Latest by default**: new code may use the vendor's currently recommended entry point (e.g.
   OpenAI new projects start with the Responses API; Anthropic uses the Messages API). Never write
   new code against deprecated fields. Model catalog snapshots carry `snapshot_date` and
   `retired_at`.
4. **No memory-only claims**: protocol details must point at an official URL (or a checkpoint pinned
   in `refs/`), else mark `[unverified]`.
5. **Variants in one place**: the three wire protocols share one seam (issue 0103); new spec
   differences change the adapter only, never the kernel.
6. **Change impact**: a new spec that changes schema/exit semantics needs an ADR + issue first;
   `wf.event.v1` and `wf.control.v1` are versioned contracts — additive only (forward compatible),
   never break existing fields.

## SPEC_LOCK (initial, 2026-12-20)

`specs/SPEC_LOCK.json` records the retrieval time and sha256 for these URLs. Every protocol PR must
check that file.
