# 014 — Durable multi-session execution and throughput

Status: accepted · 2026-12-21 · design reviewed to 0 open issues · core implemented

Full reviewed design: [`design/durable-multisession-full.md`](design/durable-multisession-full.md)
(capacity math, crash matrix, schema, API, alternatives, 13-PR plan).

## 1. Problem

`internal/wfdurable` gives every session one mutation line and one SQLite file. That is correct,
but the measured baseline shows the limit clearly:

| Workload (M5, 3,000 commits) | ns/op |
|---|---:|
| one session, sequential | ~44–49 µs |
| one session, 10 parallel committers | ~41–45 µs |
| 8 sessions, parallel | ~26–28 µs |

Eight sessions are only ~1.7× one session. File sharding removes lock contention; a shared storage
stack (fsync, connection, CPU) still saturates. The design must address throughput **without**
weakening replay-equals-sent, crash recovery, or one ordered transcript per session.

## 2. Goals and non-goals

Goals: many concurrent sessions (target 1,000 resident), p99 commit latency for resident sessions,
bounded memory/FDs, multi-process safety, explicit durability levels, operability and repair.

Non-goals for v1: multi-host writes, a shared "hub" database by default, automatic history pruning,
UI/TUI. Postgres is deferred with explicit triggers.

## 3. Decisions

| # | Decision |
|---|---|
| KD-1 | Keep one logical mutation line per `Session`; move only the storage write off it. Concurrency comes from many sessions. |
| KD-2 | File-per-session is the isolation unit; a coordinator worker pool is the cross-session throughput unit; group commit is for multi-conversation files and bursts. |
| KD-3 | `Commit` returns after durable **and** published. Deferred commits are opt-in and only for `latest`-history documents. |
| KD-4 | No per-key gate graph. A reservation view (published state + `pendingReq`, both `view`-guarded) satisfies reads under the line. `Recover` is a line-held `CommitSync` routed through the same coordinator with `WaitSync`; the hot path stays off the line. |
| KD-5 | Materialized tables are the source of truth; `wf_commits` is an ordered audit index. |
| KD-6 | `synchronous=NORMAL` by default (survives `kill -9`); `FULL` is opt-in for power-loss guarantees. |
| KD-7 | `flock` is the authoritative ownership mechanism; a catalog lease is operator metadata only. |
| KD-8 | Read path is incremental: per-conversation index, `(conv, convSeq)` cache, 512-entry tail, `context_floor` from the newest reset, shared immutable view. |
| KD-9 | Schema v1 is additive; v2 only for `auto_vacuum`/compression with an explicit `VACUUM` migration. |
| KD-10 | Postgres/shared DB deferred with triggers; no multi-host writes in v1. |
| KD-11 | Retention is an explicit `prune` action; compaction only moves `context_floor`. |
| KD-12 | Redaction is injected (`WithRedactor`) in `Tx.Append`/`PutDocument` before serialization. |
| KD-13 | `Commit` reserves `Seq`/IDs at admission and burns them on failure; gaps are tolerated. |

## 4. Write path

```text
Acquire (queue capacity, off the line)
  → line.Lock
  → guards: closed? ctx?
  → reserve Seq/IDs
  → fn(tx)
  → recordReservedReqs (view)
  → coord.Enqueue (non-blocking)
  → line.Unlock
  → coord.Wait(ctx, job)        // Commit
     or coord.WaitSync(job)     // CommitSync (Recover, line held)
```

- Admission capacity is the only backpressure point. A background caller rejected by a full queue
  gets `WF7012 commit_queue_full` and reserves nothing; an interactive caller waits.
- A second conversation on the same file can run `fn` and join the same `CommitBatch` while the
  first batch is in flight. A one-conversation session has batch size 1 by construction; its
  throughput comes from the worker pool, not batching.
- Publication takes `view` in `Seq` order, clears `pendingReq`, and never takes `line`.
- `Recover` is the one line-held write: `CommitSync` shares `Commit`'s guards and enqueues through
  the same coordinator, then `WaitSync` ignores `ctx` and returns only after publication (bounded
  by `maxBatchWrite`, 30 s; timeout fails the session with `WF7002`). This makes N concurrent
  recoveries close a turn exactly once, even if one is cancelled.

## 5. Read path and memory

- Append-only per-conversation index replaces the per-call `sort.Slice` in `context.go`.
- `Context` is cached by `(conv, convSeq)`; it returns a shared immutable view.
- `Load` is incremental: tail (512 entries) + documents/submissions/meta; older entries page on
  demand. `Load()` stays as a full-load wrapper.
