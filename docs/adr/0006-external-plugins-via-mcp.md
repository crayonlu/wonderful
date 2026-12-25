# ADR 0006 — External plugins enter through MCP (no dynamic plugin ABI)

Status: accepted · 2026-12-26

## Context

Issue 1101 D5 asks whether wonderful should grow a dynamic plugin ABI. See `docs/003-plugin-abi.md`
and `AGENTS.md` C-4 for the static-binary constraint.

## Decision

External code enters wonderful **only through MCP**. There is no second plugin
ABI, no `dlopen`, no hot-loaded Go plugin, and no `wf.plugin.v1` subprocess
protocol of our own. Third-party tools are MCP servers; third-party models are
providers configured through `provider.goai`; third-party prompts and skills are
files (`AGENTS.md`, `SKILL.md`) read by built-in plugins.

## Why

1. **MCP already is the external-tool protocol.** We implement stdio and
   Streamable HTTP transports, the `initialize` handshake, tool listing, OAuth
   2.1 with DCR/PKCE/refresh, annotations (`readOnlyHint`), reconnection with
   backoff, and result shaping. A second protocol would duplicate all of it and
   diverge over time.
2. **A second ABI doubles the attack surface.** A local-ABI plugin would need its
   own process spawning, its own schema negotiation, its own lifecycle and its
   own permission model — all of which MCP already specifies, and all of which we
   already gate (`PluginUntrusted`, `WF1013`, sandbox profiles).
3. **Compile-time curation is a product invariant.** `CGO_ENABLED=0` static
   binaries, reproducible builds, and a deterministic plugin graph
   (`wf.plugins.v1` manifest) are the reasons a run can be replayed byte-for-byte
   on another machine. Loading arbitrary code at startup would break that.
4. **The audit surface stays finite.** `wf plugins audit` can enumerate every
   plugin that reaches the network or spawns processes. With dynamic loading the
   set is only known at runtime, which defeats the purpose of the audit.

## What we do instead

| Need | Mechanism |
|---|---|
| New tool | MCP server (`[mcp.servers]`), or a built-in plugin compiled into the binary |
| New model/provider | `provider.goai` kind table (31 kinds) + per-provider options |
| New prompt/skill | `AGENTS.md` / `SKILL.md` files, `prompt-assembler` factories |
| New lifecycle hook | `hooks.claude-compat` (Claude `settings.json` compatible) |
| New workflow | `workflow.dag` JSON documents |
| Machine-readable contract | `wf plugins manifest --json` (`wf.plugins.manifest.v1`) |

## Consequences

- External tools cannot run in-process, so a hot path that calls an external
  tool pays serialization + transport latency. MCP's stdio transport is a pipe,
  so this is microseconds for local servers.
- Tool authors must speak MCP. In exchange they get every MCP host as a client
  for free, and we never have to version a bespoke ABI.
- A future "plugin bundle" (a directory with `mcp.json` + skills) is a packaging
  convenience on top of this decision, not a new ABI.

## Revisit triggers

Revisit only if **all** of the following hold: MCP cannot express the need
(e.g. a capability that requires in-process memory sharing), the need appears in
three independent user reports, and a static-binary-compatible packaging story
exists. Until then, MCP is the boundary.
