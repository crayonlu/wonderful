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

Two egresses are left open on purpose, both documented rather than silent:
`memory`'s `inbox.jsonl` holds text the user asked to remember, so redacting it
would corrupt user-authored knowledge (`BF-0203-REDACT`); and the continue
snapshot stores the exact outbound request so it can be redelivered, which a
redacted copy could not be — it bypasses this choke point through
`Tx.PutDocumentRaw` and lives in the 0600 session database
(`BF-0404-SNAPSHOT`).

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
