# 003 — Plugin ABI & registry

Status: accepted (design) · 2026-12-20

This document defines what a "plugin" *is* in wonderful. The implementation is issue `0001`.

## Definition

A plugin is a Rust type implementing one or more **capability traits** declared in `wf-core`, plus
a registration descriptor that the link-time inventory collects. A plugin is compiled into the
binary; it is never loaded from disk at runtime.

```rust
// wf-core::plugin (sketch — final shapes in issue 0001)
pub trait Plugin: Send + Sync + 'static {
    fn meta(&self) -> PluginMeta;            // id, version, kind, deps, capability flags
    fn kind(&self) -> PluginKind;
    fn init(&mut self, cx: &PluginCtx) -> Result<()>;   // validate config, bind capabilities
    fn shutdown(&mut self) {}                            // release resources (best effort)
}

pub struct PluginMeta {
    pub id: PluginId,           // e.g. "tool.shell", "engine.default", "provider.openai-chat"
    pub version: semver::Version,
    pub kind: PluginKind,       // TurnEngine | Provider | Tool | SessionStore | ...
    pub requires: &'static [PluginId],  // hard deps (enabled together or error)
    pub features: CapabilityMask,       // fs-write, net-egress, proc-spawn, secrets ...
}
```

## Registration: one link-time inventory

Each plugin module registers itself once:

```rust
wf_core::inventory::submit! {
    PluginRegistration::new("tool.shell", || Box::new(ShellTool::default()))
}
```

The binary has a single `inventory::collect!(PluginRegistration)`. At startup the registry:
1. Collects all registrations (compile-time list; no I/O).
2. Loads config, resolves the **enabled set** (see below).
3. Validates dependencies and capability conflicts (e.g. `tool.shell` requires `sandbox.*` enabled
   unless `approval.*=yolo`).
4. Instantiates and `init`s each enabled plugin in dependency order.
5. Refuses to start on any unknown enabled plugin id or unmet hard dependency — with a stable error
   code and a suggestion. **No silent fallback.**

`wf plugins list` prints the compiled inventory; `wf plugins graph --json` prints the resolved graph
(spec §"predetermined" in `docs/001-design-philosophy.md`). `wf plugins diff <config>` shows what a
config change would enable/disable before running.

## Enable/disable semantics

Config selects plugins; it never defines them.

```toml
[plugins]
enable = ["engine.default", "provider.openai-chat", "tool.shell", "tool.fs",
          "context.four-layer", "session.jsonl", "memory.markdown-fts",
          "sandbox.seatbelt", "approval.ask", "hooks.claude-compat"]
disable = ["tool.web"]            # explicitly off even if a preset would enable it
```

- A plugin that is not enabled is **not linked into the running graph** (its `init` never runs).
- `feature = "..."` cargo features may physically exclude a plugin from a build; the registry then
  reports it as `unavailable` (distinct from `disabled`).
- Presets (`minimal`, `coding`, `ci`, `sdk`) are named plugin sets shipped in-tree; users may still
  override individual entries.

## Capability gating & safety

A plugin declares the capabilities it needs (`fs-write`, `net-egress`, `proc-spawn`, `secrets`).
The sandbox/approval layer consults this to enforce policy. A plugin cannot acquire a capability it
did not declare — enforcement is at the `CapabilityHandle` boundary, not by convention.

## Conformance: traits ship with tests

Every capability trait ships a **conformance test suite** (a generic test harness parameterized over
`impl Trait`). A plugin is not "a plugin" until it passes the conformance suite for its kind. This is
how we keep guarantees whole-system even though implementations are swappable:

- `SessionStore` conformance: append/replay round-trip, invariant preservation, migration chain.
- `Provider` conformance: SSE framing, retry classification, malformed-arg repair, usage parsing.
- `Tool` conformance: schema validity, parallel-safety flag correctness, output shaping, redaction.
- `Compactor` conformance: prefix stability, tool-pair preservation, budget compliance.

The suite is how `docs/006-sota-scorecard.md` claims stay honest across implementations.

## Versioning

- The trait set is versioned (`PLUGIN_ABI = 1`). Adding a required method is a breaking ABI bump.
- A plugin's `PluginMeta.version` is semver; the binary records the full plugin graph (id+version)
  in every session header, so replay knows exactly which graph produced the log.
- A session produced by graph G can only be replayed by a binary that can reconstitute G; otherwise
  replay fails with `WF7xxx` rather than silently diverging.

## Anti-goals

- No dynamic library loading, no WASM plugin loading, no subprocess plugin protocol for hot-path
  capabilities. (MCP *servers* are external tools by nature and are the one networked seam; they are
  wrapped by the built-in `mcp` client plugin.)
- No `eval`/embedded scripting for plugins. The workflow DSL is a restricted AST (§issue 0402).
