# 003 — Plugin ABI & registry

Status: accepted (design) · 2026-12-20 · Go

This document defines what a "plugin" *is* in wonderful. The implementation is issue `0001`.

## Definition

A plugin is a Go type implementing one or more **capability interfaces** declared in `wf-core`, plus
a registration descriptor collected by a package-level registry. A plugin is compiled into the
binary; it is never loaded from disk at runtime.

```go
// wfcore/plugin.go (sketch — final shapes in issue 0001)
type Plugin interface {
    Meta() PluginMeta
    Kind() PluginKind
    Init(cx *PluginCtx) error   // validate config, bind capabilities
    Shutdown()                  // release resources (best effort)
}

type PluginMeta struct {
    ID       PluginID          // e.g. "tool.shell", "engine.default", "provider.openai-chat"
    Version  semver.Version
    Kind     PluginKind        // TurnEngine | Provider | Tool | SessionStore | ...
    Requires []PluginID        // hard deps (enabled together or error)
    Features CapabilityMask    // fs-write, net-egress, proc-spawn, secrets ...
}
```

## Registration: one package-level registry

Each plugin package registers itself once from `init()`:

```go
func init() {
    wfcore.Register(PluginRegistration{
        ID:  "tool.shell",
        New: func() Plugin { return &ShellTool{} },
    })
}
```

`cmd/wf` imports one `internal/plugins/all` package (blank imports) so every built-in plugin package
is linked exactly once. At startup the registry:

1. Collects all registrations from `wfcore.All()` (a plain slice, no I/O).
2. Loads config, resolves the **enabled set** (see below).
3. Validates dependencies and capability conflicts (e.g. `tool.shell` requires `sandbox.*` enabled
   unless `approval.*=yolo`).
4. Instantiates and `Init`s each enabled plugin in dependency order.
5. Refuses to start on any unknown enabled plugin id or unmet hard dependency — with a stable error
   code and a suggestion. **No silent fallback.**

`wf plugins list` prints the compiled registry; `wf plugins graph --json` prints the resolved graph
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

- A plugin that is not enabled is **not instantiated** (its `Init` never runs).
- A Go **build tag** (e.g. `wf_no_web`) may physically exclude a plugin from a build; the registry
  reports it as `unavailable` (distinct from `disabled`).
- Presets (`minimal`, `coding`, `ci`, `sdk`) are named plugin sets shipped in-tree; users may still
  override individual entries.

## Capability gating & safety

A plugin declares the capabilities it needs (`fs-write`, `net-egress`, `proc-spawn`, `secrets`).
The sandbox/approval layer consults this to enforce policy. A plugin cannot acquire a capability it
did not declare — enforcement is at the `CapabilityHandle` boundary, not by convention.

## Conformance: interfaces ship with tests

Every capability interface ships a **conformance test suite** (a generic test helper parameterized
over the interface). A plugin is not "a plugin" until it passes the conformance suite for its kind.
This is how we keep guarantees whole-system even though implementations are swappable:

- `SessionStore` conformance: append/replay round-trip, invariant preservation, migration chain.
- `Provider` conformance: SSE framing, retry classification, malformed-arg repair, usage parsing.
- `Tool` conformance: schema validity, parallel-safety flag correctness, output shaping, redaction.
- `Compactor` conformance: prefix stability, tool-pair preservation, budget compliance.

The suite is how `docs/006-sota-scorecard.md` claims stay honest across implementations.

## Versioning

- The interface set is versioned (`PLUGIN_ABI = 1`). Adding a required method is a breaking ABI bump.
- A plugin's `PluginMeta.Version` is semver; the binary records the full plugin graph (id+version)
  in every session header, so replay knows exactly which graph produced the log.
- A session produced by graph G can only be replayed by a binary that can reconstitute G; otherwise
  replay fails with `WF7xxx` rather than silently diverging.

## Anti-goals

- No dynamic library loading (no Go `plugin` package), no WASM plugin loading, no subprocess plugin
  protocol for hot-path capabilities. (MCP *servers* are external tools by nature and are the one
  networked seam; they are wrapped by the built-in `mcp` client plugin.)
- No `eval`/embedded scripting for plugins. The workflow DSL is a restricted AST (§issue 0402).
