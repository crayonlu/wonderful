# 013 — Durable core and storage-first engine (SOTA decision)

Status: accepted · 2026-12-21 · supersedes the message-only `0105` sketch

## 1. Decision

SQLite is the primary backend. The engine is **storage-first**: every durable
fact is committed before it is observed, and the provider request is derived
from committed entries. This follows `pi-durable`'s mutation-line model
(`refs/pi/packages/durable/docs/spec.md:42`, `:94`) rather than a message log
with side-channel state.

The SOTA bar for this core is:

1. **Commit before continue.** No assistant message, tool result, or turn end
   is used by the next step until it is durable.
2. **One atomic mutation line.** Entries, documents, and submissions in one
   commit either all survive a crash or none do.
3. **Replay equals sent.** Provider requests are derived from committed entries;
   the derivation is deterministic and tested against the request actually sent.
4. **Resume from any crash point.** A torn turn is closed deterministically:
   missing tool results are synthesized as errors and a `turn_end` marker is
   appended; recovery is idempotent.
5. **Runtime state is first-class.** Model, effort, plan, todo, subagent, queue,
   and usage live in typed documents or task-owned conversations, not in
   process memory.
6. **Idempotent input.** A submission `requestID` survives restarts and never
   creates a second submission.

## 2. Record model

| Record | Mutability | Purpose |
|---|---|---|
| `Entry` | immutable | transcript fact: user, assistant+tool calls, tool result, turn end, system, reset, compaction |
| `Document` | mutable, typed, versioned | per-conversation state: `wf.agent`, `wf.live`, `wf.inbox`, `wf.usage`, custom (plan/todo) |
| `Submission` | status transitions | durable input with `requestID`, steer/follow-up queue |
| `Task` | state machine (next increment) | generation, tool, compaction, subagent; checkpoint per phase |

An `Entry` carries `Model []message.Message` — the exact canonical messages it
contributes. This is the mechanism that makes replay byte-identical; it is not
a second serialization of the transcript.

## 3. Commit points

```text
admit input          → entry(user) + submission(placed)
request prepared     → derive messages from entries
assistant received   → entry(assistant + tool calls)      [commit]
tool call intent     → (next increment: tool task)
tool results         → entry(tool results)                [commit]
answer received      → entry(assistant)                   [commit]
turn end             → entry(turn_end)                    [commit]
steer / follow-up    → submission(queued)                 [commit]
```

The engine's `TurnCtx.Log` seam (`wfcore.TurnLog`) implements this. When `Log`
is nil the legacy in-memory loop still runs, which keeps existing tests and
embedders working.

## 4. Recovery

`Session.Recover(conv)`:

- Finds the newest `turn_end`. A lone user entry after it is the next turn, not
  an interrupted one.
- If an assistant or tool result exists after the last `turn_end`, every tool
  call without a result receives an error result entry.
- A `turn_end{reason: interrupted, recovered: true}` entry is appended.
- Running recovery twice appends nothing.

On restart the engine calls `Recover` before deriving messages, so a process
killed anywhere in a turn resumes with a valid request.

## 5. Context derivation

- Entries are ordered by `Seq`; a `reset` entry clears the active range.
- Tool calls are emitted directly after their assistant message, with results in
  call order.
- A call without a result gets a synthesized error result.
- An orphan result is an error (`WF4002`), never silently dropped.
- `compaction` head handling lands with `0202`.

## 6. Storage

SQLite schema (v1):

| table | purpose |
|---|---|
| `wf_commits` | ordered audit index (record IDs); materialized tables are the source of truth |
| `wf_entries` | materialized entries, indexed by `(conv, seq, id)` |
| `wf_documents` | materialized documents, primary key `(conv, kind)` |
| `wf_submissions` | materialized submissions, indexed by `(conv, request_id)` |
| `wf_meta` | schema version, `seq`, `next_entry`, `next_submission` |

One transaction per commit spans the log row and all materialized rows. `WAL`
and `synchronous=NORMAL` are the defaults. `session.memory` implements the same
`Storage` interface for tests and ephemeral runs; `session.jsonl` remains a
future export backend.

## 7. SOTA comparison

