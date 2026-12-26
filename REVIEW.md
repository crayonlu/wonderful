# Pre-release benchmark review: wonderful vs pi vs grok-build

Date: 2026-12-21
Scope: every capability board, compared against pi (`refs/pi/packages`) and
grok-build (`refs/grok-build/crates/common`). Borrow what is better; fix
immediately; never lower the SOTA bar.

Reference sizes (LOC, generated excluded):

| Repo | Relevant surface | LOC |
|---|---|---|
| wonderful | `internal/*` | ~36k + 24k tests |
| pi | agent 2.6k, ai 31.7k (13 api families), durable/harness ~10k, mcp+oauth 5.9k, schema 4.9k, codemode 4.3k, env 3.8k | ~110k |
| grok-build | computer-hub-sdk 20.6k, tool-protocol 10.4k, compaction 7.9k, tool-runtime 5.5k, computer-hub-core 4.6k | ~60k |

Method: read both references per board, read our implementation, judge on design
merits (correctness, capability ceiling, failure handling, evolvability) rather
than LOC. Every borrowed idea ships with a regression test.

## Status per board

| # | Board | wonderful | pi | grok-build | Verdict |
|---|---|---|---|---|---|
| 1 | provider adapters | 31 kinds via goai, kind table | 44 modules, per-family compat knobs | 3 typed backends | **fixed** (was 2 kinds) |
| 2 | tool protocol / schema | JSON Schema v6, repair, guard, progress + follow-ups | compat-schema + own compiler | typed tool-protocol, progress frames | **fixed** (progress, follow-ups, reminders) |
| 3 | agent loop | explicit states, steer/follow-up | agent-loop + truncation handling | interjection/delivery | **fixed** (truncation) |
| 4 | compaction | 4-tier + failure ladder + live-state reminder | head/edits rules | dedicated crate, 3 styles | competitive; borrowed the reminder sections |
| 5 | durable session | SQLite primary, task records, group commit | entry/document/task/submission | n/a | ours is competitive |
| 6 | MCP | client, headers, annotations, OAuth 2.1 | full OAuth 2.1 + stateless | mcp-adapter | **fixed** (headers, annotations, OAuth) |
| 7 | schema validation | jsonschema v6 | own compiler + checks | tool-types | ours delegates; fine |
| 8 | subagent | inproc + external runner | child conversations | hub sdk | competitive |
| 9 | sandbox / approval | Seatbelt + bwrap, policy | trust hooks | n/a | ours is ahead |
| 10 | code mode | `tool.codemode` on pure-Go goja | codemode 4.3k (QuickJS VM) | none | **fixed** |
| 11 | env / remote execution | local shell jobs + `env.ssh` remote shell | ssh / daemon / http env | computer-hub | **fixed** (ssh) |
| 12 | memory | markdown + FTS + proposals | n/a | n/a | ours is ahead |
| 13 | security / redaction | redact.default at every egress incl. the durable log | hooks trust | circuit breaker | **fixed** (log egress) |
| 14 | telemetry / tracing | sqlite spans + JSONL/OTLP export, no SDK | telemetry 1.6k | OTel donation, xai-tracing | **fixed** (local-first) |
| 15 | config / policy | 4 layers + managed pins | settings + hooks | n/a | ours is ahead |
| 16 | CLI / headless | `wf run` NDJSON, `wf op` | coding-agent | cli | competitive |

## Findings and actions

### F1 — only 2 of goai's 31 providers were configurable (P0, fixed)

`Configure` accepted `kind = "openai" | "anthropic"` and rejected everything
else with `WF2006`. goai ships native adapters for 31 vendors; pi exposes 44
provider modules; grok exposes 3 typed backends. A Google/Bedrock/xAI/Groq user
had to fake an OpenAI-compatible endpoint.

Fix: `internal/wfprovider/kinds.go` — a declarative kind table with per-kind
wire default, allowed wire families, accepted option keys, required options,
and a builder. Aliases (`gemini`, `aws-bedrock`, `azure-openai`,
`openai-compatible`) resolve. Unknown option keys and missing required options
are `WF2007` instead of silent no-ops. Golden `tests/testdata/provider-kinds.golden`
pins the set so adding a vendor is a deliberate diff.

