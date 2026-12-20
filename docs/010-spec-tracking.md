# 010 — Specification tracking (stay on the latest specs)

Status: accepted · 2026-12-20

"Latest spec" is not a slogan: any behaviour involving an external protocol must cite the **current
official documentation** and record the retrieval date.

## Authoritative sources (by domain)

| Domain | Official source | What we care about |
|---|---|---|
| OpenAI API | <https://platform.openai.com/docs/api-reference> | Responses API (the recommended new-project entry) and Chat Completions wire, SSE, usage, reasoning |
| Anthropic API | <https://docs.anthropic.com/en/api/messages> | Messages API, streaming events, cache usage |
| MCP | <https://modelcontextprotocol.io/specification> | JSON-RPC methods, tools, initialise handshake |
| ACP | <https://agentclientprotocol.com/> | session/*, session/update, permission requests |
| JSON-RPC 2.0 | <https://www.jsonrpc.org/specification> | request/response/notification error codes |
| JSON Schema | <https://json-schema.org/draft/2020-12> | tool args schema / OpSpec |
| Server-Sent Events | WHATWG HTML §9.2.6 `text/event-stream` | SSE framing, reconnect |
| AGENTS.md | <https://agents.md/> | this repo's AGENTS.md convention |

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
