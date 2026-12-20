# refs/ — pinned reference sources (never committed)

These are read-only checkouts of the harnesses wonderful is measured against. They are
gitignored: only `README.md`, `clone.sh`, and `LOCK.json` are tracked. Cloning ~600 MB of
third-party source into the repo history would be wasteful and would entangle licenses.

## Materialize

```sh
./refs/clone.sh      # idempotent; checks out the exact SHAs in LOCK.json
```

## What each ref is for

| ref | upstream | lang | why we read it |
|---|---|---|---|
| `pi` | `earendil-works/pi` | TypeScript | Reference coding-agent toolkit: agent loop, unified LLM API, TUI, durable sessions. |
| `grok-build` | `xai-org/grok-build` | Rust | SpaceXAI's Rust harness. The concrete performance / UX / correctness bar. Apache-2.0. |
| `claude-code-analysis` | `liuup/claude-code-analysis` | TypeScript | Claude Code's real source is closed; this repo de-minifies and analyzes it. Behavioral comparison only. |
| `deepseek-harness` | `deepseek-ai/deepseek-harness` | TypeScript | The "everything-is-a-plugin" platform we are reacting against. Studied for failure modes, not copied. |

## How issues cite these sources

Every `issues/NNNN-*.md` cites evidence as `refs/<repo>/<path>:<line>` (verified against the
pinned SHA) or, for external claims, a URL. Claims that were not verified against a checkout are
marked `【待实测】`/`[unverified]`. See `docs/007-references.md` for the citation contract.

## Re-baselining

Bump a SHA in `LOCK.json`, re-run `clone.sh`, and note the round in `docs/007-references.md`.
Analyses in `issues/` are only valid for the pinned SHA they cite.