Evidence: `TestProviderKindsGolden`, `TestEveryKindBuilds`,
`TestConfigureRegistersEverySimpleKind`, `TestDefaultWirePerKind`,
`TestKindAliasesResolve`, `TestMissingRequiredOptionWF2007`,
`TestUnknownOptionWF2007`, `TestWireMismatchWF2007`.

### F2 — truncated tool calls were executed (P0, fixed)

Neither our engine nor goai guards this: when the model hits its output limit
mid tool-call, the arguments are structurally incomplete. Repair could turn them
into a plausible-but-wrong payload, and a half-written `write` would be applied.

pi handles it explicitly (`failToolCallsFromTruncatedMessage`,
`refs/pi/packages/agent/src/agent-loop.ts:488`).

Fix: a truncated batch never reaches a tool. Each call gets a `WF3006` result
that tells the model to retry in smaller pieces, and the tool lifecycle is still
emitted for stream consumers. `TestTruncatedToolBatchFailsWithoutExecuting`.

### F3 — a truncated final answer looked like a normal stop (fixed)

If the answer ran out of output budget with no tool calls, we reported `stop` and
exit 0, so a script could not tell a half-written answer from a complete one.

Fix: `ExitTruncated` / `stop_reason = "truncated"` / exit code 4, with the
exhaustive stop-reason test forcing a deliberate decision.
`TestTruncatedAnswerExitsTruncated`.

### F4 — Anthropic conversation prefix was not cached (fixed)

goai caches the system prompt automatically, but per-message breakpoints are the
caller's job. Without them, every turn re-bills the whole history. pi marks the
last user/system message and the last tool
(`refs/pi/packages/ai/src/api/anthropic-messages.ts:1714`).

Fix: `applyCacheBreakpoints` marks the two most recent messages on the
`anthropic-messages` wire (the API allows four breakpoints per request).
`prompt_cache = "off"` disables it for gateways that reject `cache_control`.
Evidence: `TestAnthropicCacheBreakpointsEmitted` (asserts exactly two markers in
the outgoing JSON), `TestAnthropicCacheBreakpointsCanBeDisabled`.

### F5 — wire family options were implicit (fixed)

`WireOpenAIResponses` / `WireOpenAICodexResponses` relied on goai's provider
default instead of stating `useResponsesAPI`. Now explicit, so the wire family in
config matches the actual API.

### F6 — MCP HTTP only spoke a static bearer token (fixed)

`[[mcp.servers]]` accepted `bearer_env` and nothing else, so a server that wants
an API-key header or a tenant/trace header was unreachable. pi has a dedicated
`http-headers.ts`.

Fix: `Spec.Headers` (static, non-secret) and `Spec.HeaderEnv` (header name →
environment variable, read per request so rotation needs no config rewrite).
`headers = { ... }` / `header_env = { ... }` parse from `[[mcp.servers]]`; a
missing variable is `WF6600` naming it instead of an empty `Authorization`.
Evidence: `TestHeaderEnvReachesServer`, `TestHeaderEnvRotatesPerRequest`,
`TestHeaderEnvUnsetIsWF6600`, `TestStaticHeadersReachServer`,
`TestServerSpecParsesHeaders`, `TestServerSpecRejectsNonStringHeader`.

### F7 — post-compaction view forgot work in flight (fixed)

Our `<runtime-state>` block carried only compaction level, changed files and
recent failures. grok-build re-injects the active-agent sections after
compaction — running background tasks, TODO list, running subagents — because
that is precisely the state the model loses and then duplicates or never polls
(`refs/grok-build/crates/common/xai-grok-compaction/src/reminder.rs`).

Fix: `wfcore.RuntimeState` + `Compactor.SetRuntimeState`; `BuildRuntimeState`
renders `background_jobs_running`, `subagents_running`, `todos_open` only when
non-empty. `wf run` wires all three from the live services (shell job table,
plan todos, subagent runtime); `JobInfo` gained the command text so a reminder
says what is running instead of a bare id.
Evidence: `TestRuntimeStateIncludesLiveWork`, `TestRuntimeStateOmitsEmptySections`,
`TestCompactorImplementsRuntimeStateSeam`.