| Criterion | pi-durable | dsh | cca | wonderful |
|---|---|---|---|---|
| Atomic multi-record commit | yes (spec §1) | log + flush | batched append | yes (`wf_commits` + tables) |
| Replay equals sent | yes (entries carry model messages) | deriveMessages | transcript filter | yes (entry `Model`, tested) |
| Crash recovery | tasks + restart limits | interrupted closers | resume | interrupted closers, idempotent |
| Runtime state | documents (`pi.agent`/`pi.live`) | seams | file state | documents (`wf.agent`, next `wf.live`) |
| Primary storage | SQLite/JSONL/IDB | custom | files | SQLite (WAL) |
| Engine task model | full task scheduler | seams | loop | next increment |

## 8. Acceptance criteria for this core

| AC | Test |
|---|---|
| AC-DUR-01 commit + reopen preserves entries/documents (SQLite) | `TestSQLiteReopenPreservesContextAndDocs` |
| AC-DUR-02 derived context equals the request actually sent | `TestEngineCommitBeforeContinue` |
| AC-DUR-03 missing tool result is synthesized; orphan result errors | `TestContextSynthesizesMissingResultAndReset` |
| AC-DUR-04 interrupted turn closes idempotently | `TestRecoverClosesInterruptedTurnIdempotently` |
| AC-DUR-05 submission requestID is idempotent | `TestSubmissionRequestIDIdempotent` |
| AC-DUR-06 agent model/effort persist and reach the provider | `TestEngineCommitBeforeContinue` |
| AC-DUR-07 reset clears the active context | `TestContextSynthesizesMissingResultAndReset` |

## 9. Multi-session throughput

A single SQLite file has one writer. wonderful therefore treats a **session**
as the isolation unit: `wfdurable.Manager` opens one database per session
(`<dir>/<session-id>.db`). Each session owns its mutation line, so N concurrent
sessions write to N files and do not contend on one SQLite write lock.

- `Manager.Open(id)` validates the id (`[A-Za-z0-9][A-Za-z0-9._-]{0,63}`),
  opens or reuses the session, and never lets two callers open the same file
  twice.
- `Manager.List()` lists `.db` files; `Manager.Close()` closes every session.
- `session.sqlite` provides both the root `*Session` and the `*Manager`, so a
  headless runner can open one session per conversation group.
- Within one session, commits are still serialized by design (one transcript,
  one ordering). Cross-session parallelism does not weaken that guarantee.

Measured on an Apple M5 with 3,000 commits (`tests/wfdurable/bench_test.go`,
SQLite WAL, `synchronous=NORMAL`):

| Workload | ns/op |
|---|---:|
| one session, sequential | ~44–49 µs |
| one session, 10 parallel committers | ~41–45 µs |
| 8 sessions, parallel committers | ~26–28 µs |

The remaining cost is per-file durability (fsync), not lock contention. Group
commit within one session is the next step if a single conversation needs more
burst throughput; it requires per-key publication gates (the pi-durable model).

## 10. Concurrency and race policy

- **One writer per Session.** `Commit` holds the mutation lock from ID
  assignment through storage acceptance; a failed commit applies nothing.
- **Recovery is a commit.** `Recover` inspects entries and appends the closing
  records inside the same lock, so N concurrent recoveries close a turn once.
- **Readers get snapshots.** `Context`, `Entries`, and `Document` copy what they
  return; no caller can mutate committed state.
- **One run per chain.** `engine.default` rejects a second concurrent `RunTurn`
  on the same chain with `WF9005`; `Steer`/`FollowUp`/`Interrupt` mutate only
  the per-chain state under its mutex.
- **Parallel tools** use `golang.org/x/sync/errgroup` with a bounded limit; each
  goroutine writes a distinct result slot, and results are read in call order.
- **CI runs `go test -race ./...`** (`.github/workflows/ci.yml`).

## 11. Next increments

The full multi-session throughput design (coordinator, group commit, incremental read path,
ownership, lifecycle, 13-PR plan) is in [`014-durable-multisession.md`](014-durable-multisession.md).

1. Group commit within one session (batch logical commits into one storage
   transaction) once a single conversation's burst rate matters.
2. `wf.live` document: run, generation partial, tool slots, failure reason.
3. Task records: tool/generation/compaction state machines, ownership, sleeps.
4. Migrate plan/todo/ask/subagent onto documents and tasks.
5. JSONL export backend and migration chain.