- `maxOpenSessions = 1,000`; tracked vs resident. At 1,000 resident: ~1.5 GB RSS, ~4,000 FDs,
  `ulimit -n >= 8192`. The commit p99 applies to resident sessions; parked sessions pay the
  cold-open SLO. Interactive/attached sessions are exempt from idle unload.

## 6. Ownership, durability, lifecycle

- `flock` on the session file; second writer gets `WF7004 session_locked`; read-only handles
  co-exist. Network filesystems are refused before open (`WF7014`).
- Crash matrix covers every boundary (admission, batch in flight, after store, after publish,
  compaction, prune, fork). Quarantine/repair are explicit operator paths.
- Checksums are recorded per record; `0` means unverified (pre-checksum sessions).
- WAL checkpointing, `auto_vacuum` (v2), `prune` (archive then delete), `VACUUM INTO` backup.
- Redaction runs before serialization; spill files are already redacted.

## 7. Error codes

`WF7000` closed · `WF7001` replay graph · `WF7002` storage failure · `WF7003` invalid record ·
`WF7004` session locked · `WF7005` disk full · `WF7006` quarantined · `WF7007` commit outcome
unknown · `WF7008` cross-host write · `WF7009` pruned history · `WF7010` schema ahead ·
`WF7011` checksum mismatch · `WF7012` commit queue full · `WF7013` batch refused ·
`WF7014` unsupported filesystem.

## 8. PR plan

| # | PR |
|---|---|
| 1 | Read-path index + context cache |
| 2 | Incremental load, paging, idle unload, FD cap |
| 3 | Commit coordinator + `CommitBatch` (line held) + metrics shim |
| 4 | Storage off the line + reservation view + `CommitSync` |
| 5 | Deferred commits + `Flush` |
| 6 | Durability knobs + lifecycle pragmas |
| 7 | Catalog (local per host) + `WF7010` |
| 8 | Ownership (`flock`) + read-only handles + FD/lease budget |
| 9 | Failure semantics + quarantine/repair |
| 10 | Checksums + compression (v2 migration) |
| 11 | Export/prune/backup (+ B8 boundary) |
| 12 | Fork + conversation records |
| 13 | CLI + control ops + observability (single SOTA-verified gate) |

PRs 1–2 are pure read-path wins with no format change. PRs 3–5 are the write-path core. PRs 6–12
are operator/robustness surfaces. PR 13 is the only one that marks a scorecard criterion green.

## 9. Implementation status

Done (2026-12-21):

- Per-conversation append-only index and `Context` cache (PR 1).
- Incremental `Load` (512-entry tail per conversation, extended back to the newest reset),
  `EntriesPage`/`EntriesBefore` paging, `context_floor` = newest reset, and idle unload with
  `Manager` attach/detach/pin and `maxOpenSessions` eviction (PR 2).
- Process-wide `Coordinator`: bounded admission (`Acquire`/`Release`), non-blocking
  `Enqueue`, per-store FIFO batches, `Wait` / `WaitSync`, `CommitBatch` for Memory and
  SQLite (PR 3–4).
- Admission/publication split: `Seq` and IDs reserved under the line; the line is released
  before the durability wait; publication applies entries/documents/submissions under `view`.
- Reservation view: `pendingReq` makes `Admit` idempotent across unpublished commits and is
  cleared at publication.
- `CommitSync` for `Recover`: same coordinator, `WaitSync` with the line held, so N concurrent
  recoveries close a turn once.
- `WF7007 commit_outcome_unknown`, `WF7012 commit_queue_full`; `Close` waits for in-flight
  commits.
- Deferred commits (`CommitWith` + `PersistDeferred`, `Flush`, `WithinMS`) for `wf.live`
  streaming progress; non-document commits fall back to immediate (PR 5).
- `internal/wftask`: durable task records (`generation`/`tool`/`compaction`/`subagent`,
  phase/checkpoint/status, owner abort cascade) and the `wf.live` document (run, generation
  partial, tool slots, compactions, failure). Wired into `engine.default` through
  `wfcore.TurnLive` + `wftask.Observer`: generation/tool tasks and live updates are
  produced per step.

Not yet: engine wiring of `wf.live`/tasks, metrics exporter, catalog, `flock` ownership,
checksums/compression, prune/backup, fork, CLI.

## 10. Confidence

The write path, ownership, read model, and crash matrix are **SOTA-design**, source-backed by
pi-durable (`docs/spec.md` §1/§4/§5, `group-commit.md`), DeepSeek Harness persistence, and the
Claude Code session analysis. The group-commit throughput gain is a **projection** until the
benchmark matrix lands in `benchmarks/results/`.