### F8 — long tools were a black box, and results could not carry follow-ups (fixed)

grok-build's tool protocol emits `tool_call_progress` frames mid-call and lets a
result carry `follow_ups` plus `reminders`
(`refs/grok-build/crates/common/xai-tool-protocol/src/frames.rs:116`). Ours had
none of the three: a long build produced nothing until it exited, and a tool
could not queue a message for the next request.

Fix: `wfcore.ToolProgress`/`ProgressSink` + `WithToolProgress`/`ReportToolProgress`
(pure ctx seam, no-op without a listener); the registry drives it through
`ExecuteBatchWithProgress` and the engine emits `ToolProgressed`
(`tool_progress` in `wf.event.v1`). `ToolResult` gained `FollowUps`, persisted in
the same durable entry as the results via `wfcore.FollowUpLogger` so replay
equals sent, and `Reminders`, appended to the model-visible content as
`[reminder] ...`. The shipped `run_shell` streams throttled `output_chunk`
frames (250 ms / 2 KB tail) from the collector.
Evidence: `TestToolProgressReachesSinkNotContext`,
`TestToolFollowUpsRideAfterResult`, `TestToolReminderAppendedToContent`,
`TestFollowUpsPersistWithResults`, `TestRunShellEmitsProgressFrames`,
`TestRunShellWithoutSinkStillRuns`.

### F9 — MCP tools ignored their own read-only annotation (fixed)

`tools/list` carries `annotations.readOnlyHint` / `destructiveHint`; pi and
grok-build both use them. We parsed neither, so every MCP tool was treated as
writable, and `ParallelSafety` claimed `ParallelSafe` for all of them — two
mutating calls against one server could run concurrently.

Fix: `wfcore.McpTool.ReadOnly` is set only when `readOnlyHint` is explicitly
true and `destructiveHint` is not; `mcpTool.IsReadOnly` returns it, and
`ParallelSafety` is `ParallelUnsafe` for unannotated remote tools.
Evidence: `TestReadOnlyHintClassification` (four cases through `NewPool` against
a real HTTP server).

### F10 — no OAuth, so authenticated MCP servers were unreachable (fixed)

`[[mcp.servers]]` could only send a static bearer token, so Linear, Sentry,
GitHub and every other OAuth-protected MCP server was unusable. pi ships a full
OAuth 2.1 client (`refs/pi/packages/mcp/src/oauth/*`).

Fix: `internal/wfoauth` — RFC 9728 protected-resource discovery with origin
fallback, RFC 8414 AS metadata, RFC 7591 dynamic registration, RFC 7636 PKCE
S256 (an AS without S256 is rejected rather than downgraded), a 127.0.0.1-only
callback with state validation, RFC 6749 §6 refresh that falls back to
re-authorization, and singleflight so concurrent callers share one flow. The
token blob lives in the credential store via `wfcore.CredentialWriter`; errors
carry only the stage and an HTTP status.
`wfmcp.ServerSpec.SpecWithStore` wires it to the existing `Spec.Auth` contract,
and `oauth = { credential = "..." }` is mutually exclusive with `bearer_env`.
Evidence: `TestOAuthAuthorizationCodeFlow`, `TestOAuthDynamicRegistration`,
`TestOAuthRefresh`, `TestOAuthRefreshFailureReauth`,
`TestOAuthConcurrentSingleFlight`, `TestOAuthDiscoveryFallback`,
`TestOAuthDiscoveryMissingEndpoints`, `TestOAuthManualCodeFallback`,
`TestOAuthErrorsDoNotLeakSecrets`, `TestMcpServerOAuthConfig`,
`TestMcpServerOAuthRejectsBearerCombination`.

### F11 — no code mode: every tool result had to enter the context (fixed)

pi's `codemode` lets the model write a short script that calls tools directly,
so a ten-file task costs one result instead of ten. We had no equivalent, so
every intermediate observation was paid for in the conversation.

