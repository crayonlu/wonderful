# Scorecard status — 2026-12-21

The SOTA gate is **44 binary criteria across D1–D9** (`docs/006-sota-scorecard.md`). A dimension is
green only when every criterion in it is green. This ledger records the current evidence and the
blocker for each red row. Counts: **38 green, 3 partial, 3 red; 4/9 dimensions green (D2, D3, D6, D7).**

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
- **0202 context.compact** — four-layer compaction with a pure plan/apply split, a 6-level
  failure ladder, precompute cache and a failure breaker; SOTA-D.
- **0504 redact.default** — one registry choke point for results and error strings, stable
  `[REDACTED:kind:n]` placeholders, restore for write-back, counts-only telemetry; SOTA-D.
- **0201 context.tokens** — one calibrated meter for both readings: `Projected` (estimate, drives
  compaction and waterlines) and `Observe` (provider truth, drives the account), with a persistent
  `(day, model)` ledger, per-kind cache-miss attribution and fail-closed reads; SOTA-D.
- **0105 core.durable** — mutation-line core with atomic multi-record commits, SQLite materialized
  views, per-session files, admission/publication split, incremental reads, deferred commits,
  `wf.live` + task records; SOTA-D.
- **0305 / 0306 documents** — plan/todo/ask state lives in `wf.plan` / `wf.todo` / `wf.ask`, so a
  restart restores it; SOTA-D.
- **0401 subagent.inproc** — global 8 / per-parent 4 quota with no queueing, paired events,
  worktree isolation, timeout/budget outcomes; SOTA-D.
- **0701 interop.headless** — three formats over one typed event stream, five-value `stop_reason`,
  single exit-code mapping; SOTA-D.
## Verified counts


| Dimension | Green | Partial | Red | Blocked by |
|---|---:|---:|---:|---|
| D1 context correctness | 4 | 1 | 0 | BF-D1.4 (live recall) |
| D2 turn engine | 5 | 0 | 0 | — |
| D3 tools/context | 5 | 0 | 0 | — |
| D4 reliability | 4 | 0 | 0 | — |
| D5 performance | 3 | 1 | 1 | BF-D5.3 (≤ reference), BF-0205-REF, BF-D5.4 (reference RSS) |
| D6 safety | 5 | 0 | 0 | — |
| D7 extensibility | 4 | 0 | 0 | — |
| D8 interop | 5 | 1 | 0 | D8.5: Claude Code / Codex live (BF-D8.5) |
| D9 engineering | 3 | 0 | 2 | 1001 (D9.4), 1002 full (D9.5) |

## Green evidence

