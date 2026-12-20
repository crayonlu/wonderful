# 009 — Engineering standards (pre-development constraints)

Status: accepted · 2026-12-20 · Go implementation · summary in root `AGENTS.md`

This document turns "reuse-first / maintainable / files not too large / follow the latest specs"
into checkable rules.

## 1. Reuse-first

**Default to an existing library; writing our own is the exception.**

Before writing any new module, ask in order:

1. Does the standard library suffice? Is there a well-maintained library on pkg.go.dev / `go list
   -m -versions`? Is it already in this module?
2. Yes → use it. Write a library ADR in `docs/adr/` (template: problem / candidates[module,
   version, license, last release] / choice / why / when to re-check).
3. No → then write it. In the same ADR record "why no usable library exists".
4. Prefer putting our own code in a thin adapter layer (<300 lines) so a library swap never changes
   internal types.

**Never hand-write** (must use a library): JSON / TOML / schema parsing, HTTP clients and SSE
framing, CLI argument parsing, glob/grep/directory walks, diff, SQL/FTS engines, tokenizers, test
harnesses, HTML→markdown.

**Model adapter (issue 0103)**: do not re-write wire protocols or SSE. Use the official Go SDKs:
`github.com/openai/openai-go` and `github.com/anthropics/anthropic-sdk-go` (streaming / error /
usage types). `Provider` is only a thin adapter. Candidates: `docs/012-library-decisions.md`. The
library's behaviour is the acceptance bar for 0103; only gaps get thin code.

**Dependency admission**: license ∈ {MIT, Apache-2.0, BSD}; `govulncheck ./...` clean;
`go-licenses check` passes; released in the last 12 months; `go.sum` complete after `go mod tidy`;
new dependency requires an ADR.

## 2. Maintainability

- One responsibility per file; module tree matches the package map in `docs/002-architecture.md`.
- Dependency direction is inward: frontends → orchestration → capability plugin → `wf-core`;
  `wf-core` depends on no harness-specific package; capability plugins never import the engine
  (they use `wf-core` interfaces/events only).
- Public API must have Go doc comments (`// Foo ...`); `revive` / `staticcheck` pass; `wf-core` has
  no `unsafe`, no cgo.
- Errors: library code returns `(T, error)`; no `panic` for control flow; every error carries a
  stable `WFxxxx` code (`WFError`) and `errors.Is/As`-discriminable.
- No commented-out dead code, no "TODO later" (file an issue), no duplicate types, no half branches.
- **Tests live in a dedicated top-level `tests/` tree** that mirrors the package tree (e.g. `tests/wfcore/registry_test.go`, `tests/wfcli/plugins_test.go`); never co-locate `*_test.go` in source directories. Test name = the name in the AC verification column. `go test -race ./...` is a CI gate.
- Before commit: `gofmt -l .` (must be empty), `go vet ./...`, `golangci-lint run`,
  `go test -race ./...`.

## 3. File size budget

| Object | soft | hard (CI fails) |
|---|---:|---:|
| Go source (`*.go`) | 400 lines | 600 lines |
| `main.go` / `doc.go` | 150 lines | 200 lines |
| `docs/*.md` | 150 lines | 300 lines |
| `issues/NNNN-*.md` | 250 lines | 400 lines |

Over soft → split file/package; over hard → `scripts/check-file-size.sh` fails. Generated files must
start with `// Code generated ... DO NOT EDIT.` and be listed in `scripts/file-size-allowlist.txt`.
**Forbidden**: a file that does "everything", a 1000-line kitchen sink, copy-pasted templates.

## 4. Change discipline

- Every change starts with an issue; the issue is the spec (`docs/004-spec-driven-development.md`).
- Contract change: issue file + code + tests + a `WORKLOG.md` entry in the same PR.
- New dependency/library: write the library ADR first; CI rejects dependencies without an ADR.
- Large change (cross-package, interface change, event schema change): ADR first.
- Any behaviour tied to a `docs/006` SOTA criterion needs an AC and a named test.

## 5. Tooling

- `scripts/check-file-size.sh` (CI required)
- `govulncheck ./...`, `go-licenses check ./...`
- Conflict precedence: user instruction > AGENTS.md > ADR > docs/00x > issue > code comment.