Fix: `internal/wfcodemode` (issue `0310`) runs model-written JavaScript in a
pure-Go `goja` VM (keeps `CGO_ENABLED=0`). The script sees only `tools.*`,
`ALL_TOOLS`, `text`, `exit`, `store`/`load` — no `fetch`, timers, `process` or
`require`. Every nested call goes through `wfcore.ToolRegistry`, so guard,
approval, schema, redaction and shaping still apply; `codemode` itself is hidden
from the script so it cannot recurse. Timeout via `vm.Interrupt`, 24 KiB output
cap, `exit()` keeps prior output.
Evidence: `TestCodemodeNestedCallsStayOutOfContext` (10 nested calls → one tool
result in the next request), `TestNestedCallsProduceOneOutput`,
`TestCodemodeCannotRecurse`, `TestTimeoutInterruptsScript`,
`TestNestedToolErrorSurfaces`, `TestExitStopsEarly`,
`TestNoAmbientCapabilities`, `TestDashedToolAlias`.

### F12 — no way to run on another machine (fixed)

`tool.shell` was local-only, so a model asked to build on a build host had to
compose `ssh` itself — target, port, key and quoting all in model hands.

Fix: `internal/wfremote` + plugin `env.ssh` (issue `0311`). The target host comes
from config, never from the model; the command is passed as one argument to
`sh -lc` so the local shell never re-interprets it; an optional
`remote_wrapper` argv (bwrap/nsjail) is sent ahead of the shell. The local `ssh`
runs in its own process group so a deadline kills the group and `WaitDelay`
bounds the drain, which stops the "killed the parent, child holds the pipe"
false hang.
Evidence: `TestSSHArgvPinsBatchModeAndTarget`, `TestCommandIsNotSplitLocally`,
`TestWrapperPrefix`, `TestNonZeroExitIsError`, `TestTimeoutIsReported`,
`TestCwdIsQuoted`, `TestMissingTargetIsError`,
`TestOutputIncludesStdoutAndStderr`.

### F13 — no telemetry at all (fixed, local-first)

`0003` was specified but unimplemented, so there was no way to answer "which
tool is slow / how many cached tokens did this run bill". grok-build ships a
full OTel SDK plus config-gated content logging; pi ships contracts without a
store.

Fix: `internal/wftelemetry` records metadata only. `wfcore.TelemetrySink` has
three typed methods (`Tool`/`LLM`/`Turn`) and `Attr` has no free-text variant, so
a prompt or file body cannot be stored without changing the interface. The
SQLite store batches in a transaction, drops (and counts) when the queue is full
or the DB is closed, and never blocks the tool path (194 ns/op). Export is off by
default (`none`); `jsonl` writes schema attributes only; `OTLP` posts OTLP/HTTP
JSON built by a pure `OTelSpan` mapping, and `go.mod` stays free of the
OpenTelemetry SDK. The engine emits one tool span per execution, one llm span per
request and one turn span.
Evidence: `TestPromptTextCannotEnterTheStore`, `TestToolSpanDurationAndID`,
`TestEngineEmitsTelemetrySpans`, `TestCacheHitRatioExact`,
`TestQueueOverflowDropsAndCounts`, `TestClosedStoreIsFailOpen`,
`TestDefaultExporterIsNone`, `TestJSONLOnlySchemaAttrs`,
`TestOTLPMappingGolden`, `TestNoOtelSDKDependency`, `TestDisabledSinkIsNoop`,
`TestSummaryReportsCountsAndP95`, `BenchmarkEmit`.

### F14 — the durable log stored secrets verbatim (fixed)

Redaction covered tool results on their way to the model, but the transcript is
written before that: `RecordAssistant` persisted the assistant text and the raw
tool-call arguments, `RecordToolResults` the tool output, and `AppendUser` the
user prompt. A pasted key therefore sat in `compact.db` in plaintext — the
session file is the one artifact users copy around.

Fix: `Session.SetRedactor`, applied to every model message before `Append`
(assistant text, tool arguments, tool results, user text) and to the compaction
record (summary, runtime state and string details), which is the other way
model-produced prose reaches the database. `wf run` installs `redact.default` on
the session, so the bytes are redacted before they reach SQLite. Replay from a
redacted log sends placeholders, which is the correct trade: the real value must
be re-supplied through the credential store.

