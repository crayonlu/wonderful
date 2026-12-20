# Changelog

All notable changes to `wonderful` are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

While pre-1.0, breaking changes bump the minor version (`0.x.0`). Every PR that changes behavior
MUST add an entry under `## [Unreleased]`. See `docs/004-spec-driven-development.md`.

## [Unreleased]

### Added
- Repository bootstrap: Rust workspace, `wf` stub binary, dual-mode docs (`docs/` + `issues/`).
- `refs/` with pinned commit lock and idempotent clone script for pi, Grok Build, Claude Code
  analysis, and DeepSeek Harness.
- Design philosophy, architecture, plugin ABI, SOTA scorecard, testing strategy, and ADRs.
- Backlog: research-grounded issues, one per plugin, across runtime, context/memory, tools,
  multi-agent, safety/state, extensibility/interop, and process/quality.

### Changed
- (nothing yet)

### Fixed
- (nothing yet)

## [0.0.0] - 2026-12-20

- Initial scaffold. No functional agent yet.
