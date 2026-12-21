# 005 — Testing & verification strategy

Status: accepted · 2026-12-20

Verification is how we earn the word "SOTA". Every AC row maps to one of the layers below.

## The layers

| Layer | What it proves | Tooling | Speed |
|---|---|---|---|
| L1 Unit | Pure logic: invariants, parsers, token math, redaction | `go test ./...` | ms |
| L2 Conformance | A plugin impl satisfies its capability-interface contract | generic suite per interface | ms |
| L3 Integration | Engine + fake provider + real tools over a scripted conversation | `wf-testkit` fake SSE server | 100s ms |
| L4 E2E (binary) | Real `wf` binary, real process tree, PTY where interactive | `os/exec` + `pty` harness | seconds |
| L5 Golden / replay | Byte-for-byte determinism of sessions & rendered events | checked-in `testdata/` fixtures | seconds |
| L6 Fault injection | Failure ladders: 429/5xx/timeout/truncation/tool crash/OOM | injected provider + sandbox fakes | seconds |
| L7 Property | Ordering, pairing, no-orphan, prefix stability over random histories | `pgregory.net/rapid` | seconds |
| L8 Benchmark | Latency, throughput, token overhead, cold start | `testing.B` + scripted scenarios | minutes |

CI runs L1–L5 on every PR, L6–L7 on PRs touching runtime/context/tools, L8 nightly + on release.

Live smoke (opt-in): `tests/wfmessage/live_test.go` is env-gated by `WF_LIVE_BASE_URL`,
`WF_LIVE_API_KEY`, `WF_LIVE_MODEL` and runs against **only `qiniu/conatus-free`**. It proves the
Provider's `OnRequest` message list equals `message.Project()` output. It is skipped in CI.


## The fake provider (foundation of headless tests)

A local SSE server implementing OpenAI chat-completions and Anthropic Messages wire formats, driven
by a **script**: a list of expected requests and canned streamed responses (including tool calls,
malformed JSON, partial frames, 429/5xx, mid-stream disconnects). Tests assert on the *requests the
engine actually sent* — this is how we verify context correctness (compaction, replay, prefix
stability) without a real model.

This mirrors the approach proven in `~/Code/pi-go/docs/11-e2e-testing.md` (fake OpenAI SSE + strict
400-on-over-budget gateway) and Grok Build's PTY/terminal test corpus
(`refs/grok-build/crates/codegen/xai-*` test harnesses). The testkit lives in `internal/wftestkit` (issue `0901`): scripted fake provider for both wire
families, strict gateway, PTY binary runner, and replay fixtures under `tests/testdata/`.

## Headless contract verification (the primary surface)

Because wonderful is headless-first, the main verification is a **script harness**:

```sh
wf run --prompt "..." --output-format stream-json > run.ndjson
jq -e 'select(.type=="run_result") | .stop_reason=="stop"' run.ndjson
```

Assertions live in integration tests that:
1. Launch the real binary against the fake provider.
2. Capture the NDJSON event stream.
3. Assert event ordering, tool_call/result pairing, terminal `RunResult`, and exit code.
4. Replay the session log and assert the reconstructed messages equal what the fake provider recorded
   receiving — **the ground-truth test for context correctness.**

## Determinism & replay

A run is deterministic given: binary version, config, plugin graph, fake-provider script, and inputs.
The test replays the `SessionEvent` log and requires `replay(log).messages == recorded_requests`.
Any divergence is a `WF7xxx` bug. Sessions used as evidence are committed under `testdata/replays/`.

## Correctness properties (property tests)

- No orphan tool calls: for any generated tool-using history, every `ToolCall(id)` has exactly one
  `ToolResult(id)` in the projection.
- Prefix stability: for any history and any compaction trigger, `system` bytes are unchanged and the
  retained turns are a suffix of the original plus an inserted summary.
- Ordering: parallel tool results are re-ordered to match the call order before projection.
- Token accounting monotonicity and never exceeding the configured window after compaction.

## Fault injection

A wrapper provider/sandbox that can, per script: return 429 with `Retry-After`, 5xx, hang past the
idle timeout, truncate a JSON args string mid-frame, emit an invalid UTF-8 chunk, die mid-stream,
make a tool panic, make the shell command be killed, and make the disk full. Each plugin's failure
ladder has a test per injected fault.

## Benchmarks & reference comparison (how "beats" is proven)

`scripts/bench.sh` runs identical scripted scenarios against:
- `wf` (this repo, release build),
- `refs/grok-build` (built from source or released binary),
- `refs/pi` / Claude Code / Codex as available.

Metrics: cold-start latency, time-to-first-token, tokens overhead (system prompt + tool schemas),
context-compaction retained-fact recall (scripted probe questions scored), max concurrent subagents
before degradation, and peak RSS. Results are checked into `benchmarks/results/<date>-<sha>.json`
with machine description. The scorecard's "beats" rows cite these files.

## What we do NOT claim without evidence

- "Faster" without a `benchmarks/results/*.json` entry.
- "Better compaction" without the scripted recall score.
- "More reliable" without the fault-injection matrix passing at a stated rate.

## CI gates

`gofmt -l .` · `go vet ./...` · `go test -race ./...` (L1–L5) · `scripts/check-issues.sh`
(every issue has required sections + AC table) · `scripts/check-docs.sh` (link + citation lint:
every `refs/...:line` path exists at the pinned SHA) · coverage ratchet on `wf-core`.