The handoff document is a second egress on a different path: `context.compact`
writes `handoff-<n>.md` straight to disk. Resolving the redactor eagerly in the
plugin's `Init` was a bug: the shipped graph initialises `context.compact`
(layer 9) before `redact.default` (layer 10), so the lookup returned nil and
identity was installed, leaving the file raw. The compactor now resolves the
choke point at write time (`SetRedactorResolver`); `TestGraphInstallsHandoffRedaction`
instantiates the real preset graph, asserts the choke point is installed and
drives a compaction to the file, and it fails if the eager lookup is restored.

Rather than patch each caller, the entry choke point sits in `Tx.Append` and
`Tx.PutDocument`: every model transcript goes through `redactMessages` and every
payload or document is walked for strings before it is marshalled. That covers
the custom appends that never touched `redactMessages` — team board events,
`wf op` arguments, rewind markers, recovery entries and plan/todo documents.

Both former exceptions are now closed (2026-12-26): `memory`'s model-originated
proposals pass through the redactor before `inbox.jsonl` is written
(`TestModelProposalRedactsSecretsBeforeDisk`, BF-0203-REDACT), and the continue
snapshot stores only request parameters via the normal redacting `PutDocument`,
rebuilding messages from the durable context (`TestSnapshotRoundtrip` and
`TestSnapshotRedactsStoredParameters`). `Tx.PutDocumentRaw` has been deleted so
no caller can bypass redaction again.

Evidence: `TestLogRedactsSecretsOnWrite`, `TestRecordCompactionIsRedacted` and
`TestEntryPayloadAndDocumentAreRedacted` (scan the whole session directory
including the WAL), `TestGraphInstallsHandoffRedaction` and
`TestGraphWithoutRedactorLeavesSummaryIntact` (real preset graph, positive and
negative control), `TestHandoffFileIsRedacted` (scans the handoff directory),
`TestRunRedactsPromptInSessionDB` (drives `wfrun.Run` end to end and scans the
session database; fails if the run.go wiring is removed).
`TestEntryPayloadAndDocumentAreRedacted` (payload + document path, nested maps
and slices).

## Confirming read (no defect found)

Boards rated competitive or ahead were read rather than rebuilt, per the plan's
non-goals: **5 durable session** (admission/publication split, incremental load,
`Recover` idempotence), **7 schema validation** (jsonschema v6 at the registry
choke point), **9 sandbox/approval** (Seatbelt+bwrap, fail-closed `WF6102`,
headless deny + allowlist), **12 memory** (SafeJoin, proposals, FTS rebuild),
**15 config/policy** (four layers, managed pins vs locks, project trust),
**16 CLI/headless** (three formats, exhaustive exit-code table). Two defects did
surface in boards I expected to be clean -- F14 (durable log redaction) and the
subagent panic leak -- and both are fixed with tests.

## Disposition

Every gap found in this review now has a named regression test in `tests/` (see
F1-F15). The remaining items are evidence or follow-ups this host cannot close,
each recorded in `BACKFILL.md` with a callback trigger rather than silently
dropped: `BF-0604-CLI` (`wf mcp auth`), `BF-0003-DOCTOR`, `BF-0003-SCHEMA`,
`BF-0003-RETENTION`, `BF-0103-LIVE13` (per-family fixtures), `BF-0106-EXOTIC`
(`google-interactions`, `pi-messages`), plus the pre-existing external-evidence
rows (reference binaries, provider keys, `claude`/`codex` live subagents).

## Round 2 — real-I/O boundary review (2026-12-25)

Method: the shipped code was driven through real boundaries rather than in-memory fakes:
a recording reverse proxy in front of scripted SSE servers (with a strict-server oracle
rejecting any illegal OpenAI message sequence), real stdio MCP subprocesses with byte-level
tee capture, SQLite close/reopen round-trips, the real `CGO_ENABLED=0` binary, and the
live qiniu endpoint behind a logging gateway. Every cited test lives under `tests/` and
drives the shipped entry point; the pre-fix failure was reproduced first for each fix.

