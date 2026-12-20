# ADR 0003 — Headless-first

Status: accepted · 2026-12-20

## Context

All four references are interactive-first; headless is a mode. Agent-to-agent, CI, SDK, and ACP use
is the fastest-growing surface and is where their headless contracts strain (bolted-on machine output,
ambiguous cancellation/steering, weak replay).

## Decision

Make the **headless contract the primary product**. The turn engine emits a typed, versioned event
stream (`wf.event.v1`); the headless formats (plain/json/stream-json) and terminal `RunResult` with
stable exit codes are first-class. Any UI (TUI, web) is a *consumer* of the same event stream, never
a peer of the engine.

## Rationale

- One engine, one event schema, many frontends; testable without a UI.
- Determinism/replay and cancellation/steering are designed into the engine, not retrofitted.
- Enables SDK/ACP/interop from day one (D8).

## Consequences

- TUI is a later milestone (M6, `0801`) and must not own engine logic.
- The event schema becomes a compatibility surface requiring versioning discipline.
