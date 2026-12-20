# ADR 0004 — Message/wire normalization: use an existing Go multi-provider SDK

Status: accepted · 2026-12-20

## Context

`docs/010` requires covering *all* current message wire formats, not just two. The provider
surface is large: OpenAI Chat Completions and Responses (plus Azure / Codex variants), Anthropic
Messages, Google Generative AI / Vertex / Interactions, Amazon Bedrock Converse Stream, Mistral
Conversations, Cohere v2, Ollama chat, and dozens of OpenAI-compatible vendors (DeepSeek, Groq,
Together, Fireworks, xAI, OpenRouter, ...). Hand-writing one decode/encode per family is exactly
the wheel-reinvention `docs/009` forbids.

## Decision

Do **not** write the wire adapters. Wrap an existing Go multi-provider SDK behind our own
`message.Codec` boundary:

- **Chosen substrate: `github.com/zendev-sh/goai` v0.11.0** — MIT, ~252★, active 2026-11-28.
  One unified `provider.Message` / `provider.Part` type (role, text, reasoning, image, file,
  tool-call, tool-result, provider options) across 25+ providers: OpenAI, Anthropic, Google,
  Bedrock, Azure, Vertex, Mistral, xAI, Groq, Cohere, DeepSeek, MiniMax, Fireworks, Together,
  OpenRouter, Ollama, vLLM, ... It also owns streaming, retry and the per-provider wire shapes.
- `internal/wfcore/message` keeps the canonical `Message`/`Item` sum type and the pairing builder.
  A tiny adapter maps goai's `provider.Message` <-> canonical `Message`; it is a *thin* mapping, not
  a protocol implementation.
- Fallback for a provider goai does not cover: the vendor's official Go SDK
  (`github.com/openai/openai-go`, `github.com/anthropics/anthropic-sdk-go`,
  `google.golang.org/genai`, `aws-sdk-go-v2/service/bedrockruntime`), still behind our Codec.

## Candidates considered (GitHub snapshot 2026-12-20)

| Candidate | Stars | License | Verdict |
|---|---:|---|---|
| `zendev-sh/goai` | 252 | MIT | **chosen**: 25+ providers, `provider.Message/Part` contract, active |
| `cloudwego/eino` | 13.9k | Apache-2.0 | wider app framework; heavier than the message seam needs |
| `tmc/langchaingo` | 9.8k | MIT | framework-scale, provider abstraction not its primary typed contract |
| `xy200303/OpenTrans` | 14 | none declared | exact protocol transcoder, but no license and tiny project — not a dependency |
| official vendor SDKs | — | — | keep as fallback per provider |
| `maximhq/bifrost` | 10.5k | Apache-2.0 | gateway not a library seam; useful reference only |

## Consequences

- `go.mod` requires `github.com/zendev-sh/goai v0.11.0` (single dependency, per docs/009 admission).
- The canonical types stay ours and stable; swapping the library only changes the adapter file.
- The wire-format matrix itself is tracked in `docs/010-spec-tracking.md`; every family in
  `message.WireFormat` has an owning adapter candidate there.