| # | Board | Verdict | Defects fixed (test) |
|---|---|---|---|
| 1 | provider adapters / wire | **fixed** | F16, F17, F18 |
| 2 | tool protocol / schema | clean-with-evidence | parallel grouping + pairing + redaction on wire (`TestWireStrictProxyParallelResumeAndRedaction`), truncation not executed (`TestWireStrictProxyLengthTruncatedToolCallNotExecuted`), PreTool revalidation (`TestPreToolRewriteIsSchemaChecked`) |
| 3 | agent loop | **fixed** | F19 (observability), plus resume/malformed-stream recovery (`TestWireStrictProxyMalformedSSEThenCleanResume`, `TestWireStrictProxyInvalidToolArgsStillPair`) |
| 4 | compaction | **fixed** | F19, compaction under strict oracle (`TestWireStrictProxyCompactionKeepsToolPairing`) |
| 5 | durable session / replay | **fixed** | F20, F21, recovery ordering (`TestContextParallelBatchOrderAndPartialRecovery`) |
| 6 | MCP / OAuth | **fixed** | F22–F26, F32 |
| 7 | schema validation | clean-with-evidence | external `$ref` fails closed with zero network fetch (`TestExternalSchemaRefDoesNotFetchNetwork`), boolean/integer semantics (`TestBooleanAndIntegerSchemaSemantics`) |
| 8 | subagent / workflow / team / schedule / continue | **fixed** | F27, F28, F29 |
| 9 | sandbox / approval | clean-with-evidence | `tests/wfsandbox` + `wf run` sandbox e2e on both backends under `-race`; headless deny + allowlist (`TestE2ENoTtyDeniesWithoutAllowlist`, `TestE2ENoTtyAllowlistExecutes`) |
| 10 | code mode | clean-with-evidence | runaway loop interrupted, nested calls stop after return (`TestInfiniteScriptInterruptedAtTimeout`, `TestToolCallingLoopStopsAfterInterrupt`) |
| 11 | env / remote execution | clean-with-evidence | real fake-ssh argv contract (`tests/wfremote` under `-race`) |
| 12 | memory / skills / search | **fixed** | F30 |
| 13 | security / redaction | **fixed** | F21 (DB permissions), binary egress sweep (`TestBinaryStreamJSONIsDenseAndRedactedEverywhere`) |
| 14 | telemetry / tracing | clean-with-evidence | store-open failure is fail-open on the real binary (`TestBinaryTelemetryOpenFailureIsFailOpen`) |
| 15 | config / policy | clean-with-evidence | managed lock conflict blocks run with zero provider calls (`TestBinaryManagedLockConflictNeverCallsProvider`) |
| 16 | CLI / headless / control | **fixed** | F31, real `wf op serve` envelope contract (`TestOpServeSubprocessWireContract`) |

### New findings (F16–F32)

- **F16 — a stream without `finish_reason` was reported as a clean `stop`.** goai silently
  drops unparseable SSE `data:` frames and still emits a finish chunk with an empty reason;
  `mapStop("")` fell through to `end_turn`, so a corrupt or truncated stream looked like a
  successful empty answer (exit 0). Now the provider returns `WF2004` (`sse_incomplete`)
  when no `finish_reason` was ever observed. Tests: `TestBadSSEFramesYieldWF2004NotEmptyStop`,
  `TestStreamMissingFinishAfterTextIsIncomplete`.
- **F17 — typed provider errors lost their code.** `mapProviderError` rewrapped any error,
  so `WF2004` reached callers as `WF2002 provider_retry_exhausted`. It now returns an existing
  `*wfcore.WFError` unchanged. Same tests as F16.
- **F18 — malformed tool-call JSON became an empty `{}` call.** `ChunkToolCall` ignored the
  `json.Unmarshal` error, so `Arguments` was nil and `ToGoAIMessages` turned it into `{}`
  (a plausible no-argument call). The raw text is now preserved as a JSON string so registry
  repair or schema validation rejects/repairs it explicitly. Test:
  `TestMalformedToolArgsNotReplacedWithEmptyObject`.
- **F19 — compaction failures were invisible and a hook fired before durability.** The engine
  returned `msgs, nil` for every non-fatal compaction error, for a failed `RecordCompaction`,
  and fired `PostCompact` before the commit succeeded. Failures now emit an `ErrorEvent`
  (`WF9006` when untyped) on the agent sink and `PostCompact` fires only after the durable
  commit. Tests: `TestCompactionFallbackEmitsErrorEvent`,
  `TestRecordCompactionFailureNoPostCompactAndReported`.
