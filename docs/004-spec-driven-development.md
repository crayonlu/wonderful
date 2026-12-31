# 004 — Development workflow (tiered)

Status: updated · 2026-12-31 (replaces pre-development 10-section spec-per-change mandate)

During pre-development (2026-12-20–2026-12-31), every change required a 10-section issue spec in
`issues/NNNN-*.md` and a `WORKLOG.md` entry. That phase is complete (`issues/0001–0882` remain as
historical design archive).

## Tiered change discipline

| Tier | Scope | Required artifacts |
|---|---|---|
| **L1 — Daily iteration (default)** | Bugfixes, TUI visual/UX polish, Agent Loop/prompt tuning, small features | Code + focused regression test + real runtime/visual verification + Conventional Commit |
| **L2 — Medium design** | New subsystem, cross-package refactor, major UX paradigm shift | Short 3-section note (Problem / Plan / Verification) in `docs/design/` or PR body |
| **L3 — Architecture & contracts** | `wf-core` interface changes, `wf.server.v1` wire protocol, new third-party dependencies | ADR in `docs/adr/` |

Precedence when documents conflict: **user instruction > AGENTS.md > ADR > docs/00x > code**.

## What is verified (product correctness > paperwork)

- **TUI**: real terminal rendering & interaction (alignment, contrast, scrollback, overlays, resize) + targeted Go tests.
- **Agent Loop**: live multi-turn tool-use runs against a real model (e.g. local Magpie) + unit/race tests.
- **Core / Server**: `go vet ./...` and `go test -race ./...` across touched modules; module boundaries enforced in CI.

## Archived artifacts

- `issues/0001–0882` and `issues/index.md`: frozen historical specs. New L1/L2 work does not add issue files.
- `WORKLOG.md` and `BACKFILL.md`: superseded by `git log` for routine work; do not append per-commit entries.
- `scripts/check-issues.sh` and `scripts/check-ac-tests.py`: kept as manual/legacy tools, no longer blocking CI gates.
