# 006 — The SOTA scorecard

Status: binding · 2026-12-20

Current evidence/blockers: [`docs/scorecard-status.md`](scorecard-status.md) — 44 criteria, 10 green / 2 partial / 32 red, 1/9 dimensions green (D2).

"wonderful is SOTA" means: **all nine dimensions are green**, where each green is a specific,
measurable claim backed by a test or a checked-in benchmark against a pinned reference. A dimension
is green only when every criterion in it is green. No dimension may be green by assertion.

Legend: **Target** is the bar to ship v1; **Baseline** is what the best reference currently does
(with source); **Issue** is where it is specified.

---

## D1 — Context correctness & determinism

| ID | Criterion (measurable) | Target | Baseline | Issue |
|---|---|---|---|---|
| D1.1 | `replay(log).messages == recorded_requests` byte-for-byte for every e2e fixture | 100% | pi/Claude Code: not a public contract | 0105 |
| D1.2 | No orphan `ToolCall`: property tests over random histories | 0 violations | convention in refs | 0101/0301 |
| D1.3 | Prefix stability across compaction: `system` bytes identical before/after | exact | Grok Build & pi re-send full prompt | 0202 |
| D1.4 | Compaction round-trip retains N scripted probe facts | ≥ reference recall, ≤ window | pi-go 4-layer proven | 0202 |
| D1.5 | Rewind reconstructs conversation+files to a turn, with side-effect disclosure | exact | Grok Build `/rewind` | 0503 |

**Why green = SOTA:** none of the four references publishes a *replay-equals-sent* determinism
contract; they treat the transcript as best-effort. We make it a tested invariant.

## D2 — Turn engine semantics

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D2.1 | Steering injects a user msg after tool batch, before next request, without restarting the turn | tested | Grok Build/prompt queue | 0102 |
| D2.2 | Follow-up continues the same run after final answer | tested | pi follow-up | 0102 |
| D2.3 | Interrupt cancels in-flight model+tool, closes pending tool_results, exit reason `interrupted` | tested | varies | 0102/0104 |
| D2.4 | Loop guard: same tool signature/error N times → warn then pause | configurable | Grok Build stationarity guard | 0102 |
| D2.5 | Parallel tool calls executed concurrently, results re-ordered to call order | exact | refs do this | 0301 |

**Why SOTA:** unambiguous, typed semantics for the three control operations (steer/follow-up/
interrupt) that are vague or mode-dependent in the references; the loop guard is deterministic and
tested, not heuristic.

## D3 — Tool & context management

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D3.1 | Layered edit (exact/CRLF/unicode/whitespace/indent/line-number) with `edits[]` and `replace_all` | all tiers | Claude Code Edit / pi patch | 0302 |
| D3.2 | Shell: foreground→background auto-promote, process-group kill, 24 KB head/tail spill + recall | exact | Grok Build shell | 0303 |
| D3.3 | Output shaping: spill to disk, head/tail view, `recall` token, ANSI/progress dedup | exact | pi-go spill | 0308 |
| D3.4 | 4-layer compaction: L0 spill → L1 prune → L2 rolling summary → L3 handoff | all layers | pi-go | 0202 |
| D3.5 | Tool schema validity + parallel-safety flags + per-tool conformance | 100% | refs | 0301 |

**Why SOTA:** combines Grok Build's shell ergonomics and pi-go's proven 4-layer compaction with a
conformance-tested tool contract; the output-shaping/recall loop bounds context growth explicitly.

## D4 — Reliability & recovery

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D4.1 | Retry classification: one function; 429/quota fail fast, 5xx/timeouts exponential+jitter | typed | pi-go retry | 0103 |
| D4.2 | Crash-safe session: append-only; resume after kill at any byte boundary | tested | durable logs | 0105 |
| D4.3 | Failure ladders for compaction/summary: retry→truncate→scale→extractive→prune | 6 levels | pi-go | 0202 |
| D4.4 | Fault-injection matrix passes at stated rate | 100% scenarios | none publishes | 0901 |