- **F20 — parallel tool batches split into separate assistant turns after restart
  (replay ≠ sent).** `wfdurable.Normalize` interleaved `call1, result1, call2, result2`, which
  `ToGoAIMessages` rendered as `assistant(call1), tool(result1), assistant(call2), tool(result2)`.
  The live engine sends one assistant with both calls. `Normalize` now emits all calls of a
  group first, then their results in call order. Tests:
  `TestContextParallelBatchOrderAndPartialRecovery`,
  `TestResumeAfterParallelToolsKeepsGroupedAssistantOnWire`.
- **F21 — session SQLite databases were created 0644 (world-readable).** They hold prompts,
  tool outputs, and the unredacted resend snapshot, whose code comment assumed "the database
  file is 0600". All local SQLite stores (session, memory index, telemetry, usage ledger,
  session search) now pre-create and chmod the file to `0600` before `sql.Open` (so `-wal`/
  `-shm` inherit it) and tighten sidecars after WAL setup. Test:
  `TestSessionSQLiteFilesAre0600`.
- **F22 — `notifications/initialized` was sent with an id and awaited.** A spec-compliant MCP
  server never replies to a notification, and the old blocking `readLine` ignored context
  cancellation, so `Connect` hung past its deadline. Transports gained `Notify` (no id, no
  wait); a reader pump replaced the blocking read. Tests:
  `TestStdioHandshakeDoesNotBlockOnInitializedNotification`,
  `TestStdioWireCapturedFramingAndNotificationId` (asserts the notification frame has no `id`).
- **F23 — concurrent stdio MCP calls raced on one `bufio.Reader`.** Two goroutines reading the
  same pipe could consume and discard each other's responses. A single reader pump now routes
  responses by id to per-call buffered channels. Test:
  `TestStdioConcurrentCallsWithInterleavedNotifications`.
- **F24 — HTTP MCP transport used a hardcoded `id: 1`.** Responses were never id-matched, SSE
  bodies took the last `data:` frame (progress notifications won), empty 200 bodies were
  accepted as `{}`, and an oversized body was silently truncated at the byte limit. Requests
  now use unique ids, the matching response is selected from JSON or every SSE frame, and
  oversize/invalid envelopes fail with `WF6603`. Test:
  `TestHttpConnUsesUniqueIDsAndMatchesSSEResponse`.
- **F25 — MCP stdio `Close` killed only the direct child.** Grandchildren held pipes open and
  leaked. The child now runs in its own process group, `Close` kills the group, waits with a
  bound, and closes the pipes. Test: `TestStdioCloseReapsProcessGroupGrandchildren`.
- **F26 — JSON-RPC error responses triggered reconnect storms.** `-32601/-32602` replies were
  treated as transport failures and retried with backoff. They now surface as non-retryable
  `WF6606`, and `handshake` maps an initialize rejection to `WF6601`. Existing reconnect
  conformance tests still pass.
- **F27 — team board lost events and minted duplicate task ids across handles.** `Durable`
  drained its event queue before `Session.Commit`, so a failed commit dropped mutations while
  the in-memory board kept them; two handles on one session each started from a stale snapshot
  and both minted `task-1` (overwriting). Every mutation now rebuilds the board from the
  committed durable entries inside the session commit callback, applies the change, appends
  the events in the same transaction, and refreshes the existing `*Board` in place only after
  success. Tests: `TestTwoDurableHandlesShareIDsAndCASAcrossDurableLog`,
  `TestDurableCommitFailureDoesNotMutateMemoryBoard`.
- **F28 — replaying a board never advanced the id counter.** After any reload, `Create` minted
  `task-1` again and overwrote the replayed task. `Replay` now advances `next` past every
  `task-N` it sees. Test: `TestTwoDurableHandlesShareIDsAndCASAcrossDurableLog`.
- **F29 — scheduler state diverged on disk and drifted in time.** `Due` removed expired rules
  in memory without saving, so they reappeared after restart; `every N` intervals advanced
  from the late tick time, drifting on every delay. Expired removals are persisted and fixed
  intervals advance from the scheduled fire time, skipping missed slots. Tests:
  `TestExpiredRemovalPersistedAcrossReopen`, `TestEveryIntervalDoesNotDriftOnLateTicks`.
