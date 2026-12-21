# Scorecard status — 2026-12-21

The SOTA gate is **44 binary criteria across D1–D9** (`docs/006-sota-scorecard.md`). A dimension is
green only when every criterion in it is green. This ledger records the current evidence and the
blocker for each red row. Counts: **13 green, 4 partial, 27 red; 1/9 dimensions green (D2).**

## Design-level confidence (SOTA-D) — separate from verification

These are design judgements: mechanism is at/above every reference we analysed and we know no better
design. Missing evidence is tracked in `../BACKFILL.md`, not used to deny the design.

- **0001 core.registry** — compile-time curated plugin registry, deterministic graph before first
  token, capability masks; SOTA-D.
- **0101 core.message** — canonical message sum type + pairing builder + `Codec` boundary; SOTA-D.
- **0103 provider.goai** — one unified Provider plugin over goai covering all 13 wire families; no
  per-vendor wire code; live qiniu proves the canonical request path; SOTA-D.
- **1002 wfbench** — result files carry machine info and tie claims to artifacts; SOTA-D for the
  benchmark contract.
## Verified counts


| Dimension | Green | Partial | Red | Blocked by |
|---|---:|---:|---:|---|
| D1 context correctness | 1 | 1 | 3 | 0701 (D1.1 e2e), 0202 (D1.3/1.4), 0503 (D1.5) |
| D2 turn engine | 5 | 0 | 0 | — |
| D3 tools/context | 3 | 0 | 2 | 0202 (D3.4); D3.5 evidence pending |
| D4 reliability | 0 | 2 | 2 | 0701 (D4.2 e2e), 0202 (D4.3), 0901 (D4.4) |
| D5 performance | 2 | 0 | 3 | 0201/1002 (D5.3), 0102/0105/1002 (D5.4), 0401 (D5.5) |
| D6 safety | 0 | 1 | 4 | 0501/0502/0504/0505 |
| D7 extensibility | 1 | 0 | 3 | 0002 (D7.3), 0601 (D7.4), remaining capability plugins (D7.1) |
| D8 interop | 0 | 0 | 6 | 0701/0702/0603/0401/0004 |
| D9 engineering | 1 | 0 | 4 | 0901 (D9.1/D9.2), 1001 (D9.4), 1002 full (D9.5) |

## Green evidence

| Criterion | Evidence |
|---|---|
| D2.1–D2.5 turn engine | `tests/wfengine`: steer injection, follow-up chain, interrupt closure, guard warn/pause, parallel result order |
| D3.1 layered edit | `tests/wffs`: six tiers, CRLF preservation, atomic edits, path locks, freshness; |
| D3.2 shell/jobs | `tests/wfshell`: auto-background, process-group kill, WaitDelay, timeout, head/tail spill, job table; |
| D3.3 output shaping | `tests/wfoutput`: spill 0600, head/tail + token, recall offset/grep, ANSI/CR/dup denoise, TTL cleanup, budget trim, redaction-before-spill; |
| D1.2 no orphan ToolCall | `tests/wfmessage` property/fuzz + `TestNoOrphanToolCallsOverRandomHistories`; live qiniu request equals `Project` |
| D5.1 cold start < 100 ms | `benchmarks/results/2026-12-20-253d4e3.json`: wf 4.18 ms |
| D5.2 TTFT overhead < 30 ms | same result: provider overhead 0.10 ms |
| D7.2 graph before first token | `tests/wfcore` deterministic manifest/golden; `wf plugins graph --json` |
| D9.3 citations resolve | `scripts/check-docs.sh` 725 citations OK |

## Partial

| Criterion | What is missing |
|---|---|
| D4.1 retry classification | goai does retry; our provider maps quota/5xx and tests them, but no jitter/latency budget assertion yet |
| D4.2 crash-safe resume | durable core recovers an interrupted turn idempotently and SQLite reopens with identical context; process-kill e2e at every byte boundary needs 0701 |
| D1.1 replay equals sent | each provider request equals the committed context in the engine test; byte-for-byte wire replay against a fake provider needs 0701 |
| D6.5 supply chain | compile-time registry + no dynamic loading; the audited built-in set still has only `core.registry` + `provider.goai` |

## Why the current part is not SOTA

- 0103 `provider.goai`: AC-01..05 are green; **AC-06 (config dump / credentials)** is blocked by
  0002/0505. D5.3/D5.4/D5.5 need token meter, turn engine/session, and subagent runtime.
- 1002 `bench`: AC-01/02/03/06 are green; **AC-04 (50-turn RSS / concurrency)** needs 0102/0105/0401;
  **AC-05 (every D5 beat cites a result file)** needs the remaining D5 measurements.
- Real cross-harness comparison: `grok` binary is available; `pi`/`claude`/`codex` are not built here.
  The result records them as `skipped` with a reason (AC-1002-6).
- Real 13-family live proof: only `qiniu/conatus-free` credentials are available. Other families can
  be covered with fake SSE fixtures; live coverage needs provider keys.

## Measurement rule

A release is SOTA only when all 44 rows are green and each "beats" claim points to an existing
`benchmarks/results/*.json`. Partial work is recorded here, never promoted to green by prose.
