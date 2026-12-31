# AGENTS.md — wonderful workspace constraints

Standing rules for coding agents working in `/Users/crayonlu/Code/wdf`.
Precedence: user instruction > this file > `docs/adr/` > `docs/`.

## Operating mode: Product Iteration (2026-12-31)

**Product correctness beats process paperwork.** Priorities are real TUI usability/visual quality
and real Agent Loop reliability on live models — not filling out boilerplate spec tables.

### Change tiers (pick the lightest tier that fits)

- **L1 — Daily iteration (default)**: bugfixes, TUI polish, Agent Loop/prompt tuning, small features.
  - **Do NOT** create `issues/NNNN-*.md`, edit `issues/index.md`, or append `WORKLOG.md`.
  - Ship: code + focused regression test + real runtime/visual check + clear Conventional Commit.
- **L2 — Medium design**: cross-package refactor or new subsystem.
  - Write a short 3-section note (Problem / Plan / Verification) in `docs/design/` or PR body.
- **L3 — Architecture & contracts**: `wf-core` public interfaces, `wf.server.v1` wire protocol, or a
  new third-party dependency.
  - Write an ADR in `docs/adr/`.

Legacy `issues/0001–0882` and `WORKLOG.md` are archived history; do not add ceremonial entries.

## Hard guardrails (always enforce)

1. **Module boundaries**:
   - `internal/` and the `wf` CLI stay **zero-UI** (no TUI/GUI libs, themes, or keybindings).
   - `server/` talks to agent internals only through explicit seams (`internal/wfrun`, `internal/wfcontrol`).
   - `tui/` never imports `internal/` or `server/` (communicates only via `wf.server.v1`).
   - Dependency direction: frontends → orchestration → capability plugins → `wf-core`.
2. **Reuse-first**: never hand-write JSON/TOML parsing, HTTP/SSE framing, diff, glob/grep, SQL/FTS,
   or model wire protocols. Model adapters stay thin wrappers over `goai`/official SDKs. New third-party
   deps must be MIT/Apache-2.0/BSD, actively maintained, and recorded in an ADR.
3. **Code quality**:
   - No `panic` for control flow in library code; never silently ignore errors; errors carry `WFxxxx` codes.
   - Never put plaintext secrets in config files (use `api_key_env` or credential refs).
   - Keep files cohesive, not artificially shattered: soft target ~400–600 lines, hard cap 1000 lines (`scripts/check-file-size.sh`).
   - Keep tests in the module's `tests/` tree (`tests/`, `server/tests/`, `tui/tests/`).
4. **Protocol accuracy**: do not guess external protocol behavior from memory; verify against official docs or live endpoints.

## Verification & shipping loop

1. **Verify real behavior, not just string assertions**:
   - **TUI changes**: build with `./scripts/dev.sh --tui`, inspect actual rendered terminal output
     (layout, ANSI alignment, colors, contrast, responsiveness, resize) — do not rely solely on `strings.Contains`.
   - **Agent Loop changes**: verify against a real model (e.g. local Magpie) on multi-turn tool use,
     error recovery, and streaming — not only fake providers.
2. **Before committing**:
   - `gofmt -l` clean (excluding `third_party/`).
   - Run `go vet ./...` and `go test -race ./...` in every module you touched (root, `server/`, `tui/`).
   - Run `./scripts/check-file-size.sh` if adding large files.
3. **Commit & push**: once verified, commit with a Conventional Commit and push to `origin/main` without waiting for a push prompt.
