# 001 — Design philosophy: everything is a plugin, everything is built-in

Status: accepted · 2026-12-20 · ADR: `docs/adr/0002-plugin-model.md`

This is the load-bearing document. If a decision elsewhere contradicts it, this wins.

## The two failure modes we reject

### A. The closed monolith (Grok Build, Claude Code)

Grok Build is a Rust monorepo synced read-only from xAI's private tree; issues/PRs are closed and
extensions are limited to config, hooks, skills, MCP, and a marketplace of *declarative* packages
(`refs/grok-build/CONTRIBUTING.md`, `refs/grok-build/README.md`). Claude Code is closed source and
extensible only at its declared seams (hooks, MCP, skills, subagents). This yields a fast, polished
product but you cannot replace the agent loop, the tool registry, or the session log without forking.

### B. The open plugin bazaar (DeepSeek Harness / Cordis)

DeepSeek Harness makes *everything* a replaceable plugin, including "the model adapter, the tool
registry, the session log, and the agent loop itself" (`refs/deepseek-harness/docs/architecture.md`).
Its cost, visible in its own docs and in the field:

- **Developer-preview churn.** Breaking changes are expected; profiles/bundles/patches are a large
  surface to learn (`refs/deepseek-harness/docs/architecture.md`, `.../cordis-primer.md`).
- **Third-party plugin accountability collapse.** When users write plugins, the platform inherits
  every bug, security hole, and abandoned package. The plugin ecosystem becomes the reliability
  ceiling.
- **A privileged-critical-path problem in disguise.** "No privileged core" sounds clean until you
  must guarantee determinism, replay, sandboxing, or a stable wire contract across arbitrarily
  swapped implementations — those guarantees are properties of *the whole*, and plugins can violate them.

The user's own diagnosis: *"一切都是插件，但是导致了很多用户向的问题，比如用户开发的 plugin 是垃圾。"*

## The third position

**The architecture is fully pluggable. The plugin set is curated and compiled in.**

Concretely:

1. **Everything is a plugin.** The turn engine, model adapter, tool registry, session log, context
   compactor, memory, subagents, hooks, telemetry — each is a unit implementing a trait, registered
   through one link-time inventory. There is no untouchable core; swapping the default turn engine
   for another implementation is possible.
2. **Every plugin is built-in.** Plugins are written and reviewed in *this* workspace. There is no
   user-supplied dynamic code on the hot path: no `.so` loading, no runtime `eval`, no embedded
   interpreter for plugins. A release ships a fixed, audited plugin set.
3. **Users compose, not code.** Users choose which built-in plugins are **enabled**, and configure
   them; they do not author hot-path plugins. Composition is a static, validated config (TOML) that
   is checked against the compiled plugin set at startup; enabling a plugin that does not exist is a
   hard, actionable error, never a silent fallback.
4. **The boundary is a typed Rust trait, not a JSON ABI.** A plugin is `impl Plugin` compiled into
   the crate graph. This gives compile-time guarantees: exhaustive capability traits, `Send + Sync`
   enforced by the type system, no serialization tax on internal calls, dead plugins removed by the
   linker when a feature is disabled.

## Why a compiled language is required (not merely preferred)

The failure mode B is a *dynamic-linking / dynamic-typing* failure mode. In TypeScript:

- Plugin boundaries default to `any`/loosely-typed objects; a bad plugin fails at runtime in the
  user's session, not at build time.
- The agent loop and tool registry are hot loops with per-token allocations and no zero-cost
  abstractions; correctness-critical invariants (message ordering, tool_call/result pairing,
  cancellation) are convention, not types.
- Replay determinism is hard to guarantee when any plugin can mutate shared context.

Rust gives us, at the language level, the properties we must guarantee anyway:

- **Type-level session invariants.** The message log is a sum type; "a tool_call without a matching
  tool_result" is unrepresentable in the validated projection.
- **Zero-cost plugin dispatch.** A `dyn Engine`/generic `E: Engine` costs nothing at the boundary;
  hot paths stay monomorphic where it matters.
- **Fearless concurrency** for parallel tool calls and subagents (`Send + Sync` bounds are checked).
- **Single static binary**, no Node runtime, fast cold start — critical for headless/CI.

See `docs/adr/0001-rust.md`.

## The rules this philosophy imposes

| Rule | Consequence |
|---|---|
| No third-party hot-path plugins | No dynamic loading; plugins live in `crates/`; reviewed like core code. |
| Users enable/disable + configure only | Startup validates config against compiled inventory; unknown/disabled plugin = explicit error or skip, never silent degrade. |
| Every capability is a plugin, even "core" | Turn engine, model adapter, session store, tool registry are all `Plugin` impls; defaults are swappable. |
| Guarantees are whole-system properties | Plugins may not violate determinism/replay/safety; those are trait-level contracts with conformance tests. |
| One sanctioned scripting surface | The workflow DSL compiles to a restricted AST; it cannot reach outside the plugin API. No `eval`. |

## What "predetermined" (既定) means operationally

- The set of plugin *kinds* (capability traits) is fixed and versioned.
- The set of plugin *implementations* shipped is fixed per release and audited.
- The composition is deterministic: given a config + the binary, the running plugin graph is fully
  known before the first token, and can be dumped (`wf plugins graph --json`).
- Replay of a session reproduces the same graph and the same event stream for the same inputs.

This is the opposite of "open plugin platform". It is a **closed, audited, composable product**.
