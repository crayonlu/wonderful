# Scorecard status — 2026-12-27

The SOTA gate is **44 binary criteria across D1–D9** (`docs/006-sota-scorecard.md`). A dimension is
green only when every criterion in it is green. This ledger records the current evidence and the
blocker for each red row. Counts: **42 green, 0 partial, 2 red; 7/9 dimensions green (D1, D2, D3, D4, D6, D7, D8).**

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
- **0310 tool.codemode** — pure-Go JS VM where nested tool calls bypass the model context but still traverse the registry pipeline; SOTA-D.
- **0311 env.ssh** — one pinned host, single-argument command, optional remote wrapper, process-group timeout; SOTA-D.
- **0003 core.telemetry** — metadata-only sink whose API cannot carry content, fail-open store, OTLP mapping without the SDK; SOTA-D.
- **0305 / 0306 documents** — plan/todo/ask state lives in `wf.plan` / `wf.todo` / `wf.ask`, so a
  restart restores it; SOTA-D.
- **0401 subagent.inproc** — global 8 / per-parent 4 quota with no queueing, paired events,
  worktree isolation, timeout/budget outcomes; SOTA-D.
- **0701 interop.headless** — three formats over one typed event stream, five-value `stop_reason`,
  single exit-code mapping; SOTA-D.
## Verified counts


| Dimension | Green | Partial | Red | Blocked by |
|---|---:|---:|---:|---|
| D1 context correctness | 5 | 0 | 0 | — |
| D2 turn engine | 5 | 0 | 0 | — |
| D3 tools/context | 5 | 0 | 0 | — |
| D4 reliability | 4 | 0 | 0 | — |
| D5 performance | 4 | 0 | 1 | BF-D5.4 (peak RSS ≤ reference) |
| D6 safety | 5 | 0 | 0 | — |
| D7 extensibility | 4 | 0 | 0 | — |
| D8 interop | 6 | 0 | 0 | — (D8.5 reference-binary scope dropped by user decision; 3 grok scenarios recorded) |
| D9 engineering | 4 | 0 | 1 | BF-D9.5 (public release of benchmark results) |

## Green evidence

