# 000 — Vision

Status: accepted · 2026-12-20

## One sentence

Build the strongest **headless coding-agent harness** in existence — a single static Rust binary
that a script, CI job, SDK, or another agent can drive — and prove it beats Claude Code, pi, Grok
Build, and Codex on a public, reproducible scorecard.

## Why headless first

The four harnesses we benchmark against are all excellent *interactive* products. Their headless
surfaces are afterthoughts:

- Claude Code's headless mode is a thin wrapper over the interactive query engine.
- pi's `-p`/RPC modes exist but the center of gravity is the TUI (`refs/pi/packages/coding-agent`).
- Grok Build's `grok -p` (plain/json/streaming-json) reuses the interactive agent with a different
  renderer (`refs/grok-build/crates/...`).
- Codex's headless is a mode of a TUI-first tool.

Agent-to-agent work — subagents, workflows, CI fixers, SDK embeds, ACP clients — is the fastest
growing use of these tools, and it is precisely where the interactive-first designs strain:
machine-readable events are bolted on, cancellation and steering semantics are ambiguous, and
determinism/replay is weak. **We make the headless contract the primary product**: a typed event
stream, deterministic replay, first-class cancellation/steering, stable exit codes, and a stable
JSON schema. Any UI (TUI, web) is a *consumer* of that stream, never a peer of the engine.

Headless has no user interaction, so it has no slash commands. Its command surface is a typed
operation interface (`core.control`, issue 0004): `op id + structured args → structured result`.
The TUI's `/name` is an interaction-layer alias (`ui.commands`, 0802) bound to those ops.

## What we are building

- A **turn engine** with unambiguous stepping, steering, follow-up, interrupt, and loop-guard semantics.
- A **plugin architecture** where every capability is a first-party, compile-time-registered plugin
  that users enable/disable — no third-party hot-path code.
- A **provably correct context pipeline**: any compaction/rewind/resume can reconstruct the exact
  messages that will be sent next.
- **Strict safety** defaults: sandboxed execution, explicit approvals, secret redaction, and a
  local-first telemetry story.
- **Interoperability** that is a feature, not a checkbox: MCP, ACP, and a stable SDK, plus the
  ability to *host* the other harnesses as subagents.

## Non-goals (v1)

- Not a GUI-first product; a TUI exists but is a milestone *after* the engine and headless contract.
- Not a plugin marketplace for untrusted third-party code. That is the DeepSeek Harness trap.
- Not multi-provider maximalism; we target a small set of wire protocols (OpenAI-compatible chat
  completions + Responses, Anthropic Messages) behind one adapter seam.

## Definition of success

1. Every `AC-*` in every shipped plugin's issue passes in CI on macOS + Linux.
2. The SOTA scorecard (`docs/006-sota-scorecard.md`) is green in all nine dimensions, with each
   "beats" claim backed by a checked-in benchmark result against the pinned reference SHAs.
3. A third party can drive `wf` headlessly from a 30-line script and reproduce a full agent run
   byte-for-byte from the session log.