- **F30 — deleted/superseded memories stayed searchable and were injected into every prompt.**
  `MEMORY.md` keeps struck-through `~~…~~ (superseded/deleted)` lines as an audit trail, but
  those lines were indexed in FTS and included by `Entrypoint`. Only active lines are indexed
  and injected; the file keeps its audit history. Test:
  `TestMemorySearchReflectsAcceptedUpdateAndDelete`.
- **F31 — headless stream-json was not concurrency-safe and dropped the final text.**
  Parallel tool progress events call the writer from several goroutines, racing `seq` and
  interleaving JSON lines; `run_result` in `stream-json` omitted `text` (the `json` format
  included it). The writer is now mutex-protected and `run_result` carries `text`. Tests:
  `TestStreamJSONConcurrentOnAgentIsDenseAndValid`,
  `TestBinaryStreamJSONIsDenseAndRedactedEverywhere`.
- **F32 — MCP frame limit could be bypassed by one oversized line.** The old reader checked
  the limit only between reads, so a single 4 KiB line passed a 512-byte cap (it failed later
  only because the garbage was not JSON). The reader now checks the accumulated length against
  the limit for every read. Existing `TestTruncatedNDJSONWF6603` plus the shared framing
  helpers in `internal/wfwirecheck` cover the boundary.

### Deferred (in `BACKFILL.md`)

- `BF-0103-SSE-NOINDEX`: goai's openai-compat parser keys parallel tool calls by the optional
  SSE `index`; a gateway that omits `index` merges calls before our layer sees them.
- `BF-0603-STDERR`: MCP server stderr is discarded, so a server's own diagnostics never reach
  a failure message.

### Round 2 follow-up: goai fork and config layering (2026-12-25)

- **F33 — the policy stage's effective config silently dropped literal dotted plugin
  option keys.** `wfconfig.merge` stored keys through a dotted-path setter, so a file
  section written as `[plugins.options."core.telemetry"]` came out of the effective TOML
  as nested `[plugins.options.core.telemetry]`. Loaders that read `options[id]` literally
  (`wftelemetry`, `wfcodemode`) then saw no section, and `wf run` ran with defaults while
  `wf doctor` read the original file — the mismatch surfaced as "0 spans after a real run".
  `wfconfig.PluginOptionsFromTable` now resolves both spellings and both loaders use it.
  Tests: `TestPluginOptionsAcceptsLiteralAndNestedForms`,
  `TestDoctorCLIReportsTelemetrySpans`.
- **F34 — the forked goai rejected JSON tag names that Go 1.25+ accepts.** Upstream's own
  parity test (`TestSchemaFrom_EmbeddedJSONTags`) failed under Go 1.27 because goai's
  tag-name predicate rejected symbols (e.g. `json:"😀"`) that `encoding/json` now emits,
  which would desynchronise tool schemas from payloads. The fork mirrors the current
  stdlib rule (reject only names containing `\` or `"`). Test:
  `TestSchemaFrom_EmbeddedJSONTags` (goai).

### Fork maintenance note

`third_party/goai` is a MIT-licensed fork pinned with a `go.mod` `replace`, created because
two upstream limitations blocked this repository: parallel tool-call index handling (F/`BF-0103`)
and exotic wire families (`BF-0106`). CI runs the fork's own suite in a dedicated step;
`scripts/check-file-size.sh` and the `gofmt` gate exclude `third_party/` because that code is
upstream. `BF-0106` stays open: both wire shapes depend on SDK types not vendored in `refs/`
(`@google/genai` `Interactions.Step`, pi's `Context` blocks), so guessing them would produce a
plausible but wrong wire.
- **F35 — ACP per-session prompts were not ordered.** The server serialised prompts with a
  per-session mutex, so a later `session/prompt` could win the lock and run before the
  earlier one (CI reproduced `[B-start B-end A-start A-end]`). ACP requires arrival order:
  the reader loop now issues a ticket before spawning the goroutine and each prompt waits
  for its ticket via `sync.Cond`. Test: `TestSessionPromptsSerialize` (20× under `-race`).