| Criterion | Evidence |
|---|---|
| D2.1–D2.5 turn engine | `tests/wfengine`: steer injection, follow-up chain, interrupt closure, guard warn/pause, parallel result order |
| D3.1 layered edit | `tests/wffs`: six tiers, CRLF preservation, atomic edits, path locks, freshness; |
| D3.2 shell/jobs | `tests/wfshell`: auto-background, process-group kill, WaitDelay, timeout, head/tail spill, job table; |
| D3.3 output shaping | `tests/wfoutput`: spill 0600, head/tail + token, recall offset/grep, ANSI/CR/dup denoise, TTL cleanup, budget trim, redaction-before-spill; `tests/wfweb`: `TestWebFetchOutputIsShapedAndSpilled` |
| D3.5 tool schema/parallel/conformance | `tests/wftool`: `TestToolSchemaJsonSchemaValid`, `TestParallelSafetyFlagConformance`, `TestArgsRepairHookWired`; catalog folding (1101 D1): `TestCatalogFoldsAboveThreshold`, `TestSearchToolsActivatesAndReturnsSchema`, `TestBuiltinsNeverFold`, engine-level `TestFoldedCatalogShrinksRequestTools` and real-graph `TestMcpToolsFoldBehindSearchInRealGraph` |
| D3.4 four-layer compaction | `tests/wfcontext`: L0 spill, L1 prune, L2 summary, L3 runtime-state; `tests/wfrun`: end-to-end compaction |
| D1.3 prefix stable | `TestRunCompactsAndKeepsPrefix`, `TestPromptPrefixStableAcrossRuns`, `TestPrefixStableAcrossDynamicChanges`: `messages[0]` byte-identical across compaction, resume and per-turn dynamic changes |
| D5.3 prompt overhead | `benchmarks/results/2026-12-21-prompt.json`: 1069 bytes bare, 6870 bytes with this repo's AGENTS.md, 22µs per assembly; `2026-12-21-skills.json`: 18 skills = 849 summary tokens, bodies not injected. `0201` adds the calibrated meter (`tests/wftokens`, ratio converges within 5%) and the persistent ledger. D5.3 reference comparison closed with 3 grok scenarios (`benchmarks/results/2026-12-25-grok-vs-wf.json`, `2026-12-26-grok-vs-wf-mutex.json`, `2026-12-26-grok-vs-wf-haiku.json`, `TestGrokVsWfBenchmarkHasThreeScenarios`). |
| D4.3 failure ladder | `TestLadderLevels` (levels 1–6), `TestBreakerTripsAfterThreeFailures`, `TestSummaryLengthIsRejected` |
| D8.1 headless formats | `tests/wfheadless` + `tests/wfcli` + `tests/wfrun`: three formats, dense `seq`, terminal `run_result`; the real binary returns the mapped exit code with non-zero usage |
| D8.2 exit codes + RunResult | `TestStopReasonExitCodeExhaustive` (0/1/2/3/4/130; 4 = truncated), `TestStopReasonFromExit`, `TestRunMaxTurnsExitCode` |
| D1.1 replay equals sent | `TestResumeAfterRestartWireBytesEqual`: turn 1 commits to the durable log, then a fresh session graph derives turn 2 from the log while a sibling run uses the in-memory continuation; the HTTP request bodies emitted by goai are byte-identical. Also `TestReplayRequestBytesEqual`; all 13 wire families have canonical + usage fixtures (`TestWireFixtures`), including `google-interactions` and `pi-messages` in the local goai fork. |
| D5.5 8-way subagent concurrency | `TestP95ConcurrencyNoTwoX` and `benchmarks/results/2026-12-21-p95.json`: 1-concurrency p95 vs 8-concurrency p95 ratio 1.01 (< 2). |
| D1.5 rewind | `tests/wfrewind`: shadow-git restore/undo, user `.git` untouched, four disclosure kinds, fail-closed WF7201–WF7204; `tests/wfrun`: rewind truncates the next request |
| D4.4 fault-injection matrix | `tests/wftestkit`: `TestFaultMatrix` (9 cells: 429 rate-limit/quota, 5xx, stream death, timeout, invalid UTF-8, truncated args, tool panic, spill failure) + `TestStrictGatewayRejectsContractViolations` |
| D6.3 secret redaction | `tests/wfredact`: 11 tests — kind detection, stable/idempotent placeholders, restore roundtrip + WF6202, counts without text, disabled WF6201; `TestRegistryRedactsResultAndError` proves results, error strings and the shaper see redacted text. |
| D6.1 sandbox | `tests/wfsandbox` (11) + `tests/wfrun` `TestE2ERunShellSandboxed`: Seatbelt (macOS) and bwrap (Linux) probe matrices verified on macOS and on a Linux 7.0 host (R9000P) — outside writes denied, inside writes allowed, read-only profile denies writes, network deny blocks loopback connections with a real dialer; backend failure never runs unsandboxed; off without yolo is `WF6101`. CI runs the matrix on ubuntu and macos. Linux now stacks Landlock (`TestLandlockWrapperConfinesWrites`, `TestLandlockWrapperSecondRoot`, `TestBwrapArgsStackLandlockWrapper`) and a seccomp user-notification per-host net supervisor (`TestConformanceNetAllowlistPerHost`, `TestConformanceNetAllowlistResolvesHostname`) verified on kernel 7.0. |
| D6.2 approval policy | `tests/wfapproval` (10) + `tests/wfrun/approval_e2e_test.go`: pure strictest-wins reduction (500-case property), ask blocks the tool until yes, no/cancel yields one error result, headless deny with `WF6002` unless the allowlist matches, PTY `y` executes, tickets monotonic, one terminal event per decision; `BenchmarkDecide` 4.5 ns. Frontend approval channel (`TestFrontendHookAllowsWithoutTTY`, `TestApprovalRoundTrip`, `TestAcpCLIApprovalRoundTrip`, `TestRunApprovalSinkAllowsWrite`) |
| D6.4 credential store | `tests/wfcredentials`: 0600 on open/read/write, sync+rename rollback keeps old bytes, strict-mode startup assertion, ref-only config and telemetry, property test over 200 secrets, spill/vault/e2e scans find no plaintext; optional vector retrieval adapter (`TestVectorRecallComparison`, `TestHTTPEmbedderRoundTrip`, default off `TestVectorAdapterDisabledByDefault`); `BenchmarkResolve` 1.29 µs/op. |
| D1.2 no orphan ToolCall | `tests/wfmessage` property/fuzz + `TestNoOrphanToolCallsOverRandomHistories`; live qiniu request equals `Project` |
| D5.1 cold start < 100 ms | `benchmarks/results/2026-12-20-253d4e3.json`: wf 4.18 ms |
| D5.2 TTFT overhead < 30 ms | same result: provider overhead 0.10 ms |
| D7.2 graph before first token | `tests/wfcore` deterministic manifest/golden; `wf plugins graph --json` |
| D8.4 acp + sdk | `tests/wfacp` (7): initialize capabilities, ordered updates before prompt response, cancel drops late updates, -32601/-32603 error codes, byte-exact mapping golden, per-session prompt serialization, SDK op calls sharing `wfcontrol.Dispatch`; `wf acp` CLI (`TestAcpCLIEndToEnd`, `TestAcpCLIApprovalRoundTrip`) |
| D8.6 control ops | `tests/wfcontrol` (10) + `tests/wfrun` `TestHeadlessSlashInputIsText`: 41-op catalogue snapshot, strict schema, `WF8101`/`WF8102`/`WF8104`, capability refusal, durable `control` replay == stored state, `wf op list/describe` CLI, `/compact` sent verbatim to the model |
| D8.3 mcp client | `tests/wfmcp` (14): naming/identifier bijection, handshake gate, stdio+http parity, real stdio process call, HTTP JSON-RPC call, reconnect budget `WF6604`, NDJSON `WF6603`, 401 refresh-once, per-server concurrency, 24 KB spill with redaction; `BenchmarkToolInjection` 68.6 µs for 100 tools. |
| D7.4 hooks | `tests/wfhooks` (13) + `tests/wfengine/hooks_test.go` + `tests/wfrun/hooks_e2e_test.go`: 18 events with Pascal/snake/camel aliases, gating limited to PreToolUse/PreCompact/Stop, fail-open on crash/timeout/invalid JSON, chained `updatedInput` validated by the tool schema, Claude JSON and TOML configs, deny reasons redacted; `BenchmarkDispatch` 2.19 µs. All seven previously unwired events have real producers (`TestE2EPostToolUseFailureFires`, `TestE2ENotificationFiresOnAskUser`, `TestE2ETeamBoardHooksFire`, `TestE2ESubagentHooksFire`). |
| D7.3 config layering | `tests/wfpolicy` (16, incl. a 200-case property test), `tests/wfrun/policy_test.go` binary e2e, `tests/wfcli/policy_test.go`: four-layer precedence, strict `WF6501` on any lower-layer write to a locked key, project trust gate with read-only enforcement, remote risk seam, provenance in the `wf.policy` document; `BenchmarkMerge` 60.7 µs. The merged table is what plugins read (`BF-0002-PLUGINCFG` closed). |
| D9.1 AC lint | `scripts/check-ac-tests.py`: every green AC name resolves to a Go test, wired into `check-issues.sh`; `scripts/check-backfill.py` keeps the ledger green (completed entries pruned, 5 external-blocked, 0 open). |
| D9.2 core coverage | 85.3% over wfcore+wfengine+wfdurable (`coverpkg`, tests in `tests/`). |
| D6.5 audited set | `tests/wfaudit` + `plugins.golden`: 32 built-ins with kind/version/ABI/features/requires. |
| D7.1 toggleable set | `TestPluginMetadataComplete`: every implemented kind has a built-in; accountability (1101): `TestPluginsAuditListsPermissionsAndTrust` (permissions + configured MCP trust), `TestPluginsPlanReasons` (why each plugin is in the graph), `TestPluginsInfoShowsPermissionsAndSchema`, `TestPluginsManifestCoversEveryPlugin`, `TestMcpTrustEnforceStopsGraph` / `TestMcpTrustedServerStartsGraph`. |
| D9.3 citations resolve | `scripts/check-docs.sh` citations OK |
| D9.4 reproducible signed release | `tests/wfrelease` (`TestToolchainPinned`, `TestReleaseProfileIsReproducible`, `TestReleaseBinaryIsStatic`, `TestChecksumsAndSignature`, `TestTagAndReleaseNotes`) + `scripts/release.sh` (pinned `go1.27.5`, double-build sha256 equality, `SHA256SUMS`, pure-Go Ed25519 `cmd/wfsign`) |

