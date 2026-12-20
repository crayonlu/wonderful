# Contributing to wonderful

> Coding agents: read `AGENTS.md` first (hard constraints). Humans: also `docs/009` (reuse-first, file size, specs).

`wonderful` is developed **spec-driven and issue-first**. No behavior lands without an issue, a
spec, tests, and a worklog entry. The rules below are enforced by CI and review.

## Ground rules

1. **One plugin = one issue.** A plugin's contract, design, tests, and acceptance criteria live in
   its issue (`issues/NNNN-*.md`). Implementation PRs reference the issue with `Closes #NNNN`.
2. **Every plugin is first-party.** A new plugin is added to this workspace and to the link-time
   inventory; it is never loaded from user-supplied code. Users only toggle plugins on/off.
3. **Compiled, not interpreted.** No runtime `eval`, no embedded scripting engine on the hot path.
   The one sanctioned scripting surface is the workflow DSL, which compiles to a restricted AST
   (see issue for `workflow`).
4. **Traceability.** Design claims cite `refs/<repo>/<path>:<line>` at the pinned SHA, or a URL.
   Unverified claims are marked `[unverified]`.
5. **Worklog on every change.** Prepend one `WORKLOG.md` entry per session: where / did / verified / next (see `docs/004`).
6. **Tests are part of the definition of done.** A plugin is not "done" until its acceptance
   criteria (`AC-*`) pass in CI. "basically done" is not a state.

## Workflow

```
issue (spec) ─► branch ─► PR (impl + tests + worklog) ─► CI gates ─► review ─► merge
```

- Branch names: `feat/<issue>-<slug>`, `fix/<issue>-<slug>`, `docs/<slug>`.
- Commit messages: Conventional Commits (`feat(plugin): ...`, `fix(tool/shell): ...`).
- PR template asks for: issue link, spec deltas, test evidence, AC status table, risk/rollback.
- A PR that changes a plugin's public contract must update that plugin's issue file in the same PR.

## Quality gates (CI)

- `gofmt -l .` (must be empty), `go vet ./...`, `golangci-lint run`, `go test -race ./...`.
- `CGO_ENABLED=0 go build ./cmd/wf` produces a single static binary (no cgo, no dynamic deps).
- Every `AC-*` in a touched issue must have a named test (or `t.Skip` with a tracking TODO).
- Tests live in the top-level `tests/` tree (mirrors packages); never co-locate `*_test.go` in source dirs.
- Docs link check (`scripts/check-docs.sh`).
- Coverage ratchet on `core` packages (see `docs/005-testing-and-verification.md`).

## Push cadence

When a part reaches its AC + SOTA evidence bar, the implementing agent commits and pushes to
`origin/main` itself. Do not leave completed work for the user to push.

## Reference sources

Do not commit `refs/`. Run `./refs/clone.sh`. When an analysis depends on a ref, cite the pinned
SHA from `refs/LOCK.json` so reviewers can reproduce it.

## Code style

- English for all model-facing text, code, comments, commit messages, and identifiers.
- Chinese is acceptable in design discussion docs, but code and prompts stay English.
- Errors are actionable and carry a stable error code (`WFxxxx`), see `docs/002-architecture.md`.
- No `panic` for control flow in library packages; never ignore an error; return `WFError` with a `WFxxxx` code.
