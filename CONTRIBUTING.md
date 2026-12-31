# Contributing to wonderful

> Coding agents: read `AGENTS.md` first.

`wonderful` uses a **tiered workflow** (`docs/004-spec-driven-development.md`) focused on product
correctness and fast iteration:

- **L1 (default)**: bugfixes, TUI polish, Agent Loop/prompt tuning, small features — code + focused
  regression tests + real runtime/visual verification + Conventional Commit. No issue spec or
  `WORKLOG.md` entry required.
- **L2**: medium design / cross-package refactor — short 3-section note (Problem / Plan / Verification).
- **L3**: `wf-core` public interfaces, `wf.server.v1` wire protocol, or new third-party dependencies
  — write an ADR in `docs/adr/`.

## Guardrails

- **Module boundaries**: `internal/` and `wf` CLI stay zero-UI; `tui/` never imports `internal/` or `server/`.
- **Reuse-first**: use mature libraries (MIT/Apache-2.0/BSD); do not hand-write protocols or parsers.
- **Code quality**: no `panic` for control flow; typed `WFxxxx` errors; no plaintext secrets in config.
- **Tests**: live in the module's `tests/` tree (`tests/`, `server/tests/`, `tui/tests/`).

## Local iteration & checks

```bash
./scripts/dev.sh --tui        # fast rebuild of wf-tui
./scripts/dev.sh              # rebuild wf, wf-server, wf-tui and stop stale daemon
go vet ./... && go test -race ./...
```

Commit messages follow Conventional Commits (`feat(tui): ...`, `fix(engine): ...`).