## Why the remaining rows are not green

Only two red rows remain; both are blocked on external evidence or an external publish action, not design gaps (see `../BACKFILL.md` `## External blockers`):

- **D5.4 (red, peak RSS ≤ reference)**: needs a reference harness binary measured in the same 50-turn scenario. The user explicitly excluded `claude` / `codex` / `pi-go` reference binaries; our own 50-turn memory test exists (`TestFiftyTurnMemoryBound`), and D5.3/D5.5 are green (`BF-D5.4`, `BF-1002-05`).
- **D9.5 (red, public benchmark on release)**: `scripts/release.sh` now generates and signs a reproducible benchmark artifact on every build (`BF-D9.4` green), but publishing a GitHub Release is an external action requiring user confirmation (`BF-D9.5`).

`0106` (13/13 wire fixtures + exotic adapters), `0501` (approval frontend), `0502` (Landlock + per-host seccomp), `0601` (7 hook event producers), `0204` (vector adapter), `0103` (Anthropic count_tokens via local gateway) all landed in this pass. The residual non-scorecard ACs (`BF-D1.4`, `BF-0207-TUI`) are tracked in `../BACKFILL.md` `## External blockers`; user-declined items (`BF-0103-CATALOG`, `BF-0201-COST`, `BF-REF-KEYS`) are recorded under `## Declined`.
