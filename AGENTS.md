# AGENTS.md — wonderful workspace standing constraints

This file is the standing constraint for any coding agent entering this workspace
(`/Users/crayonlu/Code/wdf`). Read it first. Precedence: user instruction > this file > `docs/` and issues.

## Current state (2026-12-20)

- **pre-development**: this repo has specs only (docs + issues); `cmd/wf` + `internal/wf` is a
  compiling Go-module stub. The user wants "get the pre-development groundwork fully in place" —
  **do not write functional code without explicit user approval**.
- Specs are in `issues/` (45: 43 active + 2 deferred); background is in `docs/`.
- Repo: https://github.com/crayonlu/wonderful (private, main).

## Confidence reporting

- Say *SOTA-design* when the design is the best known and source-backed, even if a dependent issue
  blocks the benchmark. Say *SOTA-verified* only when the scorecard evidence is complete.
- Dependency-blocked evidence goes in `BACKFILL.md` with a callback trigger. Do not repeatedly deny a
  completed design because a prerequisite issue has not landed.

## Must read first (in order)

`docs/000-vision.md` → `001-design-philosophy.md` → `002-architecture.md` → `003-plugin-abi.md`
→ `004-spec-driven-development.md` → `009-engineering-standards.md` → `010-spec-tracking.md`
→ `011-scope-and-boundaries.md` → `006-sota-scorecard.md` → `issues/index.md`.
For any task, read its issue (`issues/NNNN-*.md`) — the issue is the spec.

## Hard constraints (do not commit if violated)

1. **Reuse-first (no wheel-reinvention)** — before writing any module search for an existing
   library: `go doc` / pkg.go.dev; use a well-maintained library and write a `docs/adr/` decision
   record (candidates, version, license, last release, why this one). **Never hand-write**
   JSON/TOML parsing, HTTP/SSE plumbing, CLI argument parsing, glob/grep search, diff, SQL/FTS,
   tokenizer, test harness. **The model adapter must be a thin wrapper over the official Go SDKs**
   (`github.com/openai/openai-go`, `github.com/anthropics/anthropic-sdk-go`); never re-write wire
   protocols or SSE framing. Details: `docs/009-engineering-standards.md`,
   `docs/012-library-decisions.md`.
2. **Maintainable** — one module, one job; dependency direction: frontends → orchestration →
   capability plugins → `wf-core`; `wf-core` depends on no harness-specific package; library
   packages must not use `panic` for control flow and must not ignore errors; errors carry a
   `WFxxxx` code.
3. **Files not too large** — Go source ≤ 400 lines (hard cap 600, CI-enforced); `main.go`/`doc.go`
   ≤ 200 lines; issue specs ≤ 400 lines; split a file/package when over the soft limit
   (`scripts/check-file-size.sh` enforces). No "one file does everything".
4. **Scope = zero-UI core + decoupled C/S server & UI modules (M7)** — `internal/` engine/plugins
   and the headless `wf` binary stay zero-UI (no TUI/GUI libs, themes, keybindings or slash parsing).
   Since 2026-12-27, C/S Server (`server/` module) and TUI (`tui/` module) are in scope under
   `docs/011` + ADR 0007–0010 (issues 0803–0833); UI is not part of the `docs/006` SOTA gate. Server
   touches agent internals ONLY via explicit seams (0806–0809); TUI never imports `internal/` or `server`.
3a. **Tests live in a separate folder** — all tests go in the top-level `tests/` tree mirroring packages (`tests/wfcore/...`, `tests/wfcli/...`); never put `*_test.go` next to source.
5. **Follow the latest specs** — protocol behaviour must cite the current official docs (OpenAI /
   Anthropic / MCP / ACP / JSON-RPC / JSON Schema / SSE) with URL + retrieval date; re-check before
   each milestone exit. See `docs/010-spec-tracking.md` and `specs/SPEC_LOCK.json`. No
   memory-only protocol claims; mark `[unverified]` when you cannot verify.
6. **Model adapter: no wheel-reinvention** — same as 1: use the official SDK's streaming / error /
   usage types; `Provider` is a <300-line thin adapter; issue 0103's details are the acceptance
   bar for that library's behaviour, not a re-implementation.
7. **pre-development = spec-first** — no issue, no code; `docs/004` is the process; every issue is
   ten sections (background / reference / SOTA design / contract / verification / test / AC / why
   SOTA / sources / risks). AC must be mechanically checkable (`AC-xxxx-y | criterion | test name | ⬜`).

## Workflow

1. Read the docs above and the matching issue; changing a contract means editing the issue file
   in the same PR.
2. Every claim about a reference implementation cites `refs/<repo>/<path>:<line>` (refs fetched by
   `./refs/clone.sh`, pinned in `refs/LOCK.json`); if you cannot verify, mark `[unverified]` and
   state what you read.
3. Every change: prepend a `WORKLOG.md` entry (what the AI did: where / did / verified / next; `docs/004`); write an ADR when a decision changes.
4. Before commit run: `gofmt -l .` (must be empty), `go vet ./...`, `golangci-lint run`,
   `go test -race ./...`, `./scripts/check-issues.sh`, `./scripts/check-docs.sh`,
   `./scripts/check-file-size.sh`.
   **After a part reaches its AC + SOTA evidence bar, commit and push to origin yourself. Do not
   ask the user to push or wait for a push prompt.**
5. Take one part to the bar before starting the next: AC ✅, issue status, WORKLOG entry, and
   benchmark/test evidence for every SOTA claim. Blocked work = `in-progress` + blocker note,
   then continue on unblocked work.
5. Do not introduce a dependency absent from `docs/012-library-decisions.md` / an ADR; new
   dependencies must pass `govulncheck ./...` and `go-licenses check` (license allowlist
   MIT / Apache-2.0 / BSD; maintained within 12 months).

## Don't

- No TUI/GUI or slash-command syntax in `internal/` core. M7 UI lives only in `server/` and `tui/` modules.
- No hand-written protocol parsing, no big copy-paste blocks, no `panic` for control flow, no
  1000-line files.
- Do not start implementing before the user approves.
