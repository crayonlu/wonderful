# ADR 0002 — Plugin model: everything is a plugin, every plugin is built-in

Status: accepted · 2026-12-20

## Context

Two available models fail us (see `docs/001-design-philosophy.md`):
- **Closed monolith** (Grok Build, Claude Code): not extensible without a fork.
- **Open plugin bazaar** (DeepSeek Harness/Cordis): every seam replaceable, but user-authored plugins
  are unaccountable and the platform inherits their defects — the reported pain point.

## Decision

Adopt a **curated, compile-time plugin architecture**:
- Every capability (including turn engine, provider, session store, tool registry, compactor) is a
  `Plugin` implementing a fixed capability interface.
- Plugins are **first-party** and compiled into the binary; there is no dynamic loading or `eval` on
  the hot path.
- Users **enable/disable and configure** built-in plugins; they do not author hot-path plugins.
- Registration is one link-time inventory; the resolved plugin graph is fully determined and dumpable
  before the first token; unknown/disabled plugin references are hard, actionable errors.

## Rationale

Keeps the extensibility the user wants (swap any component, toggle features) while removing the
supply-chain and reliability failure mode (no untrusted hot-path code). The plugin *kind* set is a
stable, versioned ABI so components remain swappable without a privileged core.

## Consequences

- Composability is expressed through config + interface selection, not runtime code injection. Some
  third-party extension use cases must go through sanctioned seams (hooks, MCP servers, skills).
- A plugin's guarantees are enforced by per-interface conformance suites (`docs/003-plugin-abi.md`).

## Alternatives rejected

- **Dynamic `.so`/WASM plugin loading**: reintroduces the untrusted-code and determinism problems.
- **Pure monolith (no interfaces)**: loses the composability and testability we want.