| Criterion | Evidence |
|---|---|
| D2.1–D2.5 turn engine | `tests/wfengine`: steer injection, follow-up chain, interrupt closure, guard warn/pause, parallel result order |
| D3.1 layered edit | `tests/wffs`: six tiers, CRLF preservation, atomic edits, path locks, freshness; |
| D3.2 shell/jobs | `tests/wfshell`: auto-background, process-group kill, WaitDelay, timeout, head/tail spill, job table; |
| D3.3 output shaping | `tests/wfoutput`: spill 0600, head/tail + token, recall offset/grep, ANSI/CR/dup denoise, TTL cleanup, budget trim, redaction-before-spill; `tests/wfweb`: `TestWebFetchOutputIsShapedAndSpilled` |
| D3.5 tool schema/parallel/conformance | `tests/wftool`: `TestToolSchemaJsonSchemaValid`, `TestParallelSafetyFlagConformance`, `TestArgsRepairHookWired` |
| D3.4 four-layer compaction | `tests/wfcontext`: L0 spill, L1 prune, L2 summary, L3 runtime-state; `tests/wfrun`: end-to-end compaction |
| D1.3 prefix stable | `TestRunCompactsAndKeepsPrefix`, `TestPromptPrefixStableAcrossRuns`, `TestPrefixStableAcrossDynamicChanges`: `messages[0]` byte-identical across compaction, resume and per-turn dynamic changes |
| D5.3 prompt overhead | `benchmarks/results/2026-12-21-prompt.json`: 1069 bytes bare, 6870 bytes with this repo's AGENTS.md, 22µs per assembly; `2026-12-21-skills.json`: 18 skills = 849 summary tokens, bodies not injected. `0201` adds the calibrated meter (`tests/wftokens`, ratio converges within 5%) and the persistent ledger. Reference comparison pending (BF-D5.3, BF-0205-REF, BF-0206-REF) |
| D4.3 failure ladder | `TestLadderLevels` (levels 1–6), `TestBreakerTripsAfterThreeFailures`, `TestSummaryLengthIsRejected` |
| D8.1 headless formats | `tests/wfheadless` + `tests/wfcli` + `tests/wfrun`: three formats, dense `seq`, terminal `run_result`; the real binary returns the mapped exit code with non-zero usage |
| D8.2 exit codes + RunResult | `TestStopReasonExitCodeExhaustive` (0/1/2/3/130), `TestStopReasonFromExit`, `TestRunMaxTurnsExitCode` |
| D1.5 rewind | `tests/wfrewind`: shadow-git restore/undo, user `.git` untouched, four disclosure kinds, fail-closed WF7201–WF7204; `tests/wfrun`: rewind truncates the next request |
| D4.4 fault-injection matrix | `tests/wftestkit`: `TestFaultMatrix` (9 cells: 429 rate-limit/quota, 5xx, stream death, timeout, invalid UTF-8, truncated args, tool panic, spill failure) + `TestStrictGatewayRejectsContractViolations` |
| D6.3 secret redaction | `tests/wfredact`: 11 tests — kind detection, stable/idempotent placeholders, restore roundtrip + WF6202, counts without text, disabled WF6201; `TestRegistryRedactsResultAndError` proves results, error strings and the shaper see redacted text. |
| D6.1 sandbox | `tests/wfsandbox` (11) + `tests/wfrun` `TestE2ERunShellSandboxed`: Seatbelt (macOS) and bwrap (Linux) probe matrices verified on macOS and on a Linux 7.0 host (R9000P) — outside writes denied, inside writes allowed, read-only profile denies writes, network deny blocks loopback connections with a real dialer; backend failure never runs unsandboxed; off without yolo is `WF6101`. CI runs the matrix on ubuntu and macos. |
| D6.2 approval policy | `tests/wfapproval` (10) + `tests/wfrun/approval_e2e_test.go`: pure strictest-wins reduction (500-case property), ask blocks the tool until yes, no/cancel yields one error result, headless deny with `WF6002` unless the allowlist matches, PTY `y` executes, tickets monotonic, one terminal event per decision; `BenchmarkDecide` 4.5 ns. |
| D6.4 credential store | `tests/wfcredentials`: 0600 on open/read/write, sync+rename rollback keeps old bytes, strict-mode startup assertion, ref-only config and telemetry, property test over 200 secrets, spill/vault/e2e scans find no plaintext; `BenchmarkResolve` 1.29 µs/op. |
| D1.2 no orphan ToolCall | `tests/wfmessage` property/fuzz + `TestNoOrphanToolCallsOverRandomHistories`; live qiniu request equals `Project` |
| D5.1 cold start < 100 ms | `benchmarks/results/2026-12-20-253d4e3.json`: wf 4.18 ms |
| D5.2 TTFT overhead < 30 ms | same result: provider overhead 0.10 ms |
| D7.2 graph before first token | `tests/wfcore` deterministic manifest/golden; `wf plugins graph --json` |
| D8.4 acp + sdk | `tests/wfacp` (7): initialize capabilities, ordered updates before prompt response, cancel drops late updates, -32601/-32603 error codes, byte-exact mapping golden, per-session prompt serialization, SDK op calls sharing `wfcontrol.Dispatch` |
| D8.6 control ops | `tests/wfcontrol` (10) + `tests/wfrun` `TestHeadlessSlashInputIsText`: 41-op catalogue snapshot, strict schema, `WF8101`/`WF8102`/`WF8104`, capability refusal, durable `control` replay == stored state, `wf op list/describe` CLI, `/compact` sent verbatim to the model |
| D8.3 mcp client | `tests/wfmcp` (14): naming/identifier bijection, handshake gate, stdio+http parity, real stdio process call, HTTP JSON-RPC call, reconnect budget `WF6604`, NDJSON `WF6603`, 401 refresh-once, per-server concurrency, 24 KB spill with redaction; `BenchmarkToolInjection` 68.6 µs for 100 tools. |
| D7.4 hooks | `tests/wfhooks` (13) + `tests/wfengine/hooks_test.go` + `tests/wfrun/hooks_e2e_test.go`: 18 events with Pascal/snake/camel aliases, gating limited to PreToolUse/PreCompact/Stop, fail-open on crash/timeout/invalid JSON, chained `updatedInput` validated by the tool schema, Claude JSON and TOML configs, deny reasons redacted; `BenchmarkDispatch` 2.19 µs. |
| D7.3 config layering | `tests/wfpolicy` (16, incl. a 200-case property test), `tests/wfrun/policy_test.go` binary e2e, `tests/wfcli/policy_test.go`: four-layer precedence, strict `WF6501` on any lower-layer write to a locked key, project trust gate with read-only enforcement, remote risk seam, provenance in the `wf.policy` document; `BenchmarkMerge` 60.7 µs. The merged table is what plugins read (`BF-0002-PLUGINCFG` closed). |
| D9.1 AC lint | `scripts/check-ac-tests.py`: 495 green AC names resolve to Go tests, wired into `check-issues.sh`. |
| D9.2 core coverage | 85.3% over wfcore+wfengine+wfdurable (`coverpkg`, tests in `tests/`). |
| D6.5 audited set | `tests/wfaudit` + `plugins.golden`: 26 built-ins with kind/version/ABI/features/requires. |
| D7.1 toggleable set | `TestPluginMetadataComplete`: every implemented kind has a built-in; pending kinds track open issues. |
| D9.3 citations resolve | `scripts/check-docs.sh` 725 citations OK |

