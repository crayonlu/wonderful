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

The user's own diagnosis: *"Everything is a plugin, yet it caused many user-facing problems — e.g. user-developed plugins are garbage."*

## The third position

**The architecture is fully pluggable. The plugin set is curated and compiled in.**

Concretely:

1. **Everything is a plugin.** The turn engine, model adapter, tool registry, session log, context
   compactor, memory, subagents, hooks, telemetry — each is a unit implementing a Go interface, registered
   through one package-level registry (`init()` calling `wfcore.Register`). There is no untouchable core; swapping the default turn engine
   for another implementation is possible.
2. **Every plugin is built-in.** Plugins are written and reviewed in *this* workspace. There is no
   user-supplied dynamic code on the hot path: no `.so` loading, no runtime `eval`, no embedded
   interpreter for plugins. A release ships a fixed, audited plugin set.
3. **Users compose, not code.** Users choose which built-in plugins are **enabled**, and configure
   them; they do not author hot-path plugins. Composition is a static, validated config (TOML) that
   is checked against the compiled plugin set at startup; enabling a plugin that does not exist is a
   hard, actionable error, never a silent fallback.
4. **The boundary is a typed Go interface, not a JSON ABI.** A plugin is a Go type implementing the
   `Plugin` interface, compiled into the same module. This gives compile-time guarantees: one
   capability interface per kind checked by the compiler, `go vet` and the conformance suite; no
   serialization tax on internal calls; unused plugins can be excluded by build tags.

## Why a compiled language is required (not merely preferred)

The failure mode B is a *dynamic-linking / dynamic-typing* failure mode. In TypeScript:

- Plugin boundaries default to `any`/loosely-typed objects; a bad plugin fails at runtime in the
  user's session, not at build time.
- The agent loop and tool registry are hot loops with per-token allocations and no zero-cost
  abstractions; correctness-critical invariants (message ordering, tool_call/result pairing,
  cancellation) are convention, not types.
- Replay determinism is hard to guarantee when any plugin can mutate shared context.

Go gives us, at the language level, the properties we must guarantee anyway:

- **Typed session invariants.** The message log is a validated projection behind a sealed interface
  (`isItem()` marker) plus a `Validate` function; "a tool_call without a matching tool_result" is a
  rejected projection (property-tested, not merely convention).
- **Interface-based plugin dispatch.** A `Plugin` interface call costs a few ns; hot paths use
  concrete generic helpers where the compiler can devirtualize.
- **Race-checkable concurrency** for parallel tool calls and subagents (`go test -race` is a CI gate;
  `context.Context` is the cancellation API).
- **Single static binary** (`CGO_ENABLED=0`), no Node runtime, fast cold start — critical for
  headless/CI.

See `docs/adr/0001-go.md`.

## The rules this philosophy imposes

| Rule | Consequence |
|---|---|
| No third-party hot-path plugins | No dynamic loading; plugins live in `internal/`; reviewed like core code. |
| Users enable/disable + configure only | Startup validates config against compiled inventory; unknown/disabled plugin = explicit error or skip, never silent degrade. |
| Every capability is a plugin, even "core" | Turn engine, model adapter, session store, tool registry are all `Plugin` impls; defaults are swappable. |
| Guarantees are whole-system properties | Plugins may not violate determinism/replay/safety; those are interface-level contracts with conformance tests. |
| One sanctioned scripting surface | The workflow DSL compiles to a restricted AST; it cannot reach outside the plugin API. No `eval`. |

## What "predetermined" means operationally

- The set of plugin *kinds* (capability interfaces) is fixed and versioned.
- The set of plugin *implementations* shipped is fixed per release and audited.
- The composition is deterministic: given a config + the binary, the running plugin graph is fully
  known before the first token, and can be dumped (`wf plugins graph --json`).
- Replay of a session reproduces the same graph and the same event stream for the same inputs.

This is the opposite of "open plugin platform". It is a **closed, audited, composable product**.
