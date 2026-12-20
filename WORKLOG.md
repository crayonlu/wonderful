# Worklog — what the AI did

This is an **append-only log of AI work**, not a release changelog. It exists so work can be
resumed from any machine or directory: a fresh agent reads the top entries and knows what was
already done, where, and what is next. Rules: `docs/004-spec-driven-development.md` § Worklog
protocol. Release notes (if ever needed) live separately in `RELEASE_NOTES.md`.

Format per entry (newest first, never rewrite old entries):

```
## YYYY-MM-DDTHH:MMZ — <agent/model> — <one-line summary>
- Where: <dir> · <branch> · <short sha>
- Did: ...
- Verified: ...
- Next: ...
```

---

## 2026-12-20 — Grok — Worklog stands in for changelog; release notes split out
- Where: /Users/crayonlu/Code/wdf · main
- Did: renamed `CHANGELOG.md` → `WORKLOG.md`; rewrote docs/004/009, CONTRIBUTING, AGENTS.md, PR
  template for the worklog protocol; added `RELEASE_NOTES.md`; updated issue 1001 to say
  RELEASE_NOTES (release-only), not CHANGELOG.
- Verified: check-issues / check-docs / check-file-size OK; go vet + go test -race OK.
- Next: resume M1 (0004 → 0001 → 0901 → 0101–0105).

## 2026-12-20 — Grok — switch Rust → Go; translate all docs to English
- Where: /Users/crayonlu/Code/wdf · main · 30c4624
- Did: go.mod + cmd/wf + internal/wf scaffold; removed Cargo; CI to setup-go; docs 009/012 Go
  libraries; ADR 0001-go; converted all 45 issue designs to Go; translated all docs/AGENTS to English
  (issues stay Chinese by user decision).
- Verified: gofmt, go vet, go test -race, check-issues (43), check-docs (736), check-file-size OK;
  CJK count in docs = 0.
- Next: same.

## 2026-12-20 — Grok — pre-development standards (AGENTS.md, reuse-first, file size, no UI)
- Where: /Users/crayonlu/Code/wdf · main · 0a8e34e
- Did: added AGENTS.md; docs 009 engineering standards, 010 spec tracking (specs/SPEC_LOCK.json),
  011 scope (core+extensions only; moved 0801/0802 → issues/deferred), 012 library decisions;
  docs/009 reuse-first; scripts/check-file-size.sh + CI; reuse notes in issues.
- Verified: lint suite OK; cargo-era checks then green.
- Next: language decision revisit.

## 2026-12-20 — Grok — slash-command audit and headless control interface (0004)
- Where: /Users/crayonlu/Code/wdf · main · 23670d2, 64e87d4, 674898f
- Did: expanded 0802 from 9 to full 60+ slash catalog; added 0004 core.control typed ops
  (`wf.control.v1`); made 0802 TUI-only; D8.6; deferred UI out of core.
- Verified: check-issues 45, check-docs OK; GitHub #45 created, #40 updated.
- Next: pre-development standards.

## 2026-12-20 — Grok — repo bootstrap: refs, docs, 45 research-grounded issues, GitHub
- Where: /Users/crayonlu/Code/wdf · main · 92c4607 (+2f7db99, 49036a0)
- Did: initial repo (docs 000–008, 3 ADRs, 44 issue specs → later 45), refs lock for pi /
  grok-build / claude-code-analysis / deepseek-harness; private GitHub repo crayonlu/wonderful,
  labels/milestones + 44 issues filed.
- Verified: check-issues / check-docs (722 citations), cargo stub built; gh issue list 44.
- Next: slash-command audit.