## Partial

| Criterion | What is missing |
|---|---|
| D1.1 replay equals sent | `TestReplayEqualsRecordedRequest`: the recorded request body matches the reopened durable context (role/text/tool signatures), end to end through the real binary graph. Byte-level equality is goai's serialization (BF-D1.1) |
| D8.5 heterogeneous subagents | `ExternalRunner` covers claude/codex/grok flags and runs concurrently inside `Runtime` (fake CLI tests). **Live**: `TestLiveGrokBuildAsSubagent` (WF_LIVE_SUBAGENT=1) ran real `grok` and got its model reply. Missing: real `claude` / `codex` binaries (not installed on this host) — BF-D8.5. |
| D5.5 8-way subagent concurrency | `benchmarks/results/2026-12-21-subagent.json`: per-subagent ~2.5µs→~2.0µs at 8 concurrent; p95 ratio not sampled yet |

## Why the current part is not SOTA

- 0103 `provider.goai`: AC-01..05 are green; **AC-06 (config dump / credentials)** is blocked by
  0002/0505. D5.4 still needs a real 50-turn session. The testkit's fault matrix
  exposed two provider defects that are now fixed: quota was retried like a rate limit, and a
  `tool_use` turn was reported as `end_turn` because goai's final chunk carries no finish reason.
- 0701 `interop.headless`, 0306 `tool.ask`, 0305 `tool.todo`, 0202 `context.compact`, 0201 token
  meter, 0203 memory, 0204 session search, 0205 prompt assembly, 0206 skills, 0207 attachments and
  0503 rewind are complete at their AC bar.
  Remaining partials: D1.1 (byte-level wire equality), D1.4 (live recall probe), D4.1/D4.2
  (SIGKILL e2e), D5.3/D5.5 (reference comparisons), D5.4 (50-turn session).
- 0901 `testkit` is done (`internal/wftestkit`): scripted fake provider for both wires, strict
  gateway, PTY binary runner, replay fixtures. **D9.1 is now green** via the AC lint
  that proves every AC row maps to a passing test; the mapping is now checkable by script.
- 1002 `bench`: AC-01/02/03/06 are green; **AC-04 (50-turn RSS / concurrency)** needs a real
  50-turn session; **AC-05 (every D5 beat cites a result file)** needs the remaining D5 measurements.
- Real cross-harness comparison: `grok` binary is available; `pi`/`claude`/`codex` are not built here.
  The result records them as `skipped` with a reason (AC-1002-6).
- Real 13-family live proof: only `qiniu/conatus-free` credentials are available. Other families can
  be covered with fake SSE fixtures; live coverage needs provider keys.

## Measurement rule

A release is SOTA only when all 44 rows are green and each "beats" claim points to an existing
`benchmarks/results/*.json`. Partial work is recorded here, never promoted to green by prose.
