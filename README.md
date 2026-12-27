# wonderful

> A SOTA **headless** coding-agent harness: *everything is a plugin, every plugin is built-in.*

`wonderful` (`wf`) is a single static Go binary that runs a coding agent non-interactively
(headless / CI / SDK / ACP) and is measured against — and intends to beat — **Claude Code**,
**pi**, **Grok Build**, and **Codex**.

![status](https://img.shields.io/badge/status-pre--alpha-inactive)
![language](https://img.shields.io/badge/go-1.27-inactive)
![license](https://img.shields.io/badge/license-MIT-inactive)

---

## The one idea

Most harnesses pick one of two failure modes:

- **Closed monolith** (Grok Build, Claude Code): fast and polished, but you cannot extend or replace anything without a fork.
- **Open plugin bazaar** (DeepSeek Harness / Cordis): every seam is a plugin, but *user-authored plugins are unaccountable* — they are buggy, insecure, abandoned, and incompatible, so the platform inherits the lowest common denominator.

`wonderful` takes a third position:

> **Everything is a plugin, but every plugin is a first-party, statically-registered, compile-time-checked built-in.**
> The *architecture* is fully pluggable; the *plugin set* is curated. Users compose and **enable/disable**
> first-party plugins; they never inject arbitrary third-party code into the hot path.

The plugin boundary is a Go interface implemented inside this workspace and registered through a
single package-level registry. There is no dynamic loading, no runtime `eval`, no user-supplied garbage
on the critical path. This is exactly what a compiled language buys us over the TypeScript harnesses
(pi, DeepSeek Harness, Claude Code) and the reason we are *not* writing this in an interpreted language.

Read the full rationale in [`docs/001-design-philosophy.md`](docs/001-design-philosophy.md) and the
plugin contract in [`docs/003-plugin-abi.md`](docs/003-plugin-abi.md).

## What "SOTA" means here (and how we prove it)

SOTA is not a vibe. It is a **scorecard with hard gate criteria** across nine dimensions —
context correctness, turn-engine completeness, tool/context management, reliability & recovery,
performance, safety, extensibility, interoperability, and engineering quality. Each criterion maps
to a runnable test or a measurable benchmark, and each is traced to the reference implementation it
must match or beat.

- Scorecard: [`docs/006-sota-scorecard.md`](docs/006-sota-scorecard.md)
- Verification & test strategy: [`docs/005-testing-and-verification.md`](docs/005-testing-and-verification.md)
- The full backlog, one plugin per issue: [`issues/index.md`](issues/index.md)

## Read this first

- Coding agents: [`AGENTS.md`](AGENTS.md) — the hard constraints (reuse-first, file-size budget, no UI, spec-first).
- Humans: `docs/000` → `001` → `002` → `003` → `004` → `009` → `010` → `011` → `006` → `issues/index.md`.
- Deferred dependency evidence: [`BACKFILL.md`](BACKFILL.md) (callback triggers) and [`docs/scorecard-status.md`](docs/scorecard-status.md) (SOTA-D vs SOTA-V).

## Status

M1–M7 are implemented: the headless harness (`wf`), the C/S daemon (`wf-server`) and the terminal
client (`wf-tui`). Every capability is specified as an issue with reference analysis, a Go design,
a verification plan, acceptance criteria, and sources; `scripts/verify-m7.sh` is the one-shot
delivery gate for the server + TUI milestone and CI runs it on Linux and macOS.

## Repository layout

```
wonderful/
├── go.mod                  # root module: headless core + `wf`
├── cmd/wf/                 # headless `wf` binary (zero UI dependencies)
├── internal/               # zero-UI core: registry, engine, durable log, tools, providers
├── server/                 # C/S daemon module (`wf-server`, ADR 0007/0008)
├── tui/                    # TUI client module (`wf-tui`, ADR 0007/0009)
├── docs/                   # vision, philosophy, architecture, plugin ABI, standards, ADRs
├── issues/                 # one plugin = one issue (the backlog)
├── specs/                  # external spec lock (SPEC_LOCK.json) + wf.server.v1 schemas
├── refs/                   # pinned reference sources (gitignored; see refs/README.md)
├── scripts/                # lint, file-size, release, benchmark and M7 delivery gates
└── .github/                # CI, PR/issue templates
```

## Building

```sh
./refs/clone.sh                    # fetch pinned reference sources for analysis (optional)
go build ./...                     # headless core + `wf`
go test ./...                      # core tests
go run ./cmd/wf --version

(cd server && go build ./...)      # wf-server daemon
(cd tui && go build ./...)         # wf-tui client

bash scripts/verify-m7.sh          # full server+TUI delivery gate (S1–S4)
bash scripts/bench-server-tui.sh   # benchmark evidence JSON
```

Running the TUI: `wf-tui` connects to `$WF_SERVER_SOCKET` (or `~/.wonderful/server/server.sock`)
and spawns `wf-server --relay-on-demand` (from `--server-bin`, `$WF_SERVER_BIN`, a sibling binary,
or `PATH`) when no server is running; `q`/`Ctrl+C` quits. `wf server [wf-server flags...]` is a
thin launcher that forwards arguments, stdio and the exit code to `wf-server`.

## Contributing

Spec-driven, issue-first, worklog-on-every-change. See [`CONTRIBUTING.md`](CONTRIBUTING.md) and
[`docs/004-spec-driven-development.md`](docs/004-spec-driven-development.md).

## License

MIT. Reference sources under `refs/` retain their own licenses (pi, Grok Build Apache-2.0, DeepSeek
Harness MIT, Claude Code analysis repo as noted in `refs/LOCK.json`).
