# 011 — Scope & boundaries: core + extensions, headless interface only

Status: accepted · 2026-12-20

## Scope

**In scope (core + extensions)**
- `wf-core`: plugin registry, events, message-model invariants, config, error codes.
- capability plugins: provider / session / context / memory / tools / subagent / workflow /
  schedule / hooks / sandbox / approval / mcp / telemetry / rewind / credentials …
- non-interactive surfaces: the `wf` CLI (headless), JSON-RPC SDK, ACP server, `wf.control.v1`
  typed ops.
- testkit, benchmark, release engineering.

**Out of scope (UI design)**
- No TUI / GUI / IDE plugin / web console / theme / keybinding / slash command / widget / terminal
  rendering.
- No human-facing interaction is designed; headless has no user interaction; its control surface is
  the typed ops of `core.control` (0004).
- If ever needed, **UI is an external plugin**: it consumes `wf.event.v1` event stream +
  `wf.control.v1` control interface only, never enters this repo's core, and is not part of the
  SOTA gate.

## Boundary definition

The repo exposes exactly **two** contract surfaces:
1. `wf.event.v1` (event stream / headless output, see 0701).
2. `wf.control.v1` (typed operations, see 0004).

Any UI (third-party plugin, IDE extension, web) can only attach through these two; it cannot import
engine internals and cannot define semantics.

## Handling of the former UI entries

- `issues/deferred/0801-ui-tui.md` and `issues/deferred/0802-ui-commands.md` are out of the core
  backlog (status deferred, not part of the `docs/006` gate); they remain as reference designs for a
  **future UI plugin**.
- History: the earlier round (2026-12-20) wrote a full slash-command catalog (grok/pi command-surface
  research); it is archived there.
- Any new UI-related design starts with a new issue per `docs/004`, independent of this repo.

## Why

1. User decision: this phase is core + extensions only, no UI design.
2. In a headless-first architecture the UI is a consumer (`docs/adr/0003`); keeping UI out of the
   repo stops interactive semantics (slash syntax, themes, keybindings) from polluting the engine.
3. One less UI = fewer un-automatable SOTA criteria; the quality bar stays on the testable headless
   contracts.
