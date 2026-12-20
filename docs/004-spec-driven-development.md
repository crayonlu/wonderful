# 004 — Spec-driven development

Status: accepted · 2026-12-20

wonderful is built spec-first. The **issue is the spec**. Code is an implementation of an issue, and
"done" is defined by the issue's acceptance criteria, not by a reviewer's feeling.

## Artifacts and their authority

| Artifact | Authority | Lives in |
|---|---|---|
| Vision / philosophy / architecture / ABI | Binding constraints | `docs/000`–`003` |
| SOTA scorecard | Binding "done" definition per dimension | `docs/006` |
| Plugin issue | Binding spec for one plugin (design + AC + tests + sources) | `issues/NNNN-*.md` |
| ADR | Binding decision record (why X, not Y) | `docs/adr/` |
| Worklog | AI activity log — what an AI did, where, verified, next (not a release changelog) | `WORKLOG.md` |
| Release notes | release-only, optional; separate from the worklog | `RELEASE_NOTES.md` |

Precedence when documents conflict: **ADR > docs/00x > issue > code comment**. An issue may tighten
a doc but may not contradict a doc without a new ADR.

**Pre-development gates** (2026-12-20, see `docs/009`):
- Every implementation proposal must answer the **reuse question** (library candidates, or why
  nothing fits) before code; no hand-written protocol/search/parser code.
- Every file obeys the **file-size budget** (`docs/009` §3).
- UI is out of scope: only core + extensions (`docs/011`); UI is a future external plugin.
- External protocol behavior must cite the current official spec (`docs/010`).

## The issue is a spec — required sections

Every `issues/NNNN-*.md` has these sections, in this order (CI validates presence, see
`scripts/check-issues.sh`):

1. **Metadata** — id, title, plugin kind, milestone, priority, status, depends-on, blocks, labels.
2. **Problem / goal** — what user-facing or correctness problem this solves.
3. **Reference analysis (how others do it)** — concrete, per reference (`pi`, `grok-build`,
   `claude-code-analysis`, `deepseek-harness`), with `refs/<repo>/<path>:<line>` citations. This is
   *evidence*, not summary.
4. **wonderful design (SOTA implementation)** — the Go design: interfaces, types, data flow, error
   codes, config, and exactly where it beats the references.
5. **Interface & contracts** — public interface/type signatures, config schema, event schema, invariants.
6. **Verification** — how correctness is *proven*: which properties, which harness, which assertions.
7. **Test plan** — unit / integration (fake provider) / e2e / golden / property / fault-injection /
   benchmark, named test cases.
8. **Acceptance criteria (AC table)** — each row: `AC-ID | testable criterion | verification | status`.
   Must be mechanically checkable. No "works well".
9. **Why this is SOTA** — a short comparison table / argument vs the references on this axis.
10. **Sources & traceability** — every claim → `refs/...:line` or URL; unverified marked `[unverified]`.
11. **Risks, rollback, follow-ups** — what could break, how to disable, what is deferred.

The canonical skeleton is `issues/_TEMPLATE.md`. The backlog index is `issues/index.md`.

## Definition of done (per issue)

An issue may move to `done` only when:

- [ ] All `AC-*` rows are `✅` with a named passing test (or `#[ignore]` + tracking issue for a
      deferred AC, which keeps the parent issue `in-progress`).
- [ ] The plugin passes its capability-interface conformance suite (`docs/003-plugin-abi.md`).
- [ ] `wf plugins graph` shows it registers cleanly and toggles on/off without affecting others.
- [ ] `WORKLOG.md` entry added (what the AI did: where / did / verified / next).
- [ ] The issue file itself is updated (AC status, any design deltas discovered during impl).
- [ ] Reviewer confirms the "Why SOTA" claim is backed by the cited evidence / benchmark.

## Push cadence & finish-to-bar (2026-12-20)

- **Finish a part before moving on.** A part is done only when every AC in its issue is ✅ with a
  named passing test, the SOTA criteria it claims have benchmark/test evidence, the issue status and
  `WORKLOG.md` are updated, and all gates pass.
- **Commit and push without asking.** On completing a part, commit with a Conventional Commit and
  push to `origin/main` yourself. Do not leave completed work for the user to push and do not ask
  for a push prompt.
- **Report confidence, not just tests.** Do not answer "not SOTA" only because a benchmark is
  missing. State which level you claim: `SOTA-design` (mechanism is the best known, source-backed)
  or `SOTA-verified` (all evidence lands). Put dependency-blocked evidence in `BACKFILL.md` with a
  callback trigger; do not hide a completed design behind an unavailable test.
- **Blocked work does not block everything.** If a part cannot reach the bar (missing dependency,
  external service), set its issue to `in-progress`, record the blocker in `WORKLOG.md`, and continue
  on unblocked work. Never silently drop the part.

## PR protocol

- Title: `feat(<plugin-id>): <summary> (#NNNN)`; body filled from `.github/PULL_REQUEST_TEMPLATE.md`.
- Body MUST include: `Closes #NNNN`, a deltas-from-spec section, the AC status table (copied from the
  issue, updated), test evidence (commands + result), and a risk/rollback line.
- A PR that changes a public contract edits the issue file in the same PR. Contract and code never
  drift in separate PRs.
- Squash-merge; the commit message describes the change (no changelog artifact is derived from it).

## Worklog protocol — what the AI did (not release notes)

`WORKLOG.md` is an **append-only log of AI work**, not a release changelog. It exists so work can
be resumed across machines and directories: a fresh agent reads the top entries and knows what was
already done, where, and what is next.

- Every agent session that changes the repo prepends one entry (newest first):
  `## <UTC time> — <agent/model> — <one-line>` then `Where: <dir> · <branch> · <short sha>`,
  `Did:`, `Verified:`, `Next:`.
- Append only; never rewrite old entries. One short entry per session — details live in the issue,
  ADR or PR.
- No versions, no `[Unreleased]` sections, no SemVer. Release notes (if ever needed) are a separate
  artifact: `RELEASE_NOTES.md`.

## Traceability protocol

- Any design assertion about a reference implementation cites `refs/<repo>/<path>:<line>` at the
  pinned SHA in `refs/LOCK.json`. If you cannot verify it against the checkout, write `[unverified]`
  and say what you read instead.
- Benchmarks/measurements record: machine, toolchain, reference SHA, command, and raw output path.
- Session replays used as evidence are checked into `testdata/` as fixtures, not described from memory.

## Review checklist (reviewer)

- Does the issue's AC actually test the claim in "Why SOTA"?
- Are the reference citations real and at the right line (spot-check two)?
- Is the plugin registered via the inventory and toggle-gated, with no privileged-core shortcut?
- Are error paths typed (`WFxxxx`) and actionable?
- Does disabling this plugin leave a coherent product (no dangling mandatory dep)?
