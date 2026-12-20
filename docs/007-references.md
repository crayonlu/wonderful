# 007 — References & traceability

Status: accepted · 2026-12-20

## The citation contract

Every factual claim about a reference implementation in `docs/` or `issues/` is cited as:

```
refs/<repo>/<path>:<line>          # verified against the pinned SHA in refs/LOCK.json
https://...                        # external claim
[unverified]                       # could not check against the checkout; say what you read instead
```

`scripts/check-docs.sh` resolves every `refs/<repo>/<path>:<line>` against the checkout and fails CI
if the file is missing or the line is out of range. This is how "traceability" is enforced mechanically,
not by trust.

## Pinned sources (refs/LOCK.json)

| repo | upstream | lang | sha | what we use it for |
|---|---|---|---|---|
| `pi` | earendil-works/pi | TS | `0d3807b8` | agent loop, unified LLM API, TUI, durable sessions, compaction, tool protocol |
| `grok-build` | xai-org/grok-build | Rust | `2bdd1d6a` | Rust harness architecture, shell, rewind, worktree, hooks, plan, sandbox |
| `claude-code-analysis` | liuup/claude-code-analysis | TS | `7b7b915d` | Claude Code behavior (closed source): query engine, tools, memory, multi-agent, context |
| `deepseek-harness` | deepseek-ai/deepseek-harness | TS | `9e7a0955` | the plugin-bazaar anti-pattern; capability seams; profiles/bundles |

## Where each concept lives (entry map for issue authors/reviewers)

These are starting points; each issue cites the exact lines it relies on.

### pi (`refs/pi`)
- Agent loop: `packages/agent/src/agent-loop.ts`, `agent.ts`, `stream-fn.ts`
- Coding agent session/runtime: `packages/coding-agent/src/core/agent-session.ts`, `agent-session-runtime.ts`
- Compaction: `packages/coding-agent/src/core/compaction/`
- Tools: `packages/coding-agent/src/core/tools/`
- MCP: `packages/coding-agent/src/core/mcp-servers.ts`; `packages/mcp/`
- Durable sessions: `packages/durable/`
- TUI: `packages/tui/`; keybinding schema: `.../core/keybindings-schema.ts`

### grok-build (`refs/grok-build`)
- Crates: `crates/codegen/xai-grok-*` (agent, config, hooks, memory, mcp, models, otel, pager, …),
  `xai-compaction-transcript`, `xai-fast-worktree`, `xai-file-utils`, `xai-fuzzy-file-search`.
- Build/toolchain: `rust-toolchain.toml`, `Cargo.toml`, `SOURCE_REV`, `CONTRIBUTING.md`.
- Governance caution: repo is a read-only sync of xAI's monorepo (see `README.md`, `CONTRIBUTING.md`).

### claude-code-analysis (`refs/claude-code-analysis`)
- `analysis/01-architecture-overview.md` — six-layer model, entrypoints.
- `analysis/04-agent-memory.md`, `04f-context-management.md`, `04h-multi-agent.md`,
  `04i-session-storage-resume.md`, `04b-tool-call-implementation.md`, `04d-mcp-implementation.md`,
  `04e-sandbox-implementation.md`, `04c-skills-implementation.md`, `04g-prompt-management.md`.
- `analysis/05-differentiators-and-comparison.md`, `08-competitive-comparison.md`.
- Real source layout mirrored under `src/` (`query/`, `tools/`, `context/`, `memdir/`, `tasks/`,
  `coordinator/`, `plugins/`, `hooks/`, `state/`, `entrypoints/`, …).

### deepseek-harness (`refs/deepseek-harness`)
- `docs/architecture.md` — Cordis, profiles/bundles/patches, "every part is a plugin".
- `docs/cordis-primer.md`, `docs/capability-seams.md`, `docs/tool-execution-pipeline.md`,
  `docs/agent-lifecycle.md`, `docs/session-format-status.md`.
- Per-package READMEs under `packages/*/README.md` (compaction, subagent, team, sandbox, session, …).

## Prior research on this machine (corroboration, not primary evidence)

The user's existing projects contain deep analyses we cross-check against the cloned source:

- `~/Code/pi-go/docs/` — a Go harness's design/tech-selection/e2e docs, including a proven 4-layer
  compaction, retry ladder, and SOTA acceptance gate (`docs/16-sota-acceptance.md`). We reuse its AC
  *methodology* (not its code); every claim is re-verified against `refs/`.
- `~/Code/deepseek-harness/DSH-vs-GrokBuild-*.md` — a DSH vs Grok Build comparison (local prior research).

When a prior-research claim and the cloned source disagree, the cloned source wins; note the
discrepancy in the issue.

## Caveats that constrain our claims

- **Claude Code is closed source.** All Claude Code comparisons are behavioral, from
  `claude-code-analysis` (a third-party de-minification) and public docs; marked as such.
- **Grok Build is a read-only snapshot** of a private monorepo (`SOURCE_REV`), synced periodically;
  behavior may lag the released binary. We pin the SHA and say so.
- **DeepSeek Harness is developer-preview.** Its architecture is instructive; its churn is itself
  evidence for our design choice, not a target to imitate.

## Re-baselining an analysis round

1. Bump the SHA(s) in `refs/LOCK.json`.
2. `./refs/clone.sh`.
3. Re-verify cited lines; fix line drift in affected issues.
4. Add a dated entry below.

### Baseline history
- `2026-12-20` — initial lock: pi `0d3807b8` (1.10.0), grok-build `2bdd1d6a` (source rev `559751fd`),
  claude-code-analysis `7b7b915d`, deepseek-harness `9e7a0955`.