## D5 — Performance & resources

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D5.1 | Cold start (fresh binary → ready) | < 100 ms | Grok Build (Rust) fast; TS slow | 1002 |
| D5.2 | Time-to-first-token overhead over provider RTT | < 30 ms | measured | 1002 |
| D5.3 | Token overhead (system prompt + tool schemas) | ≤ reference | measured | 1002 |
| D5.4 | Peak RSS for a 50-turn session | ≤ reference | measured | 1002 |
| D5.5 | Max concurrent in-proc subagents before p95 latency degrades 2× | ≥ 8 | pi-go 8/4 | 0401 |

**Why SOTA:** single static Go binary with zero Node runtime; the only reference with a comparable
profile is Grok Build, and we publish the head-to-head numbers.

## D6 — Safety & security

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D6.1 | Sandbox: macOS Seatbelt / Linux Landlock+bwrap; fs & net confinement | enforced | Grok Build default off | 0502 |
| D6.2 | Approvals: yolo/ask policy; ask blocks write/shell until answered | exact | Grok Build approvals | 0501 |
| D6.3 | Secret redaction at single choke point; stable placeholders; restore on write | exact | pi-go redact | 0504 |
| D6.4 | Credentials stored write-only, user-readable only; never logged | enforced | dsh credentials | 0505 |
| D6.5 | Supply chain: no third-party hot-path plugin code; audited built-in set | structural | dsh fails this | 0001 |

**Why SOTA:** closes the DeepSeek-Harness supply-chain hole by construction (D6.5) while matching or
exceeding Grok Build's sandbox+approval ergonomics and pi-go's redaction.

## D7 — Extensibility & governance

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D7.1 | Every capability is a toggleable built-in plugin; unknown-enabled = hard error | exact | dsh silent-ish | 0001 |
| D7.2 | `wf plugins graph --json` fully determines the run before first token | exact | none | 0001 |
| D7.3 | Config layering: env→user→project→managed (managed non-overridable) | 4 layers | Grok Build MDM | 0602 |
| D7.4 | Hooks: Claude-compatible lifecycle, fail-open, chained updatedInput | parity | Claude Code | 0601 |

**Why SOTA:** gives dsh-level composability without dsh-level unaccountability; gives Grok
Build/Claude Code-level hooks and enterprise config layering without a closed monolith.

## D8 — Interoperability

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D8.1 | Headless formats: plain / json / stream-json with versioned schema `wf.event.v1` | exact | Grok Build -p | 0701 |
| D8.2 | Stable exit codes + terminal `RunResult` with `stop_reason` | exact | varies | 0701 |
| D8.3 | MCP client: stdio + http, reconnect, tool injection | parity | Claude Code/dsh | 0603 |
| D8.4 | ACP server + JSON-RPC SDK | parity | dsh/Grok Build | 0702 |
| D8.5 | Can host Claude Code / Codex / Grok Build as heterogeneous subagents | yes | dsh does | 0401 |
| D8.6 | Headless control is a typed operation interface (`wf.control.v1`, `wf op list --json`); slash strings never parsed | exact | pi RPC union only; no discoverable op catalog | 0004 |

## D9 — Engineering quality

| ID | Criterion | Target | Baseline | Issue |
|---|---|---|---|---|
| D9.1 | Every AC has a named passing test; CI enforces | 100% | pi-go model | 0901 |
| D9.2 | `wf-core` line coverage | ≥ 85% | — | 0901 |
| D9.3 | Docs = fact: every `refs/...:line` citation resolves at pinned SHA | 100% | — | 0902 |
| D9.4 | Reproducible release: pinned toolchain, single static binary, signed | yes | — | 1001 |
| D9.5 | Public benchmark results on every release | yes | — | 1002 |

---

## Scoring rule

A release is **SOTA** iff D1–D9 each have every criterion green, and the "Why SOTA" claims in D1/D2/
D3/D5/D6/D7 are each backed by a test or a `benchmarks/results/*.json`. A single red criterion blocks
the "SOTA" label; the release is then "SOTA-candidate (n/9 dimensions green)".

This is deliberately stricter than the references: they are *good products*; we are claiming to be a
*measurably better harness*, which requires publishing the measurement.
