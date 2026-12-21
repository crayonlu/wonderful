# wf — Durable Multi-Session Execution and Throughput

| Field | Value |
|---|---|
| Document | Design: durable multi-session execution, read model, and throughput |
| Author | _TBD (owner review)_ |
| Date | 2026-12-21 |
| Status | Draft |
| Scope | `internal/wfdurable`, `internal/wfsession`, `internal/wfengine` seam, `cmd/wf`, `tests/wfdurable` |
| Confidence | **SOTA-design** for the write path, ownership, and read model (source-backed by pi-durable, DeepSeek Harness, and Claude Code analysis). **Not SOTA-verified**: the group-commit throughput claim below is a design projection until the benchmark matrix in §10.5 lands in `benchmarks/results/`. |
| Supersedes | Supersedes the multi-session note in `docs/013-durable-engine.md` §9–§11 and leaves its §1–§8 invariants unchanged. The normative deltas land in `docs/014` (see Placement). |
| Normative specs | `docs/009-engineering-standards.md`, `docs/011-scope-and-boundaries.md`, `docs/013-durable-engine.md`, `issues/0105-core-durable.md` |
| Placement | Pre-development design artifact in the review directory, outside the repo tree; `scripts/check-file-size.sh` does not apply to it. On acceptance, the normative deltas move to a new `docs/014-durable-multisession.md` (≤300 lines) and the long analysis stays in `issues/0105` or a `docs/adr/` record. It does **not** extend `docs/013` in place; `docs/013` (174 lines) is too small to absorb this. |

---

## 1. Overview

`wonderful` already has a correct storage-first core: one mutation line per `Session`, an
atomic commit spanning immutable `Entry`, typed `Document`, and durable `Submission`, deterministic
context derivation, and idempotent crash recovery (`internal/wfdurable`, `docs/013`). What it does
not yet have is a designed answer for **many sessions executing at once**: today a `Manager` opens
one SQLite file per session and each `Session` holds one mutex and one connection for the whole
storage round-trip (`internal/wfdurable/session.go:132`, `sqlite.go:43`). Sharding by file removed
write-lock contention, but every session still pays a full transaction per commit and the read path
re-sorts and re-derives the entire history on every turn (`context.go:118`).

This document designs the complete answer, not a patch. It makes five structural changes:

1. **Separate logical admission from physical publication.** The mutation line still runs one
   callback at a time and reserves `Seq`/IDs in order, but a process-wide `CommitCoordinator`
   batches the commits of each session file into one SQLite transaction, signals durability
   receipts, and publishes in `Seq` order. This is pi-durable's mutation-line/group-commit split
   (`refs/pi/packages/durable/docs/spec.md:82`, `:1876`, `group-commit.md:16`). The batching unit
   is the file; for one-conversation sessions the worker pool, not batching, is the throughput lever
   (§5.2.7).
2. **Make the read path incremental.** Replace the per-call `sort.Slice` and full-table `Load` with
   a per-conversation ordered index, a `(conv, convSeq)` context cache, a bounded in-memory tail, and
   paged reads of older entries.
3. **Add a session catalog and write ownership.** A low-write, host-local `catalog.db` lists
   sessions, sizes, status, and owner; `flock` is authoritative for write ownership, and the
   catalog lease is operator metadata (DeepSeek Harness's single-writer handle,
   `refs/deepseek-harness/docs/subsystems/persistence.md:13`).
4. **Make durability an explicit, documented level.** `synchronous=OFF|NORMAL|FULL`, WAL
   checkpoint policy, `journal_size_limit`, `auto_vacuum`, integrity checks, checksums, and a
   migration chain replace today's implicit "WAL + NORMAL".
5. **Design lifecycle and failure semantics end to end**: retention, export, backup, prune,
   quarantine, repair, disk-full, and a crash matrix with a test per boundary.

The recommendation is **file-per-session SQLite with a process-wide worker pool, per-file group
commit, and an incremental read model** for v1. A single shared database and a Postgres backend are
analysed, given explicit triggers, and deferred. The measured single-session rate (~20k commits/s)
is far above the ~1k commits/s a 1,000-session load offers, so steady-state throughput is not the
risk; the real risks are **tail latency under burst** and **memory/FD growth on long or many
sessions**, which §4.5 and §5.3 address directly.

---

## 2. Background & Motivation

### 2.1 Current implementation (verified)

| Concern | Code | Behaviour |
|---|---|---|
| Mutation line | `internal/wfdurable/session.go:12`, `:15` | `Session` owns one mutation line; `Session.mu` serializes every commit |
| Commit | `internal/wfdurable/session.go:132` | Holds `mu` from ID assignment through `store.Commit`; applies to memory only after storage accepts |
| Seq/ID minting | `internal/wfdurable/session.go:88`, `:118`, `:140` | `Append`/`Admit` mint from the live `nextEnt`/`nextSub`; `Commit` computes `seq = s.seq + 1` **before** `fn`, but the counters advance only after `store.Commit` succeeds (`:155`–`:157`) |
| Atomic batch | `internal/wfdurable/sqlite.go:184` | One `BEGIN…COMMIT` writes `wf_commits`, `wf_entries`, `wf_documents`, `wf_submissions`, `wf_meta` |
| Backend | `internal/wfdurable/sqlite.go:38`, `:43` | `modernc.org/sqlite`, `SetMaxOpenConns(1)`, WAL, `synchronous=NORMAL`, `busy_timeout=5000` |
| Load | `internal/wfdurable/sqlite.go:80` | Full scan of all three materialized tables on open |
| Context | `internal/wfdurable/context.go:15` | Rebuilds the full message list every call |
| Ordering | `internal/wfdurable/context.go:118` | `sort.Slice` over **all** entries on every `Context`, `Entries`, `Recover`, `NextGeneration` |
| Multi-session | `internal/wfdurable/manager.go:51` | One SQLite file per session; `List` is a directory scan (`manager.go:75`) |
| Engine seam | `internal/wfengine/engine.go:218`, `:254` | `RunTurn` → `Recover` → derive → commit assistant (`:300`) → commit tool results (`:334`) → commit turn end (`:267`), each before continuing |
| Session plugin | `internal/wfsession/sqlite.go:120` | `session.sqlite` provides `*Manager` + root `*Session` |

Two facts matter for the design:

- **The engine already produces a sequential commit stream per conversation.** `RunTurn` awaits
  `RecordAssistant` (`engine.go:300`), `RecordToolResults` (`:334`), and `RecordTurnEnd`
  (`:267`) before proceeding. There is never more than one in-flight commit per conversation.
- **Seq and record IDs are minted early but advanced late.** `Commit` sets `tx.seq = s.seq + 1`
  (`session.go:140`) but `s.seq`/`s.nextEnt`/`s.nextSub` only advance after `store.Commit` returns
  (`session.go:155`–`:157`). Any design that admits two commits before either is published must
  move that advancement to admission; §5.2.2 does exactly that.
- **The storage call is synchronous on the mutation line.** A second conversation on the same
  `Session` object (subagent, taskboard) cannot even *build* its commit while the first is writing.
  That is the head-of-line blocking the owner is reacting to.

### 2.2 Measured baseline

`tests/wfdurable/bench_test.go` on an Apple M5 (10 cores, 16 GB, APFS), 3,000 commits, WAL,
`synchronous=NORMAL`, tiny `user` payload:

| Workload | ns/op | commits/s | Interpretation |
|---|---:|---:|---|
| One session, sequential | 44–49 µs | 20.4–22.7k | per-commit latency dominates |
| One session, 10 parallel committers | 41–45 µs | 22.2–24.4k | the mutation line serializes; no gain |
| Eight sessions, parallel | 26–28 µs | **35.7–38.5k aggregate** (≈4.5–4.8k/s per session) | shared storage stack saturates |

Scaling from one to eight sessions is **≈1.7×**, not 8×. The per-session rate *falls* as sessions
are added. This is the empirical proof that **file sharding is necessary but not sufficient**: it
removes the `Session.mu` and SQLite write-lock contention, then the bottleneck moves to the shared
storage stack (WAL writes, checkpoint, pure-Go SQLite statement cost, allocator/GC). With
`synchronous=NORMAL` there is no per-commit `fsync`; the 26–49 µs is transaction and statement work.
Under `synchronous=FULL` the cost would be dominated by `fsync` and the saturation point would be
far lower.

> Note: the checked-in benchmark uses a ~20-byte payload. Real entries carry tool results capped at
> 24 KB head/tail (`docs/006` D3.2) and assistant text. The benchmark matrix in §10.5 adds
> 1 KB / 24 KB / 256 KB payloads; the numbers above are a lower bound on real per-commit cost.

### 2.3 The owner's concern, restated precisely

> "吞吐优化 设想多个session在对话 单写不太合适" — the design still has one writer per session and one
> mutex/connection per session; a comprehensive SOTA answer is needed for many concurrent sessions.

Three distinct problems hide in that sentence, and they need different fixes:

1. **Logical serialization** (one callback at a time per `Session`) — correct and must stay; it is
   what makes replay deterministic.
2. **Physical serialization** (one transaction + one storage round-trip per logical commit, held
   under the same mutex) — this is the throughput ceiling and must be lifted.
3. **Contention on shared resources** (device, WAL, checkpoint, Go allocator) — bounded by
   batching, worker-pool sizing, and the read-path rewrite, not by adding more files.

A fourth, unstated problem is the one that actually hurts long sessions: **the read path is O(n log
n) per turn and O(n) in memory per open session**, so a 100k-entry session re-sorts 100k entries on
every `Context()` call.

### 2.4 What the references do

| Reference | Mechanism | What wonderful should take | What to reject |
|---|---|---|---|
| pi-durable (`refs/pi/packages/durable/docs/spec.md:44`, `:82`, `:1876`) | One mutation line; callbacks run one at a time; storage overlaps the line; per-key publication gates; outcomes fenced in line order; `MAX_OUTSTANDING=256` (`:1904`) | Logical admission under the line + storage off the line + ordered publication + bounded outstanding jobs | Full per-key gate graph is more machinery than wonderful needs while each conversation has one writer; the reservation view replaces it (§5.2.5) |
| pi-durable `group-commit.md:9`–`:18` | Batch every commit admitted while one write is in flight into one `Storage.commit()` | One SQLite transaction per batch, per-commit `Seq`, ordered receipts | The 256-job bound is a count, not bytes; wonderful must also bound bytes (§5.2.6) |
| pi-durable `spec.md:2019` | Deferred commits: cheap-to-lose progress (streamed partials) published before durable, bounded by `withinMs` | Deferred `wf.live` commits only | Never defer entries, documents that drive context, or submissions |
| DeepSeek Harness `persistence.md:69`, `:82` | `append` is best-effort; `flush` is the durability barrier; a torn physical tail is never returned | Separate "admitted" from "durable"; `Session.Flush`; prefix reads | Best-effort append for the transcript: wonderful's `Commit` must be durable on return (commit-before-continue) |
| DeepSeek Harness `persistence.md:13` | Single-writer ownership: a second `open(id,'write')` rejects; readers coexist | `flock` + lease; read-only handles | — |
| DeepSeek Harness `persistence.md:57`, `:108` | Contiguous prefix reads; `interruptedTurnClosers` written under write ownership | Keep `Recover`; add prefix/pagination reads | — |
| Claude Code analysis `04i:141`, `:154`, `:439` | Batched `drainWriteQueue`; `0600/0700`; 64 KB head/tail "lite" read for listing | Batch writes; secure modes; catalog lite reads | JSONL as primary store (no transactional multi-record commit) |

### 2.5 Honest assessment

- **Already SOTA by design:** atomic multi-record commit, replay-equals-sent, idempotent recovery
  (including 32-way concurrent `Recover` closing a turn once — unconditional, because `CommitSync`
  waits for publication via `WaitSync` regardless of its context, `TestConcurrentRecoverClosesTurnOnce`),
  and one writer per transcript. These match pi-durable's
  invariants and are tested (`tests/wfdurable/durable_test.go`, `concurrency_test.go`).
- **Not yet SOTA:** group commit, incremental read model, ownership lease, catalog, durability
  levels, lifecycle, and failure semantics. This document specifies them.
- **Deferred and explicitly out of scope for v1:** multi-host Postgres, at-rest encryption,
  cross-session distributed transactions. §8 gives the triggers.

---

## 3. Goals & Non-Goals

### Goals

1. **Correctness is unchanged.** Every invariant in `docs/013` §1 holds: commit-before-continue, one
   atomic mutation line, replay equals sent, resume from any crash point, runtime state is
   first-class, idempotent input.
2. **Sustain ≥ 1,000 concurrent sessions per process** (tracked; ≤ 1,000 resident) with p99 commit
   latency ≤ 5 ms for resident sessions and a bounded cold-open cost for parked ones; memory and FDs
   stay within the §4.5 budget at the 1,000-resident cap.
3. **Raise the commit ceiling** by overlapping I/O across files (worker pool) and batching within a
   file: one storage transaction per batch, one `fsync` per batch at `synchronous=FULL`, receipts
   delivered in `Seq` order.
4. **Make multi-process safe:** a second writer is refused with a coded error; readers are allowed;
   a crashed owner's `flock` is released by the kernel and recovery is idempotent.
5. **Make durability a documented knob** with a crash matrix and a test per boundary.
6. **Bound long-session cost:** context derivation and open time are O(active tail), not O(history).
7. **Provide the lifecycle and operator surface**: list, show, resume, fork, export, prune, check,
   repair, delete, status.
8. **Stay within the engineering budget:** ≤ 600 lines/file, tests in `tests/`, no new dependency
   without an ADR, no hand-written concurrency/storage primitives beyond what the standard library
   and `modernc.org/sqlite` provide.

### Non-Goals (v1)

- **No Postgres / remote backend.** The `Storage` interface is the seam; a backend is a later
  issue. Local-first is the product position (`docs/011`).
- **No multi-host writes to one session.** One host owns a session; a shared NFS mount is
  explicitly unsupported and detected.
- **No at-rest encryption in the DB.** Rely on OS full-disk encryption (FileVault/LUKS) and
   `0600`/`0700`. Application-layer field encryption is deferred.
- **No UI/TUI.** Out of scope per `docs/011`; the event/control contracts remain the only surface.
- **No distributed transactions across sessions.** Cross-session consistency is eventual through the
  catalog; the taskboard (0405) is authoritative in its root session.
- **No change to the provider or tool layers.**

---

## 4. Workload Model and SLOs

### 4.1 Workload parameters

| Parameter | Value used for sizing | Source / rationale |
|---|---|---|
| Concurrent sessions per process | 1,000 tracked; ≤ 1,000 resident (`maxOpenSessions`); 100 typical; 10,000 ceiling | headless server / batch evaluation; see §4.5 |
| Provider round-trip per turn | p50 2 s, p95 15 s, p99 60 s | external model latency dominates |
| Tool time per turn | 10 ms – 2 min | `docs/006` D3.2 |
| Commits per turn `C` | 4–6 typical (`2×rounds + 2`), 22 at 10 tool rounds, 50 worst | engine commits assistant + results + turn end |
| Commit payload | 0.5–30 KB typical; 256 KB worst (large tool result before spill) | `docs/006` D3.2, 0308 |
| Read:write ratio | 1 context derivation per turn : 4–6 commits | engine loop |
| Entry growth | ~5 entries/turn × 10 turns/day = 50/day; 18k/year | long-running sessions |
| Turn wall time `L` | 5 s p50, 30 s p95 | 2 s model + tools |

### 4.2 Capacity math

Offered commit rate for `N` sessions:

```
λ(N) = N × C / L
```

The measured single-session rate is ~20–22k commits/s (§2.2). That is the relevant yardstick: the
demand from `N` sessions is small relative to what one session already sustains, and the 8-session
aggregate is only 1.7× the single-session rate (sublinear), so it is **not** a scalable ceiling. The
honest model is `min(N × r_session, C_stack(payload))`, where `r_session ≈ 20k/s` and `C_stack` is
the payload-dependent saturation point that must be measured at 64 and 256 sessions (§10.5).

| N sessions | C | L | λ (commits/s) | λ / single-session rate | Basis |
|---:|---:|---:|---:|---:|---|
| 10 | 5 | 5 s | 10 | 0.05% | measured regime |
| 100 | 5 | 5 s | 100 | 0.5% | measured regime |
| 1,000 | 5 | 5 s | 1,000 | 5% | design target |
| 5,000 | 5 | 5 s | 5,000 | 25% | extrapolated |
| 10,000 | 5 | 5 s | 10,000 | 50% | extrapolated |

Burst scenarios:

| Burst | Rate | vs single-session rate | Mitigation |
|---|---:|---:|---|
| Recovery storm: 1,000 sessions replay + 5 commits in 5 s | 1,000/s | 5% | idempotent `Recover`; admission semaphore |
| Streaming partials at 10 Hz × 1,000 sessions (deferred `wf.live`) | 10,000/s | 50% | deferred commit + `withinMs` coalescing; off by default |
| Parallel-tool burst in one session (10 results in one commit) | 1 commit | negligible | one commit already batches results |
| `synchronous=FULL` at 1,000 sessions | device `fsync` bound | — | group commit amortizes where batch > 1; measure at FULL |

**Conclusion:** demand at 1,000 sessions is ~5% of a single session's measured rate, so steady-state
throughput is not the risk. The design's job is (a) keep p99 bounded under bursts, (b) let many
files be written without head-of-line blocking (the worker pool), (c) make `synchronous=FULL`
viable where it is required, and (d) keep memory and FDs bounded as sessions grow. Rows above 1,000
are **extrapolated** and must be confirmed by the 64/256-session matrix before they are cited.

### 4.3 SLO table

| Metric | p50 | p95 | p99 | p99.9 | Notes |
|---|---:|---:|---:|---:|---|
| `Commit` latency (NORMAL, ≤24 KB) | ≤ 200 µs | ≤ 1 ms | ≤ 5 ms | ≤ 50 ms | measured 27–49 µs unloaded |
| `Commit` latency (FULL, batched) | ≤ 2 ms | ≤ 10 ms | ≤ 50 ms | ≤ 200 ms | one `fsync` per batch |
| Context derivation, 1k-entry tail | ≤ 1 ms | ≤ 5 ms | ≤ 20 ms | — | cached; O(tail); includes the immutable view |
| Context derivation, 100k entries | ≤ 20 ms | ≤ 100 ms | ≤ 300 ms | — | paged tail + reset floor |
| Cold open, 1k entries | ≤ 10 ms | ≤ 20 ms | ≤ 50 ms | — | incremental load |
| Cold open, 100k entries | ≤ 100 ms | ≤ 300 ms | ≤ 1 s | — | tail load; full scan only on `check` |
| Recovery after `kill -9` | 1 turn | 1 turn | 1 turn | — | idempotent; no data loss at NORMAL |
| `Commit` latency, **resident** session (NORMAL, ≤24 KB) | ≤ 200 µs | ≤ 1 ms | ≤ 5 ms | ≤ 50 ms | measured 27–49 µs unloaded |
| `Commit` latency, **parked→resident** (cold open first) | — | — | ≤ cold-open SLO | — | pays §4.3 cold open; see §4.5 |
| Peak RSS, 1,000 **resident** sessions | ≤ 1.5 GB | — | — | — | 1,000 × 512 × ~3 KB; §4.5 |
| Peak RSS, 1,000 **tracked** (mostly parked) | ≤ 200 MB | — | — | — | idle sessions unloaded; §4.5 |
| Peak RSS, 1 active 50-turn session | ≤ reference | — | — | — | `docs/006` D5.4 |

"Resident" = open `sql.DB` + in-memory tail (≤ `maxOpenSessions`, §4.5). "Tracked" = known to the
Manager; parked sessions are tracked but not resident.

### 4.4 Storage footprint

| Object | Size | Basis |
|---|---:|---|
| Entry row (text) | 0.5–2 KB | assistant/user text |
| Entry row (tool result) | up to 24 KB | head/tail spill cap |
| Document row | 0.2–8 KB | `wf.agent`, `wf.live`, plan/todo |
| Submission row | 0.2–4 KB | input text |
| Per-session DB, 1k entries | 1–10 MB | mix |
| Per-session DB, 18k entries/year | 20–200 MB | heavy use |
| Catalog row | ~0.5 KB | metadata |
| WAL (bounded) | ≤ 64 MB | `journal_size_limit` |

Retention is therefore a first-class requirement for long-lived sessions (§5.5.3): without it a
year of heavy use is hundreds of MB per session, and `Open`/`Context` degrade.

### 4.5 Memory and file-descriptor budget

The 1,000-session goal is only credible with explicit unloading and FD accounting. The key
distinction is **tracked** vs **resident**:

- A session is **tracked** when the `Manager` knows it (catalog row, id). It can always be reopened.
- A session is **resident** when it has an open `sql.DB` and an in-memory tail; only a resident
  session can commit at the tight p99 latency, because a parked session must cold-open first (§4.3).

**Regimes.** `maxOpenSessions` (default **1,000**, matching the SLO) bounds the resident set. A session
that is tracked but idle for longer than `contextRetentionMs` (default 10 min) is **unloaded**: its tail
and `ConversationIndex` are dropped and its `sql.DB` is closed (FDs freed); it stays tracked and
cold-opens on its next commit. So the resident set is bounded by `min(maxOpenSessions, sessions active
within the retention window)`, not by the total tracked count.

**Bytes per in-memory entry.** An `Entry` is a struct plus its `Model []message.Message` and `Data`
blobs. Planning figures for Go heap:

| Entry kind | Heap |
|---|---:|
| user / assistant text (1–2 KB) | ~2–3 KB |
| tool result (24 KB cap) | up to ~24 KB |
| document (`wf.agent`, `wf.live`) | 0.2–8 KB |

Use **~3 KB/entry** as the blended planning figure for a coding session.

**Memory at the cap (1,000 resident).** 1,000 × 512 entries × ~3 KB ≈ **1.5 GB** resident — this is the
real cost of the 1,000-active SLO and it is stated, not hidden. Idle unloading keeps the resident set
far below the tracked count for batch fleets where most sessions are parked; an interactive fleet that
keeps all 1,000 resident pays the 1.5 GB. On a 16 GB host that is ~9% of RAM. Lowering `tailEntries`
or `maxOpenSessions` trades SLO headroom for memory.

**File descriptors.** Each resident session holds one `sql.DB` connection plus `-wal`, `-shm`, and the
`.db.lock` file: **~4 FDs/resident session**. At the 1,000 cap that is **~4,000 FDs**, so the process
requires `ulimit -n` ≥ 8192 (documented; the default soft limit is 256 on macOS and 1024 on Linux).
`wf session status --json` reports `open_sessions`, `resident_sessions`, `fd_count`, and `rss_bytes` so
the cap and the ulimit can be tuned against the real host. Read-only handles share the cap.

**SLO split (see §4.3).** The p99 ≤ 5 ms **commit** SLO applies to *resident* sessions. A parked
session's next commit pays the **cold-open** SLO (§4.3: 10 ms at 1k entries, up to 1 s at 100k); that is
the correct latency for a batch/background transition and is why `WF7012` and the priority classes
(§5.2.8) exist. Interactive sessions are exempt from idle-unload (§4.6), so their commit p99 is the
tight one.

**Measurement required:** the PR that lands the FD budget (PR 8) must measure 1,000 concurrently
resident sessions and report FDs/RSS, and must assert the documented `ulimit -n` is sufficient or fail
loudly.

### 4.6 Idle unload and interactive sessions

Idle unload exists to bound the resident set for headless/batch fleets, where most sessions are parked
between long gaps. It must **not** penalize an interactive session whose human is thinking between
turns.

- **Interactive sessions stay resident.** A session with an attached client (an active `wf run`
  invocation, a connected `wf.control.v1` subscriber, or an explicitly pinned session) is exempt from
  `contextRetentionMs` unload for the life of the attachment. Its commit p99 stays the tight §4.3
  value.
- **Headless/batch sessions unload.** A session with no attached client and no turn activity for
  `contextRetentionMs` is parked (tail + DB dropped). Its next commit pays the cold-open SLO (§4.3).
- **Attachment is explicit.** `Manager.Open`/`OpenRead` mark a session attached; `Close`/detach clears
  it. The catalog records `attached` so `wf session show` can explain why a session is resident.
- **Pinning is the fallback.** `wf session pin <id>` (and `pinned = true` in config) keeps a session
  resident regardless of attachment, for long-running batch jobs that must not cold-open.

This resolves the "10-minute think time" regression: an interactive turn sequence never crosses the
unload boundary because the attachment holds the session resident; only detached sessions are
reclaimed. The resident cap (§4.5) still applies: if attachments exceed `maxOpenSessions`, the
least-recently-active *unattached* session is parked first, and an attached session is never evicted
while the process is under the cap.

---

## 5. Proposed Design

### 5.1 Architecture at a glance

```mermaid
flowchart TB
  subgraph Frontends
    CLI[wf CLI / headless]
    SDK[JSON-RPC SDK / ACP]
    CTL[control ops<br/>0701 / 0004]
  end

  subgraph Engine
    ENG[engine.default<br/>RunTurn]
  end

  subgraph Process["Process (one Manager)"]
    COORD[CommitCoordinator<br/>pool + batch + publish]
    POOL[Worker pool<br/>per-store single writer]
  end

  subgraph DurableCore["wfdurable (kernel)"]
    SES1[Session A<br/>line + view]
    SES2[Session B<br/>line + view]
    TX[Tx<br/>entries/docs/subs]
    IDX[ConversationIndex<br/>ordered per conv]
    CTX[ContextCache<br/>keyed by conv+convSeq]
    REG[RecordStore<br/>Memory | SQLite]
  end

  subgraph Storage
    CAT[(catalog.db<br/>local per host)]
    S1[(sA.db WAL)]
    S2[(sB.db WAL)]
    SN[(sN.db WAL)]
  end

  CLI --> ENG
  SDK --> ENG
  CTL --> SES1
  ENG -->|TurnLog| SES1
  ENG -->|TurnLog| SES2
  SES1 --> TX
  SES2 --> TX
  TX --> IDX
  IDX --> CTX
  SES1 --> COORD
  SES2 --> COORD
  COORD --> POOL
  POOL --> REG
  REG --> S1
  REG --> S2
  REG --> SN
  SES1 -.->|list / owner metadata| CAT
```

**Layering rule (unchanged):** `wfdurable` depends on `wfcore` and `wfcore/message` only; the
`session.sqlite` plugin wires it into the graph. The coordinator is internal to `wfdurable`; the
engine never sees it.

### 5.2 Write path: mutation line, group commit, publication

#### 5.2.1 Two phases, one contract

A logical commit has two phases that are currently fused: **admission** (fix the logical identity and
order) and **publication** (make it durable and visible). The mutation line owns admission; the
coordinator owns publication.

```mermaid
sequenceDiagram
  participant Caller
  participant Line as Session line (mutex)
  participant Coord as CommitCoordinator (per Manager)
  participant Store as SQLiteStorage
  participant View as Published view (RWMutex)

  Caller->>Line: Commit(ctx, fn)
  Line->>Line: reserve Seq + base Entry/Submission IDs<br/>(advance counters under the line)
  Line->>Line: run fn → build Commit{reserved IDs}
  Line->>Line: enqueue in Seq order
  Line-->>Caller: release line (admission done)
  Coord->>Store: CommitBatch([c1..ck]) (off the line)
  Store->>Store: BEGIN; apply; COMMIT
  Store-->>Coord: durable receipts (in Seq order)
  Coord->>View: publish(c1) → append entries/index, update cache
  Coord->>View: publish(c2) …
  Coord-->>Caller: done(c1), done(c2) …
  Note over Caller: Commit returns only after<br/>its commit is durable AND published
```

The public contract is unchanged: **`Commit` returns only after the commit is durable and visible.**
What changes is that admission and publication are separate steps, so other commits can be admitted
while one batch is being stored.

#### 5.2.2 Seq and ID reservation (the admission invariant)

The current code mints IDs from the live counters (`session.go:88`, `:118`) and advances them only
after the storage call (`:155`–`:157`). With storage off the line, two commits admitted before
either is published would read the same counters and mint identical `Seq`/`EntryID`/`SubmissionID`.
The design therefore moves the advancement to admission:

```go
func (s *Session) Commit(ctx context.Context, fn func(*Tx) error, opts ...CommitOptions) (Seq, error) {
    // 0. Reserve admission capacity BEFORE the line. Backpressure is applied
    //    here, never under s.line (§5.2.8): a background caller is rejected
    //    with WF7012 when the queue is full; an interactive caller waits for
    //    capacity or ctx. Nothing is reserved yet, so a rejection costs no Seq.
    if err := s.coord.Acquire(ctx, s.prio); err != nil {
        return 0, err
    }

    s.line.Lock()

    if s.closed {
        s.line.Unlock()
        s.coord.Release()
        return 0, &wfcore.WFError{Code: wfcore.WF7000, Op: "session_closed", Msg: "session is closed"}
    }
    if err := ctx.Err(); err != nil {
        s.line.Unlock()
        s.coord.Release()
        return 0, err
    }

    // 1. Reserve identity under the line. No I/O, no waits.
    seq := s.seq + 1
    entBase := s.nextEnt // Append id = entBase + len(tx.entries) + 1
    subBase := s.nextSub // Admit id = subBase + len(tx.subs) + 1
    tx := &Tx{s: s, seq: seq, entBase: entBase, subBase: subBase}

    // 2. The callback sees the reservation view (§5.2.5), never a stale
    //    published-only view.
    fnErr := fn(tx)
    if fnErr != nil {
        s.line.Unlock()
        s.coord.Release() // no job: return the token
        return 0, fnErr
    }
    if tx.empty() {
        s.line.Unlock()
        s.coord.Release()
        return s.seq, nil
    }

    // 3. Commit the reservation: counters advance now, not at publication, and
    //    reserved request IDs enter pendingReq under view (line → view).
    s.seq = seq
    s.nextEnt = entBase + EntryID(len(tx.entries))
    s.nextSub = subBase + SubmissionID(len(tx.subs))
    s.recordReservedReqs(tx) // pendingReq under view; cleared at publication (§5.2.3)

    // 4. Enqueue and RELEASE THE LINE. Enqueue cannot block: the caller holds a
    //    capacity token, so c.in always has room (§5.2.4).
    job := s.coord.Enqueue(s.store, &Commit{
        Seq: seq, Entries: tx.entries, Documents: tx.docs, Submissions: tx.subs,
    }, s.prio)
    s.line.Unlock()

    // 5. Wait for durability + publication OFF the line. The coordinator returns
    //    the job's capacity token when it publishes or fails it.
    return seq, s.coord.Wait(ctx, job)
}
```

**`CommitSync`: the rare line-held variant used by `Recover`.** `Recover` is the only callback that
must *observe* an earlier recovery's closing records before deciding whether to append. The async
`Commit` releases the line before publication, so two concurrent `Recover` calls could both see an
interrupted transcript and append a second `turn_end` (the coordinator's batch window, ~1 ms, is far
longer than the line hand-off). `Recover` therefore uses `CommitSync`, which routes through the same
coordinator as `Commit` but holds the line across the durability wait until its commit is written and
published:

```go
func (s *Session) CommitSync(ctx context.Context, fn func(*Tx) error) (Seq, error) {
    // CommitSync is the line-held variant used by Recover. It takes the SAME
    // path as Commit — Acquire → line → guards → reserve → fn → record →
    // Enqueue → Wait — and differs only in that it holds s.line across the
    // Wait. Routing it through the coordinator (never a direct
    // store.CommitBatch) is what upholds the per-store single-writer invariant
    // (§5.2.4): its job contends for the same inflight slot as any in-flight
    // async batch on the same store.
    if err := s.coord.Acquire(ctx, s.prio); err != nil {
        return 0, err
    }
    s.line.Lock()
    defer s.line.Unlock()

    if s.closed {
        s.coord.Release()
        return 0, &wfcore.WFError{Code: wfcore.WF7000, Op: "session_closed", Msg: "session is closed"}
    }
    if err := ctx.Err(); err != nil {
        s.coord.Release()
        return 0, err
    }

    seq := s.seq + 1
    entBase := s.nextEnt
    subBase := s.nextSub
    tx := &Tx{s: s, seq: seq, entBase: entBase, subBase: subBase}
    if err := fn(tx); err != nil {
        s.coord.Release()
        return 0, err // nothing reserved
    }
    if tx.empty() {
        s.coord.Release()
        return s.seq, nil
    }
    s.seq = seq
    s.nextEnt = entBase + EntryID(len(tx.entries))
    s.nextSub = subBase + SubmissionID(len(tx.subs))
    s.recordReservedReqs(tx) // pendingReq under view; cleared at publication (§5.2.3)

    // Enqueue under the line and wait WITH the line held. The coordinator worker
    // owns the per-store inflight slot, so this write cannot overlap an in-flight
    // async batch on the same store. WaitSync ignores ctx on purpose: returning on
    // cancellation would release the line before publication and let a later
    // Recover append a second turn_end. It returns only after the commit is
    // durable AND published (bounded by maxBatchWrite, §5.2.8), so a later
    // Recover (which needs the line) observes the closing records — N recoveries
    // close a turn once (docs/013 §10). The worker returns the capacity token, so
    // there is no Release after the wait.
    job := s.coord.Enqueue(s.store, &Commit{
        Seq: seq, Entries: tx.entries, Documents: tx.docs, Submissions: tx.subs,
    }, s.prio)
    return seq, s.coord.WaitSync(job)
}
```

`CommitSync` shares `Commit`'s admission code and its guards (the `s.closed` → `WF7000` and
`ctx.Err()` checks after `line.Lock()`, and the `recordReservedReqs` call that moves reserved
request IDs into `pendingReq`), so `Recover` behaves like any other commit on a closed, cancelled,
or `Admit`-using callback. The one difference is the wait: `CommitSync` enqueues through the same
coordinator and blocks on **`WaitSync`** — not `Wait` — **while holding the line**. `WaitSync` ignores
the caller's `ctx` on purpose: `Commit` can return `WF7007` on cancellation because it released the
line first, but `CommitSync` must not, because releasing the line before publication would let a
later `Recover` read the unpublished transcript and append a second `turn_end`. The wait is still
bounded by the per-batch write deadline `maxBatchWrite` (30 s, §5.2.8); a timeout fails the session
with `WF7002`, so a stuck storage cannot hold the line forever. Routing it through the coordinator's
per-store drain and `inflight` slot (§5.2.4) means an in-flight async batch on the same store is never
overlapped by this write — the "single-writer per store" invariant holds for `Recover` too, and
publication is the worker's ordinary ordered `view` update (not a second publication path). Because
the line is held across the durability wait, it can be held across a connection wait or a
`SQLITE_BUSY` retry (§5.6.4); that is acceptable because `CommitSync` is one commit, rare (once per
turn), and the hot path (`Commit`) still keeps storage off the line. The cost is one small write (a
few closing records) per turn, negligible against the turn duration. Same-conversation overlap of
`CommitSync` and an async `Commit` is unsupported and never occurs: the engine awaits each commit
before starting the next (`§2.1`), so the out-of-order-index hazard does not arise. A `ctx`
cancelled before the reservation is still refused at admission (§5.2.2 guards); cancellation after
enqueue does not short-circuit the wait, so the close is always durable and published before the
line is released.

Reservation consequences:

- **`Seq` and IDs are burned on a failed or refused commit.** A storage error after admission
  leaves a gap. `Load` already takes `MAX(...)` from `wf_meta` (`sqlite.go:238`–`:251`), so a gap is
  invisible; `Context` orders by `Seq` and never assumes contiguity.
- **A callback error or an empty commit burns nothing.** The counters were never advanced and the
  capacity token is returned, so the next commit reuses the same reserved range cleanly.
- **`Append` mints from `tx.entBase`, not the live counter** — the change the current code needs
  (`session.go:88`). `Admit` mints from `tx.subBase`.
- **Reserved request IDs enter `pendingReq` only after `fn` succeeds** (`recordReservedReqs`, under
  `view` while still under `line`), so a failed `fn` records nothing; publication clears them
  (§5.2.3).
- **Publication order equals reservation order** because enqueue happens under the line and the
  coordinator drains each store FIFO.
- **The line is released before the storage wait** on the hot path (`Commit`), which is what makes
  the reservation view real: a second conversation on the same file can acquire the line, run `fn`,
  and enqueue while the first batch is still in flight (§5.2.5, §5.2.7). `CommitSync` is the
  deliberate exception — it keeps the line through the wait so `Recover` can observe its own close
  (§5.2.2).
- **Tests:** admit two commits without waiting and assert distinct, increasing `Seq`/IDs; fail the
  second and assert a gap that `Load` tolerates; a `-race` test that conversation B's `fn` runs
  while conversation A's batch is in flight (the §5.2.7 batch-size-2 case); a `-race` test that
  `Context` never observes a duplicate or out-of-order `Seq`; a submission admitted with a request
  ID, published, then re-admitted with the same ID returns the existing submission and leaves
  `pendingReq` empty (no leak).

#### 5.2.3 Locking discipline (why there is no deadlock)

Two locks, in one order:

| Lock | Guards | Taken by | Rule |
|---|---|---|---|
| `line sync.Mutex` | admission order; reservation counters `seq`/`nextEnt`/`nextSub`; `closed` | `Commit` (reserve + `fn` + record + enqueue), `CommitSync` (reserve + `fn` + record + enqueue + `WaitSync`, line held across the wait), `Seq()`, `Close` | `Commit` releases the line before `Wait`; `CommitSync` is the one line-held write — it holds the line across `WaitSync`, which ignores its context and returns only after publication, so a later `Recover` observes the close (rare, §5.2.2) |
| `view sync.RWMutex` | published `entries`, `ConversationIndex`, `docs`, `subs`, `byReq`; `pendingReq` (reserved, unpublished); context cache | `Commit`/`Admit` (write, for `pendingReq`), publication by the coordinator worker — for both `Commit` and `CommitSync` (write, drains `pendingReq` → `byReq`), `Context`/`Entries`/`Document`/`Agent`/`Submissions` (read) | never takes `line` |

Order is `line → view` only where both are needed: admission takes `line`, then `view` when it
records a reserved request ID; publication takes `view` only. The coordinator's job queue (`c.in`) is
drained by `run()` off the session line — it is not a session lock and is never "popped" under
`line`. Publication **never** takes `line`, and `fn` **never** waits on the publication signal. That
rules out the deadlock:

- `fn` runs under `line` and does only CPU work plus reads/writes of the reservation view (`view`).
  It never blocks on I/O and never waits on the publication signal; it may briefly contend on `view`
  (which publication holds only for the copy-out), but publication never takes `line`, so no cycle
  exists. (`CommitSync`'s durability wait happens *after* `fn`, still under `line`; the worker it
  waits for needs only `view`, so holding `line` across that wait adds no cycle.)
- Publication takes `view` only; it does not wait for `line`.
- `Commit` releases `line` before waiting on `done`; `CommitSync` deliberately does not — it waits on
  `done` with `line` held via `WaitSync` (which ignores `ctx` and is bounded only by `maxBatchWrite`),
  which is safe because the worker that fulfils `done` publishes under `view` only and never needs
  `line`.

**`pendingReq` lifecycle (no leak, no ambiguity).** `tx.Admit` runs inside `fn` under `line`; it
takes `view` to read `byReq` and `pendingReq` for dedup and records a new submission in `tx`.
`Commit` **and** `CommitSync`, after `fn` succeeds and before releasing `line`, record the reserved
request IDs in `pendingReq` under `view` (step 3 of §5.2.2), so a failed `fn` inserts nothing.
Publication takes `view` and, in one critical section, deletes each request ID from `pendingReq` and
inserts the submission into `byReq`; the coordinator worker performs it for both `Commit` and
`CommitSync`. There is therefore never a window where neither map holds the request ID, the entry is
removed exactly once, and publication needs no `line`. (The `line → view` hand-off is taken only by
admission, which records `pendingReq`; the worker's publication never enters it.)

A gate that waited *inside* `fn` while holding `line` would deadlock against publication, so this
design has **no gate waits at all** (§5.2.5).

Readers are allowed to be one commit stale (published prefix); they take `view.RLock` and alias
immutable data. `Context` is invalidated at publication, so a reader that arrives after a commit
sees it.

#### 5.2.4 The coordinator (one per Manager, shared by all sessions)

The coordinator is **process-wide**, created by `OpenManager` and closed by `Manager.Close`. It is
not per-`Session`: `workers`, `maxInFlight`, and per-store batching only make sense when several
stores share one pool.

- **Per-store serialization:** the coordinator keeps `inflight map[BatchStorage]bool`. A store
  with a write in flight is never handed to a second worker, so a session file stays single-writer.
  Every write takes this slot — the async `Commit` path and `CommitSync` alike (§5.2.2) — so a
  `Recover` on conversation X cannot overlap an in-flight async batch for conversation Y on the same
  store. Connection-level `SetMaxOpenConns(1)` (`sqlite.go:43`) is then a redundant safety net, not
  the mechanism that upholds the invariant. Stores are sharded across `workers` (default
  `min(GOMAXPROCS, 8)`).
- **Batch unit:** one `CommitBatch` call per store per drain. A batch contains every commit that
  store had pending at drain time; for a one-conversation session that is one commit (§5.2.7).
- **Bound:** `maxInFlight` (default 4,096 commits) and `maxInFlightBytes` (default 256 MB) across
  all sessions; `maxOutstanding` (default 256) per session.

```go
// internal/wfdurable/coordinator.go
type Coordinator struct {
    in            chan *job             // bounded by maxInFlight
    sem           chan struct{}         // capacity tokens; cap(sem) == cap(in)
    batchWindow   time.Duration         // 0 → 1 ms
    maxBatch      int                   // 0 → 256
    maxBatchWrite time.Duration         // 0 → 30 s; bounds a single write and the WaitSync wait
    workers       int                   // 0 → min(GOMAXPROCS, 8)
    inflight      map[BatchStorage]bool // per-store single writer
    metrics       Metrics
}

type job struct {
    store  BatchStorage
    commit *Commit
    done   chan error
    prio   Priority // interactive | normal | background
    seq    Seq
}

// Acquire reserves admission capacity BEFORE the mutation line is taken. It is
// the only backpressure point and it never holds s.line (§5.2.8).
func (c *Coordinator) Acquire(ctx context.Context, p Priority) error {
    if p == Background {
        select {
        case c.sem <- struct{}{}:
            return nil
        default:
            c.metrics.commitQueueFull(p)
            return wfErr(wfcore.WF7012, "commit_queue_full",
                "background commit rejected: admission queue is full")
        }
    }
    select {
    case c.sem <- struct{}{}:
        return nil
    case <-ctx.Done():
        return ctx.Err() // nothing reserved: a clean admission failure
    }
}

// Release returns a token when no job was created (fn error, empty commit). A
// job's token is returned by the worker at publication or failure.
func (c *Coordinator) Release() { <-c.sem }

// Enqueue hands the job to the drain loop. The caller holds a capacity token,
// so the send cannot block, and it never waits on publication.
func (c *Coordinator) Enqueue(st BatchStorage, cm *Commit, p Priority) *job {
    j := &job{store: st, commit: cm, done: make(chan error, 1), prio: p, seq: cm.Seq}
    c.in <- j // guaranteed room: every job in c.in or in flight holds a token
    return j
}

// Wait blocks until the job is durable and published, or ctx fires. It is the
// hot-path wait: Commit calls it with the mutation line released (§5.2.2 step 5).
// CommitSync does NOT use Wait — it uses WaitSync, which holds the line across
// the wait. In either case the worker that fulfils done takes only view, never
// line, so a line-held wait cannot deadlock.
func (c *Coordinator) Wait(ctx context.Context, j *job) error {
    select {
    case err := <-j.done:
        return err
    case <-ctx.Done():
        return errCommitOutcomeUnknown // §5.2.9
    }
}

// WaitSync blocks unconditionally until the job is durable and published. It is
// the CommitSync/Recover variant: the mutation line is held across the wait, so
// returning on caller cancellation would release the line before publication and
// let a later Recover read the unpublished transcript and append a second
// turn_end. Ignoring ctx is deliberate; the wait is still bounded by the
// per-batch write deadline maxBatchWrite (§5.2.8), and a timeout fails the
// session (WF7002) rather than hanging.
func (c *Coordinator) WaitSync(j *job) error {
    select {
    case err := <-j.done:
        return err
    case <-time.After(c.maxBatchWrite):
        c.metrics.batchWriteTimeout()
        return wfErr(wfcore.WF7002, "storage_failure",
            "commit did not complete within maxBatchWrite")
    }
}
```

`Acquire` is the only place backpressure is applied, and it runs **before** `s.line`, so a full queue
never blocks the mutation line. A background caller that finds the queue full gets
`WF7012 commit_queue_full` immediately and nothing is reserved (no `Seq` gap); an interactive caller
waits for capacity or `ctx`. `Enqueue` cannot block because `cap(c.sem) == cap(c.in)` and every job
in `c.in` or in flight holds a token; the worker returns the token when it publishes or fails the
job. Draining groups by store and dispatches one batch per store to a worker:

```go
func (c *Coordinator) run() {
    for {
        first := <-c.in
        batch := []*job{first}
        deadline := time.Now().Add(c.batchWindow)
        for len(batch) < c.maxBatch {
            select {
            case j := <-c.in:
                batch = append(batch, j)
            case <-time.After(time.Until(deadline)):
                goto flush
            }
        }
    flush:
        for store, jobs := range groupByStore(batch) {
            c.dispatch(store, jobs) // worker holds the per-store slot until publish
        }
    }
}
```

#### 5.2.5 No per-key gates: the reservation view replaces them

pi-durable releases the line at admission and prevents a callback from observing an unpublished
write with per-key gates (`spec.md:1886`–`:1899`). wonderful does not need the gate graph because
its callbacks read only a few mutable things; all of them are satisfied by the **reservation view**
under the line, except `Recover`, which is a line-held synchronous commit (§5.2.2):

| Read in a `Tx` callback | State it needs | Resolution |
|---|---|---|
| `tx.Append` | the next `EntryID` | `tx.entBase` captured at reservation; no read-back (§5.2.2) |
| `tx.PutDocument` | a document by key | last writer in `Seq` order wins; no read-modify-write |
| `tx.Admit` | duplicate `requestID` | check published `byReq` **and** `pendingReq` (reserved, not yet published), both under `view` (§5.2.3) |
| `Session.Recover` | `orderedEntries(conv)` | run as a **line-held synchronous commit** (`CommitSync`, §5.2.2): it inspects the published entries, appends the closing records, and enqueues through the **same coordinator** as `Commit`, waiting for durability + publication via `WaitSync` (which ignores `ctx`) while holding the line — so a concurrent `Recover` observes the close **unconditionally** *and* the per-store single-writer invariant still holds. It is rare (once per turn), so holding the line through the wait is negligible. |
| `Session.Context` | published entries | read the published prefix; may be one commit stale (§5.3.4) |

The consequence: **no callback waits on the publication signal**, so the deadlock in §5.2.3 cannot
occur. `Recover` is the one exception to the off-line write: it must observe an earlier `Recover`'s
closing records before deciding whether to append, so it runs as a line-held synchronous commit
(`CommitSync`, §5.2.2) — it enqueues through the coordinator like any other commit and waits for
durability + publication **with the line held**, using `WaitSync` (which ignores its context) so a
cancelled `Recover` cannot release the line before its close is published. That restores the
"N concurrent recoveries close a turn once" invariant (`docs/013` §10,
`TestConcurrentRecoverClosesTurnOnce`) **unconditionally** for background and interactive `Recover`
alike, and keeps the per-store single-writer invariant (§5.2.4). The only ways a `Recover` does not
close the turn are (a) a `ctx` cancelled *before* reservation, which reserves nothing and writes
nothing (the next attempt closes it), and (b) a `WaitSync` timeout, which fails the session with
`WF7002`; after reopen `Recover` re-derives from storage, so exactly one `turn_end` still results.
A storage failure after admission fails the session (§5.6.4); the in-memory reservation state
(`pendingReq`) is discarded with the session, and on reopen `Load` sees only what storage holds, so
`Recover` re-runs against the stored truth.

> **Staging:** PR 3 lands the coordinator with the line still held across the write (no reservation
> split, no semantic change). PR 4 moves storage off the line and introduces the reservation view.
> That keeps each PR reviewable and each regression bisectable.

#### 5.2.6 `CommitBatch` (v1 has no refusals)

```go
// internal/wfdurable/types.go (additive)
type BatchStorage interface {
    Storage
    // CommitBatch writes every commit atomically in order. v1 performs no
    // validation that can refuse: a commit fails only on an I/O error, which
    // commits nothing. The prefix/refusal form is forward-compatible with the
    // checks pi-durable has (duplicate ID, document version conflict), which
    // arrive with tasks and versioned documents.
    CommitBatch([]*Commit) error
}
```

SQLite uses one transaction with a savepoint per commit, so a future refusal can commit a prefix
without poisoning it:

```go
func (s *SQLiteStorage) CommitBatch(batch []*Commit) error {
    tx, err := s.db.Begin()
    if err != nil { return err }
    defer tx.Rollback()
    for i, c := range batch {
        if _, err := tx.Exec(`SAVEPOINT c`); err != nil { return err }
        if err := s.applyCommit(tx, c); err != nil {
            _, _ = tx.Exec(`ROLLBACK TO c`); _, _ = tx.Exec(`RELEASE c`)
            if err := tx.Commit(); err != nil { return err }
            return &BatchRefusal{Index: i, Err: err}
        }
        if _, err := tx.Exec(`RELEASE c`); err != nil { return err }
    }
    return tx.Commit()
}
```

`MemoryStorage.CommitBatch` applies each commit in order. The conformance suite (§10.6) runs both.

#### 5.2.7 Where batching actually applies (sharding vs group commit)

The batching unit is a **store** (one session file), and a batch only forms when that store has more
than one commit in flight at drain time. That determines where the mechanism helps:

| Workload shape | Commits in flight per store | Batch size | What gives throughput |
|---|---:|---:|---|
| One conversation, engine commit-before-continue | 1 | 1 | per-commit latency (~50 µs); the **worker pool** overlaps different files |
| Several conversations in one session file (subagents, taskboard, root+side) | 2+ | 2+ | **group commit** (one transaction / one `fsync` per batch) |
| Streaming partials / deferred `wf.live` | many | many | **deferred commits** coalescing (§5.2.9) |
| Batch evaluation (many sessions, one turn each) | 1 per file | 1 | **worker pool** + many files |

For the owner's headline case — 1,000 sessions each running one conversation — group commit is
**not** the throughput mechanism; the worker pool across 1,000 independent files is. Group commit
matters when a session hosts several conversations, and when deferred streaming progress is enabled.
The design keeps both because they are different levers on the same coordinator.

**Decision:** file-per-session is the isolation unit; the worker pool is the cross-session
throughput unit; group commit is the intra-file and burst unit. Group commit is default-on with a
1 ms window and a 256-commit cap; it can be disabled with `session.sqlite.group_commit = false`.

**Expected gain (design projection, to be verified in §10.5):** where batch size > 1, at `NORMAL`
2–4× for small commits from amortized transaction overhead, and at `FULL` 10–100× from one `fsync`
per batch. Where batch size is 1, the batching gain is zero; only cross-file parallelism helps.
These are *targets*, not measured; the PR that lands the coordinator must publish the matrix.

#### 5.2.8 Backpressure, fairness, priority, cancellation

| Concern | Design |
|---|---|
| Bounded queue | `maxInFlight` process-wide semaphore (default 4,096 logical commits); per-session `maxOutstanding` (default 256, pi-durable's bound `spec.md:1904`) |
| Bytes, not just count | each job carries `len(commit)`; the coordinator also caps `maxInFlightBytes` (default 256 MB) so a 24 KB tool-result storm cannot balloon memory |
| Fairness | FIFO within a priority class; round-robin across stores so one busy session cannot starve others; a store is never handed to two workers |
| Priority | `interactive` (CLI turn) > `normal` (subagent) > `background` (scheduler, prune). Weighted drain 4:2:1; the high queue is bounded, so no starvation |
| Admission control | `Acquire` runs **before** `s.line`: a `background` caller is rejected immediately with `WF7012 commit_queue_full` when the queue is full (nothing reserved, no `Seq` gap); an `interactive` caller waits for capacity or `ctx`. The wait never holds `s.line`. |
| Cancellation | Checked in `Acquire` and again under the line before reserving. Once `CommitBatch` starts, it runs to completion. A `Commit` caller deadline after enqueue returns `WF7007 commit_outcome_unknown` (the caller must **not** retry the commit and must abort the turn, §5.2.9); `CommitSync`'s post-enqueue wait is `WaitSync`, which ignores `ctx` so the close still publishes before the line is released (bounded by `maxBatchWrite`) |
| Deadlines | `ctx.Deadline` honored in `Acquire` and before reserving; a per-batch write deadline (`maxBatchWrite` default 30 s) fails the session rather than hanging |

#### 5.2.9 Publication order, deferred commits, and the unknown-outcome contract

Publication is in `Seq` order per store. The coordinator publishes each commit after the batch is
durable, then signals `done`; host observers (`TelemetrySink`, control ops) are notified after
publication, in order.

**Unknown outcome.** `errCommitOutcomeUnknown` (`WF7007`) means the commit may or may not be durable.
The contract is:

1. **Never retry the commit blindly.** A retry could append the same entries twice.
2. **Abort the turn.** The engine returns the error and does not continue.
3. **The next `RunTurn` calls `Recover`.** `Recover` re-derives from storage: if the commit landed,
   its entries are present and `Recover` closes the turn; if it did not, the turn's entries are
   absent and `Recover` is a no-op. Either way the transcript is exactly what storage holds.
4. Submissions stay idempotent through `requestID` (§5.2.5), so a replayed input is not duplicated.

Test: commit durably but fire the caller deadline after admission; resume; assert no duplicate
entries and exactly one `turn_end`.

**Deferred commits** are a narrow, opt-in extension for streaming progress (`wf.live`):

```go
type PersistKind int
const (
    PersistImmediate PersistKind = iota // default
    PersistDeferred                     // publish now, store within withinMs
)
type CommitOptions struct {
    Persist    PersistKind
    WithinMS   int // default 1000; 0 → immediate
}
```

A deferred commit is **held only if** every write changes an existing `latest`-history document and
nothing else (no entry, no submission, no document creation). It is published to memory and to
`wf.live` watchers immediately, and stored by the first of: a later immediate commit that touches
the same document, its `withinMs` deadline, `Flush`, or `Close` (`spec.md:2019`–`:2060`). This is
the only place where "visible" can be ahead of "durable", and it is bounded and documented. The
landing PR is PR 5 (see the PR Plan), which also adds `Session.Flush`.

### 5.3 Read path

#### 5.3.1 Problems to remove

1. `orderedEntries` allocates and sorts all entries on every call (`context.go:118`). Called from
   `Context`, `Entries`, `Recover`, and `NextGeneration` — 2–3 times per turn.
2. `Load` scans all entries/documents/submissions (`sqlite.go:80`), so open is O(history).
3. `Entries(conv)` deep-copies the entire history (`session.go:171`).
4. No pagination, no cache, no memory bound.

#### 5.3.2 Design

```mermaid
flowchart LR
  A[Commit applied] --> B[ConversationIndex<br/>append-only per conv]
  B --> C{ContextCache<br/>key = conv + convSeq}
  C -->|hit| D[return shared immutable view]
  C -->|miss| E[derive from reset floor → tail]
  E --> F[store in cache]
  G[Open] --> H[load meta + last T entries/conv<br/>+ docs + subs]
  H --> I[context_floor = newest reset (v1)<br/>newest compaction head once 0202 lands]
  I --> J[page older entries on demand]
```

- **`ConversationIndex`**: `map[ConversationID]*convTail` where `convTail` is an append-only slice
  of `Entry` plus `firstSeq`/`lastSeq`. No sorting: commits append in `Seq` order. Memory is
  bounded by `tailEntries` (default **512**/conversation; §4.5); evicted entries remain on disk.
- **`ContextCache`**: `map[convKey]struct{convSeq Seq; msgs []message.Message}`, keyed by the
  **per-conversation** last seq, not the session-global `Seq`. A commit to conversation B does not
  invalidate A; invalidation happens only on commits that touch that conversation.
- **`Context()` returns a shared immutable view**, not a deep copy. `Entry.Model` and documents are
  immutable after commit, so callers may alias them; `Normalize` allocates its own output.
  `ContextCopy` remains for external callers that need a defensive copy. This removes the O(tail)
  copy from the hot path.
- **`context_floor` (v1 = newest `KindReset` only)**: today `Context` treats `KindReset` as
  truncation but `KindCompaction` as an append (`context.go:21`–`:28`), so entries before a
  compaction are still in the active context. Using the newest compaction as the floor would drop
  them and change the provider request, breaking D1.1. The v1 floor is therefore the newest
  **reset**; the compaction floor becomes valid only when 0202 defines compaction head semantics
  (a `head` pointer or a `first_kept` Seq). The same idea is pi-durable's "newest applicable head"
  (`spec.md:305`–`:320`) and Claude Code's pre-compact boundary scan (`04i:461`–`:480`). Property
  test: incremental/cached derivation equals full derivation for histories with resets (and
  compactions once 0202 lands).
- **Incremental load**: `LoadIncremental(LoadOptions{TailPerConv, ContextOnly})` reads
  `wf_meta.seq`, `ORDER BY seq DESC LIMIT T` per conversation via `wf_entries_conv_seq`, documents,
  submissions, and the floor. `EntriesBefore(conv, beforeSeq, limit)` pages.
- **Compression**: `model` and `data` blobs > 4 KB are compressed. Start with stdlib
  `compress/flate` (no new dependency); switch to zstd (`klauspost/compress`) only with an ADR per
  §3 goal 8. `modernc.org/sqlite` stores BLOBs unchanged, so the codec is entirely in `wfdurable`.
- **`EntriesPage`** for CLI/export/taskboard; never returns the whole history by default.

#### 5.3.3 Cold start and large histories

| History | Strategy |
|---|---|
| ≤ `tailEntries` | load all; no paging |
| > `tailEntries`, a reset within the tail | load tail + reset floor; active context is exact |
| > `tailEntries`, no reset in the tail | load tail; `Context` pages backwards until the start (rare; emits `wf_context_paged_total`) |
| `check` / `export` | full scan, streaming, bounded memory |

Once 0202 lands, a compaction head also bounds the floor, so the third row becomes rare even without
resets.

#### 5.3.4 Reader consistency

Readers see a **published prefix**. A reader concurrent with a commit may be one commit behind; it
never sees a partial commit. This is stronger than SQLite's default and matches
`persistence.md:57` ("a torn physical tail is never returned"). `Context` is cache-coherent with
the session's own commits because the commit path invalidates the cache at publication.

### 5.4 Multi-process and multi-host

#### 5.4.1 Ownership

```mermaid
stateDiagram-v2
  [*] --> Unowned
  Unowned --> Owned: open(write) + flock(LOCK_EX|NB)
  Owned --> Unowned: close() / process exits (kernel releases flock)
  Owned --> ReadOnly: open(read) by another process (LOCK_SH)
  ReadOnly --> [*]
```

- **Ownership is `flock`, full stop.** `flock(LOCK_EX | LOCK_NB)` on `<session>.db.lock` is held for
  the life of the write `Session`. The kernel releases it when the process dies, so a crashed owner
  never blocks recovery and the next `Open` succeeds immediately. There is **no lease-based
  takeover**: on a local filesystem `flock` is authoritative, and a live-but-paused owner still
  holds it (it is not dead). On platforms without `flock` (Windows) use `LockFileEx`; a PID +
  start-time file is the last resort.
- **The catalog lease is operator metadata, not a takeover mechanism.** `owner_pid`, `owner_host`,
  `owner_started`, `lease_until` are written by a heartbeat so `wf session show` can report who owns
  a session and when it last reported. It never grants or revokes ownership.
- **Read-only handles:** `Manager.OpenRead(id)` uses `LOCK_SH` and a second connection with
  `query_only=ON`. WAL readers do not block the writer.
- **Second writer:** `WF7004 session_locked` with a hint naming the owner PID/host.
- **NFS is rejected before open, not detected after.** A shared network mount can corrupt SQLite
  before any `owner_host` comparison runs, so `OpenManager` performs a pre-open `statfs` check and
  refuses network filesystems (NFS, SMB, AFP, 9p, remote FUSE) with
  `WF7014 unsupported_filesystem`. `owner_host` mismatch is a secondary tripwire for a directory
  moved between hosts (`WF7008 cross_host_write`).
- **Crash detection:** `flock` release is immediate. On the next open, `Recover` runs (idempotent),
  so a torn turn closes exactly once.

#### 5.4.2 WAL, `busy_timeout`, and readers

- `busy_timeout=5000` stays; with one writer per file it is only a safety net for a stale reader.
- `journal_mode=WAL` stays; readers never block writers.
- `wal_autocheckpoint=1000` (default) plus `journal_size_limit=64 MiB`.
- On `Close`: `PRAGMA wal_checkpoint(TRUNCATE)` so a closed session leaves no WAL.

#### 5.4.3 Is Postgres needed?

Not for v1. The `Storage` interface (`types.go:100`) is the seam; a `session.postgres` backend could
implement it with `SELECT … FOR UPDATE` or advisory locks. Triggers to revisit:

1. More than one host must write the **same** session (team workspace across machines).
2. Sustained commits/s beyond the measured saturation point (37k/s at 8 tiny commits today; the
   64/256-session matrix in §10.5 replaces this number).
3. Regulatory requirement for a server-side audit store.

Until then, "local-first, one host, one writer per session" is the contract.

### 5.5 Storage lifecycle

#### 5.5.1 WAL and checkpoints

| Setting | Value | Why |
|---|---|---|
| `journal_mode` | `WAL` | readers concurrent with writer |
| `synchronous` | `NORMAL` default, `FULL` opt-in | see §5.6.1 |
| `wal_autocheckpoint` | 1000 pages | bound WAL |
| `journal_size_limit` | 64 MiB | WAL does not grow after checkpoint |
| `busy_timeout` | 5000 ms | safety net |
| `foreign_keys` | ON | integrity |
| `temp_store` | `MEMORY` | avoid temp files on small queries |
| `mmap_size` | 0 (default) | pure-Go SQLite; avoid surprises |

`auto_vacuum` is **not** in this v1 table: it is a database-level pragma that is inert until a
`VACUUM` rewrites the file, so it belongs to the v2 migration (§7.3, PR 10), not the v1 open path.

On `Close`: `wal_checkpoint(TRUNCATE)`. On a maintenance tick (every 5 min or 1,000 commits):
`PRAGMA incremental_vacuum(N)`.

#### 5.5.2 Compaction and vacuum

- **Incremental vacuum** on a maintenance tick keeps the file close to the live size.
- **Full `VACUUM`** only via `wf session compact <id>` (it rewrites the file and needs 2× space).
- `auto_vacuum` is a database-level pragma, not a table option; the v2 migration (§7.3) sets it and
  runs one `VACUUM`, which is what makes it take effect.

#### 5.5.3 Retention

`wf session prune <id> --before <ts|seq> [--archive]`:

1. Export the affected range to `<id>.archive.jsonl.gz` (`0600`, stdlib `compress/gzip`).
2. Delete `wf_entries` and `wf_commits` rows before the watermark **in one transaction**.
3. Write `pruned_before` to `wf_meta`.
4. `Context`/`Replay` refuse below `pruned_before` with `WF7009 pruned_history` (a *typed* refusal,
   not silent truncation), and `Recover` still works because it only needs the tail.

Prune and `compact` (a full `VACUUM`) require the **write lease** (`flock` exclusive): they delete or
rewrite pages. If another process owns the session they fail with `WF7004 session_locked`; if this
process owns it, the write `Session` performs them through the coordinator. `export` and `check` do
not take the write lease (§5.5.4).

Compaction (0202) writes a `KindCompaction` entry that becomes the new floor; it does not delete
raw entries. Prune is the operator action that does. This keeps D1.1 (replay equals sent) true for
the **active** context and makes the loss explicit for archived history.

#### 5.5.4 Backups

- `wf session export <id> --format sqlite --out p.db` uses `VACUUM INTO 'p.db'` for a consistent
  snapshot without stopping the writer (SQLite supports it; modernc follows the C semantics).
- `--format jsonl` streams entries/documents/submissions, `0600`, one JSON object per line.
- Exports are `chmod 0600` after creation; `umask` is checked and a warning is emitted if the file
  would be group/world readable.
- `export` and `check` take a **read transaction only** (`LOCK_SH` / a read-only connection); they do
  not require the write lease and can run against a session another process owns, seeing a
  consistent snapshot at the start of the transaction.

#### 5.5.5 Migration chain

```go
type migration struct {
    from, to int
    apply    func(context.Context, *sql.Tx) error
}
var migrations = []migration{ /* 1→2, 2→3, … */ }
```

- `OpenSQLite` reads `schema_version`; if `v < current`, it applies migrations in one transaction
  and records each in `wf_migration(version, applied_at)`.
- `MaxMigrations = 64` (`types.go:77`) bounds the chain.
- A newer schema than the binary is refused with `WF7010 schema_ahead` (§5.7).
- **Additive changes** (`ALTER TABLE ADD COLUMN` with a default) do **not** bump
  `schema_version`, so an older binary still opens the file. Bump only for breaking changes. This
  is the compatibility rule the current code lacks.

#### 5.5.6 Disk-full and corruption

| Failure | Detection | Behaviour |
|---|---|---|
| Disk full | `SQLITE_FULL` | map to `WF7005 disk_full`; fail the commit, keep the DB valid, emit metric, hint `wf session prune/export`; do not auto-delete |
| Corruption | `PRAGMA quick_check` on open (opt-in `check_on_open`), `integrity_check` on `wf session check` | mark `status=quarantined` in the catalog; refuse writes; `wf session repair` rebuilds indexes and reports salvageable rows |
| Bit rot | per-row checksum (crc32c) on load when `verify_checksums=true`; `checksum=0` means "unverified" (rows migrated from v1, skipped) | `WF7011 checksum_mismatch` naming the row; only non-zero checksums are verified |
| Torn WAL | SQLite recovery | automatic; a torn frame is discarded, the transaction is absent |

**Source-of-truth correction:** `docs/013-durable-engine.md:89` says `wf_commits` is "the source of
truth", but the code now stores only record IDs in `wf_commits` (`sqlite.go:171`). The design makes
this explicit: **the materialized tables are the source of truth; `wf_commits` is an ordered audit
index.** Repair therefore cannot rebuild from `wf_commits`; it uses `wf_entries`/`wf_documents`/
`wf_submissions` + checksums. Update `docs/013` in the same PR.

### 5.6 Failure semantics

#### 5.6.1 Durability levels

| `synchronous` | WAL sync on commit | Survives `kill -9` | Survives OS crash / power loss | Relative cost | Use |
|---|---|---|---|---|---|
| `OFF` | no | yes (page cache) | no | 1× | tests, ephemeral |
| `NORMAL` (default) | no (sync at checkpoint) | **yes** | recent commits may be lost; **no corruption** | 1× | coding agent |
| `FULL` | yes | yes | **yes** | 5–50× per commit; group commit amortizes | compliance, `--durability=full` |
| `EXTRA` | yes + directory | yes | yes | higher | not needed for WAL; kept for completeness |

The key clarification: **`kill -9` is process death; the OS page cache survives, so `NORMAL`
already satisfies D4.2's "resume after kill at any byte boundary".** `FULL` is for power loss.

#### 5.6.2 Crash matrix

| Crash point | Durable state | On reopen |
|---|---|---|
| During `fn` | nothing | retry the commit |
| After admission, before batch | nothing | the commit is lost; the caller retries |
| Mid-`CommitBatch` | SQLite WAL is per-transaction atomic | transaction absent or present; no partial |
| After `COMMIT`, before publish | commit present | `Open` loads it; memory rebuilds |
| During `Recover` | a commit | `Recover` re-runs, appends nothing (idempotent) |
| During checkpoint | WAL frames partially backfilled | SQLite recovers from the WAL |
| During `VACUUM INTO` | a temp file | the source is untouched; the temp is removed |

#### 5.6.3 Partial commit

Impossible for one logical commit: one SQLite transaction. v1 has no validation that refuses
(§5.2.6), so a batch either commits fully or an I/O error commits nothing. When the reserved
`BatchRefusal` path is enabled with tasks/documents, a refusal commits the prefix
(`group-commit.md:87`); the refused job gets `WF7013 batch_refused` and later jobs in the batch are
not attempted.

#### 5.6.4 fsync failure and storage failure

A storage error is **fatal to the open `Session`** (pi-durable invariant 8, `spec.md:88`): the
session enters `failed`, every later commit returns `WF7002`, and callers must reopen. This
prevents a caller from being told "committed" when storage did not hold it. Transient
`SQLITE_BUSY`/`SQLITE_LOCKED` is retried inside the coordinator with backoff (3 attempts, 10–200 ms)
before failing the session.

#### 5.6.5 Poison sessions and restart limits

- A session whose `quick_check` fails or whose `Recover` fails 3 times in a row is marked
  `quarantined` in the catalog; `Manager.Open` returns `WF7006 quarantined`.
- pi-durable's `restartLimit` (default 5) applies to **tasks** (`spec.md:533`); for sessions,
  recovery is idempotent, so a loop indicates corruption, hence quarantine.
- `wf session repair` clears the quarantine after a successful rebuild.

### 5.7 Durable error codes

`internal/wferr/wferr.go` defines only `WF7000`–`WF7003` today. The durable work needs a contiguous
block of new codes; the table is the authoritative assignment. `WF7001` is **reconciled**: today it
is used for both `replay_graph_unreproducible` (`session.go:36`) and `schema_ahead` (`sqlite.go:74`)
while `wferr.go`'s comment names only the former. Both mean "this binary cannot faithfully interpret
the stored durable state"; they are split here.

| Code | Op | Meaning | Declared in |
|---|---|---|---|
| `WF7000` | `session_closed` | commit after `Close` | exists |
| `WF7001` | `replay_graph_unreproducible` | the frozen plugin graph differs from the recorded one | exists |
| `WF7002` | `storage_failure` | fatal storage error; the session must reopen | exists |
| `WF7003` | `invalid_record` | a durable record is malformed | exists |
| `WF7004` | `session_locked` | a second writer lost the `flock` | PR 8 |
| `WF7005` | `disk_full` | `SQLITE_FULL` | PR 9 |
| `WF7006` | `quarantined` | the session failed integrity/recovery and is fenced | PR 9 |
| `WF7007` | `commit_outcome_unknown` | a caller deadline fired after admission | PR 9 |
| `WF7008` | `cross_host_write` | `owner_host` mismatch (directory moved between hosts) | PR 8 |
| `WF7009` | `pruned_history` | read below `pruned_before` | PR 11 |
| `WF7010` | `schema_ahead` | the stored schema is newer than the binary | PR 7 |
| `WF7011` | `checksum_mismatch` | a non-zero checksum did not verify | PR 10 |
| `WF7012` | `commit_queue_full` | a `background` commit was refused because the queue is full | PR 3 |
| `WF7013` | `batch_refused` | a `BatchRefusal` from the reserved validation path | PR 4 (reserved) |
| `WF7014` | `unsupported_filesystem` | pre-open `statfs` found a network filesystem | PR 8 |

`WF7001` stays `replay_graph_unreproducible`; `schema_ahead` moves to `WF7010` (a one-line change
in `sqlite.go:74`). PR 7 makes that change and adds the `WF7010` code to `wferr.go` (fixing the
comment) — the one PR that edits `sqlite.go` and declares a durable error code alongside the
catalog work.

---

## 6. API / Interface Changes

### 6.1 `Storage` (additive)

```go
// internal/wfdurable/types.go
type Storage interface {
    Load() (*State, error) // unchanged: full load
    Commit(*Commit) error
    Close() error
}

// IncrementalStorage is optional (a type assertion, not a new method on
// Storage): a backend that can load a bounded tail and page older entries.
type IncrementalStorage interface {
    LoadIncremental(LoadOptions) (*State, error)
    EntriesBefore(conv ConversationID, before Seq, limit int) ([]Entry, error)
}

type LoadOptions struct {
    TailPerConv int  // 0 → all (current behaviour)
    ContextOnly bool // skip entries before the newest reset/compaction
}

type BatchStorage interface {
    Storage
    CommitBatch([]*Commit) error
}

type Flusher interface{ Flush(context.Context) error }
```

`Storage` is unchanged, so `MemoryStorage` and every existing caller keep compiling.
`Session.Open` uses `IncrementalStorage` when the backend implements it and falls back to `Load()`
otherwise; that is the only place that branches on the capability.

### 6.2 `Session` (additive)

```go
func (s *Session) Commit(ctx context.Context, fn func(*Tx) error, opts ...CommitOptions) (Seq, error)
func (s *Session) Flush(ctx context.Context) error
func (s *Session) EntriesPage(conv ConversationID, after Seq, limit int) ([]Entry, error)
func (s *Session) Fork(conv ConversationID, at EntryID) (ConversationID, error)
func (s *Session) Stats() Stats
func (s *Session) Failed() error // non-nil after a fatal storage error
```

`Stats`:

```go
type Stats struct {
    Seq            Seq
    Entries        int
    Documents      int
    Submissions    int
    DBBytes        int64
    WALBytes       int64
    QueueDepth     int
    LastCommitUS   int64
    RecoverCount   int
    Failed         string
}
```

### 6.3 `Manager` (additive and one change)

```go
func (m *Manager) Open(id string) (*Session, error)            // write owner
func (m *Manager) OpenRead(id string) (*Reader, error)         // new
func (m *Manager) Create(opts CreateOptions) (*Session, error) // new
func (m *Manager) Fork(id string, at EntryID) (*Session, error)// new
func (m *Manager) Stats(id string) (Stats, error)              // new
func (m *Manager) List() ([]string, error)                     // unchanged: ids only
func (m *Manager) ListInfo() ([]SessionInfo, error)            // new: catalog-backed
func (m *Manager) Export(id, path, format string) error        // new
func (m *Manager) Prune(id string, before PruneBoundary) (PruneResult, error)
func (m *Manager) Check(id string) (CheckResult, error)
func (m *Manager) Repair(id string) (RepairResult, error)
func (m *Manager) Delete(id string, force bool) error
```

`SessionInfo`:

```go
type SessionInfo struct {
    ID         string
    Title      string
    CreatedAt  time.Time
    UpdatedAt  time.Time
    Entries    int
    DBBytes    int64
    Status     string // open | closed | quarantined
    OwnerPID   int
    OwnerHost  string
}
```

### 6.4 `TurnLog` (one change)

`TurnLog` methods currently call `context.Background()` (`internal/wfdurable/log.go:24`, `:53`,
`:69`, `:78`), so a cancelled turn still writes. Change the seam to carry the turn context:

```go
// wfcore/capabilities.go
type TurnLog interface {
    Recover(ctx context.Context) error
    NextGeneration() message.Generation
    Messages(ctx context.Context) ([]message.Message, error)
    RecordAssistant(ctx context.Context, gen message.Generation, a message.ItemAssistant, calls []message.ItemToolCall) error
    RecordToolResults(ctx context.Context, gen message.Generation, results []message.ItemToolResult) error
    RecordTurnEnd(ctx context.Context, gen message.Generation, reason ExitReason) error
}
```

`engine.default` passes `runCtx` (`engine.go:230`). A cancelled turn's commit is checked at
admission and fails with `ctx.Err()` rather than writing after the user pressed Ctrl-C.

### 6.5 CLI

```
wf session list [--json] [--all] [--status open|quarantined]
wf session show <id> [--json]
wf session new [--title T] [--parent ID] [--at ENTRY]
wf session resume <id> [--prompt "..."] [--output-format ...]
wf session fork <id> [--at ENTRY]
wf session export <id> --format jsonl|sqlite --out PATH
wf session prune <id> --before <ts|seq> [--archive] [--dry-run]
wf session check <id> [--json]
wf session repair <id>
wf session delete <id> [--force]
wf session status <id> --json
```

`wf run` gains `--session <id>` (resume), `--session-new`, and
`--durability normal|full`. Exit codes follow 0701's single mapping.

> **Ownership (0701/0004).** The `wf session` verbs are implemented in `internal/wfcli`. The
> `session.*` typed ops and `wf.control.v1` are owned by `interop.headless` (0701) and
> `core.control` (0004), which are not in the codebase yet. This design specifies the ops so 0701
> can implement them; the dispatch lands with 0701, not here.

### 6.6 Control ops (proposed; owned by 0701 / 0004)

| Op | Args | Result |
|---|---|---|
| `session.list` | `{all, status}` | `[]SessionInfo` |
| `session.get` | `{id}` | `SessionInfo + Stats` |
| `session.create` | `{title, parent?, at?}` | `SessionInfo` |
| `session.fork` | `{id, at}` | `SessionInfo` |
| `session.export` | `{id, format, path}` | `{bytes}` |
| `session.delete` | `{id, force}` | `{}` |
| `session.stats` | `{id}` | `Stats` |

These are the headless surface; no slash parsing (`docs/011`).

---

## 7. Data Model Changes

### 7.1 SQLite schema: additive (v1) and breaking (v2)

Additive columns (no version bump, §5.5.5):

```sql
ALTER TABLE wf_entries ADD COLUMN checksum INTEGER NOT NULL DEFAULT 0;
ALTER TABLE wf_entries ADD COLUMN archived INTEGER NOT NULL DEFAULT 0;
ALTER TABLE wf_documents ADD COLUMN checksum INTEGER NOT NULL DEFAULT 0;
ALTER TABLE wf_meta ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
-- No new index: the existing wf_entries_conv_seq(conv, seq, id) serves
-- `WHERE conv=? ORDER BY seq DESC LIMIT T` by a backward index scan.
```

New tables (still version 1 because they are additive):

```sql
CREATE TABLE IF NOT EXISTS wf_migration (
  version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS wf_conversations (
  id INTEGER PRIMARY KEY,
  parent INTEGER,          -- fork source conversation
  parent_at INTEGER,       -- entry ID in the parent
  created_seq INTEGER NOT NULL,
  title TEXT
);
```

Breaking changes (version 2) are reserved for the compression format and `auto_vacuum`; see §7.3.

### 7.2 Catalog (`<dir>/catalog.db`)

```sql
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  title TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  entries INTEGER NOT NULL DEFAULT 0,
  db_bytes INTEGER NOT NULL DEFAULT 0,
  last_seq INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'closed',
  owner_pid INTEGER,
  owner_host TEXT,
  owner_started INTEGER,
  lease_until INTEGER,
  schema_version INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX sessions_updated ON sessions(updated_at DESC);
CREATE VIRTUAL TABLE sessions_fts USING fts5(id, title, content='sessions', content_rowid='rowid');
```

The catalog is **local to the host** (one `catalog.db` per session directory), not a shared
cross-host file; the single-host contract means no two hosts write it. It is written on
create/open/close/heartbeat, heartbeat only for sessions with an active owner, and every write is
coalesced through the same coordinator (one file, batched). At the 1,000-session target the
heartbeat rate is bounded by the number of *resident* owners (≤ `maxOpenSessions`, 1,000) at one beat
per `leaseTTL/3` (≈10 s), i.e. ~100 catalog writes/s, well within SQLite's single-file capacity;
parked sessions do not heartbeat. `Manager.ListInfo` reads the
catalog, not `os.ReadDir` (`manager.go:75`), so listing is O(rows) with metadata and does not open
session files. `Manager.List()` stays as a compatibility wrapper that returns ids only.

### 7.3 Migration strategy

| Change | Mechanism | Compatibility |
|---|---|---|
| Add checksum/archived/meta columns | `ALTER TABLE ADD COLUMN DEFAULT` | old binary reads (ignores) |
| Add indexes/tables | `CREATE … IF NOT EXISTS` | old binary reads |
| `auto_vacuum=INCREMENTAL` | requires `VACUUM`; bump to v2 | old binary refuses v2 (`WF7010`) |
| Compression of `model`/`data` | store a 1-byte header; bump to v2 | old binary refuses v2 |
| Catalog | separate file | none needed |

Migration runs in one transaction, records each step in `wf_migration`, and is idempotent. A failed
migration rolls back and leaves the file at the old version; `wf session check` reports it.

---

## 8. Alternatives Considered

| Option | Throughput | Isolation | Multi-process | Backup / retention | Complexity | Verdict |
|---|---|---|---|---|---|---|
| **A. Single DB + group commit** | highest (one `fsync`/batch across all sessions) | logical only (conv id) | one writer; readers OK | per-row; whole-DB backup | medium | **Not default.** Opt-in "hub" backend for a headless server with thousands of sessions; blast radius and per-session backup loss are the costs |
| **B. File-per-session + group commit** (recommended) | single-session ~20k/s; aggregate scales with the worker pool and many files | strong (file = unit) | `flock` per file; catalog local per host | per-file copy/export | low | **v1** |
| **C. Per-process DB** (all sessions of a process in one file) | good `fsync` amortization | per-process | coarse | medium | **Rejected:** one corrupt file loses every session; lock contention returns at the process level |
| **D. Embedded KV** (bbolt/pebble/badger) | high write throughput | per-bucket | weaker | manual | high | **Rejected:** no SQL for FTS/catalog, hand-rolled queries violate reuse-first (`docs/009` §1); SQLite is already the decided backend (`docs/012`) |
| **E. Postgres / remote** | multi-host, many writers | strong | operational | high | **Deferred** (triggers §5.4.3) |

**Recommendation:** B for v1, with the coordinator and `BatchStorage` seam designed so A can be
added as `session.sqlite.hub` and E as `session.postgres` without touching `Session` or the engine.
Option D is rejected on reuse-first grounds: SQLite with FTS5 already covers the catalog and
session search (`docs/012`), and a KV store would force hand-written query and transaction code.

---

## 9. Security & Privacy Considerations

| Threat | Control |
|---|---|
| Local file disclosure | session dir `0700`, DB/WAL/exports `0600`; verified by tests; `umask` check on export |
| Secret in transcript | `Open(store, WithRedactor(r))` takes a `wfcore.SecretRedactor` **interface value** (0504's plugin provides it; `wfdurable` imports only `wfcore`, never a harness plugin). The redactor runs in `Tx.Append`/`PutDocument` on text blocks in `model` and on string leaves in `Data` JSON, before serialization. Default is the 0504 redactor when the graph provides one; a `nil` redactor is a no-op. The redacted bytes are what both persist and derive, so replay==sent holds against the stored transcript; if 0504's policy is restore-on-write, the derivation applies the same restore (0504's contract). Test: a secret in a tool result is absent from the on-disk BLOB. |
| Path traversal | `sessionIDRe` (`manager.go:25`) already restricts ids; additionally `filepath.EvalSymlinks` on the dir, reject symlinked session files, and open with `O_NOFOLLOW` where the OS allows |
| Tenant isolation | one directory per tenant (`…/tenants/<tenant>/sessions`), one catalog per tenant; no shared dir across tenants |
| Backup exposure | exports `0600`; `VACUUM INTO` target `chmod` after creation; warning if world-readable |
| Cross-host write | `owner_host` mismatch → `WF7008 cross_host_write`; NFS explicitly unsupported |
| Quarantine leak | a quarantined session is still `0600`; `repair` is the only way out |
| At-rest encryption | **non-goal**; rely on FileVault/LUKS; document the gap in `docs/011` |

Threat model: a local, single-user coding agent. The adversary is another process running as the
same user (mitigated by `0600`), a curious backup (mitigated by modes and redaction), and a
malicious tool result (mitigated by redaction-before-write). Multi-tenant server isolation is out
of scope for v1.

---

## 10. Observability

### 10.1 Metrics

| Metric | Type | Labels | Why |
|---|---|---|---|
| `wf_commit_total` | counter | `result` (ok/refused/error) | throughput and error rate |
| `wf_commit_duration_seconds` | histogram | `sync` (normal/full) | p50/p95/p99 SLOs |
| `wf_commit_batch_size` | histogram | — | group-commit effectiveness |
| `wf_commit_queue_depth` | gauge | `prio` | backpressure |
| `wf_commit_inflight_bytes` | gauge | — | memory bound |
| `wf_session_open` | gauge | — | concurrency |
| `wf_session_lease_conflicts_total` | counter | — | multi-process |
| `wf_wal_bytes` / `wf_db_bytes` | gauge | `session` | lifecycle |
| `wf_recover_total` | counter | `outcome` | crash recovery |
| `wf_storage_errors_total` | counter | `code` | failure classification |
| `wf_context_derive_seconds` | histogram | `cached` | read path |
| `wf_open_seconds` | histogram | — | cold start |

**Exporter.** There is no network endpoint in v1. The counters live in an in-process registry
(`internal/wfdurable/metrics.go`) surfaced by `wf session metrics --json` and by `wf session status
--json` (§10.4). A Prometheus or OTel exporter is a later PR that adds the ADR first.

### 10.2 Tracing

One span per turn (`turn`), with child spans `commit`, `context.derive`, `storage.batch`,
`recover`. Attributes: `session.id`, `conv`, `seq`, `entries`, `bytes`, `durability`.

**v1 has no OTel.** `go.opentelemetry.io/otel` is not in `go.mod` and is a `docs/012` *candidate*
that requires a library ADR before use. v1 ships `log/slog` logs (§10.3) plus the in-process
counters (§10.1) and the `status --json` snapshot (§10.4). An OTel exporter is a later PR that adds
the ADR, `govulncheck`, and `go-licenses` first (AGENTS.md rule 5), then wires the spans.

### 10.3 Logs

`log/slog` structured fields: `session`, `conv`, `seq`, `kind`, `bytes`, `duration_ms`, `batch`,
`err_code`. Never log entry content or secrets. One line per batch at `debug`, one per error at
`warn`.

### 10.4 Health

`wf session status <id> --json`:

```json
{
  "schema": "wf.session.status.v1",
  "id": "root",
  "seq": 1234,
  "entries": 5678,
  "db_bytes": 10485760,
  "wal_bytes": 0,
  "queue_depth": 0,
  "owner": {"pid": 4242, "host": "laptop"},
  "status": "open",
  "resident_sessions": 1000,
  "fd_count": 4012,
  "rss_bytes": 1610612736,
  "last_error": null
}
```

### 10.5 Benchmarks

Extend `tests/wfdurable/bench_test.go` into a matrix:

| Dimension | Values |
|---|---|
| Payload | 1 KB, 24 KB, 256 KB |
| Sessions | 1, 8, 64, 256, 1,000 |
| Sync | `NORMAL`, `FULL` |
| Group commit | on, off |
| Batch window | 0, 1 ms, 5 ms |
| Read | `Context` hit, `Context` miss, `Open` cold |

Report p50/p95/p99 and aggregate throughput; `benchstat` for regressions; check the JSON into
`benchmarks/results/` via `scripts/bench.sh` (extend `wfbench` to emit a `storage` block). The
64/256-session runs replace the 8-session aggregate as the saturation data point (§4.2). Until those
land and the coordinator PR publishes the on/off numbers, the §5.2.7 gains remain **design
projections**, and the only "SOTA-verified" claim is the single-session per-commit latency.

### 10.6 Conformance

A `Storage` conformance suite in `tests/wfdurable/conformance_test.go` runs the same script against
`MemoryStorage`, `SQLiteStorage{NORMAL}`, and `SQLiteStorage{FULL}`: atomicity, prefix, refusal
index, reopen, checksum, migration. `wfcore/conformance.SessionStore` (`conformance.go:44`) stays for
the legacy event API; the durable suite is separate.

---

## Testing Strategy

Tests follow the layers in `docs/005` and live in `tests/wfdurable` and `tests/wfsession` (AGENTS.md
rule 3a: no `*_test.go` beside source). This section defines the durable-specific matrix that the
PR plan references.

### Crash matrix (`kill -9`)

A helper subprocess (`tests/wfdurable/crashtest/main.go`) commits a scripted turn and kills itself
at a named boundary; the parent reopens and asserts the invariant.

| Boundary | Kill point | Assertion after reopen |
|---|---|---|
| B1 | before `Commit` | no entry; a retry produces exactly one |
| B2 | inside `fn` | no entry, no document |
| B3 | after admission, before batch | no entry (never written) |
| B4 | mid-`CommitBatch` | transaction absent or complete; no partial rows |
| B5 | after `COMMIT`, before publish | entry present; `Context` includes it |
| B6 | during `Recover` | exactly one `turn_end{recovered:true}` |
| B7 | during `wal_checkpoint` | WAL recovers; `quick_check` ok |
| B8 | during `VACUUM INTO` | source intact; temp removed |

B8 runs in PR 11 (where `VACUUM INTO` lands); PRs 1–10 test B1–B7. Every boundary runs at
`synchronous=NORMAL` and `FULL`; `NORMAL` must lose nothing on `kill -9`. B1–B7 assert at
`synchronous=FULL` only from PR 6 (durability knobs) onward, since PRs 3–5 precede the `FULL`
option; PRs 1–5 exercise B1–B7 at `synchronous=NORMAL`.

### Multi-process

- two writers → the second gets `WF7004`, the first keeps committing;
- writer + read-only handle → the reader sees a contiguous prefix, the writer is unaffected;
- owner killed → `flock` releases immediately (no lease wait), a second process's `Open` succeeds,
  and `Recover` closes the turn exactly once;
- the catalog row shows `owner_host` → an operator can see a directory moved between hosts
  (`WF7008 cross_host_write`);
- a network filesystem → `OpenManager` refuses it before open with `WF7014 unsupported_filesystem`.

### Fault injection

A `Storage` wrapper injects `SQLITE_FULL`, `SQLITE_IOERR`, transient `SQLITE_BUSY`, a refusal at
batch index *k*, a panic in `fn`, and a checksum mismatch. Assertions: a fatal error fails the
session (`WF7002`), `BUSY` is retried, a refusal commits the prefix, and no error applies memory.

### Backpressure

- a `background` commit with the queue full returns `WF7012 commit_queue_full` (never `WF7007`),
  reserves no `Seq`, and leaves `pendingReq` empty;
- an `interactive` commit with the queue full blocks in `Acquire` **without** holding `s.line`
  (another conversation's `fn` still runs) and succeeds when a token frees;
- a cancelled `Acquire` returns `ctx.Err()` and reserves nothing;
- the token count returns to zero after every job publishes or fails (`sem` and `c.in` both empty).

### Recovery idempotency

- 32 concurrent `Recover` calls on one session yield exactly one `turn_end` and one recovered result
  (`TestConcurrentRecoverClosesTurnOnce`); `CommitSync` enqueues through the coordinator and holds
  the line across `WaitSync` (which ignores `ctx`), so a later `Recover` observes the earlier close.
- A `ctx` cancelled *during* `CommitSync`'s `WaitSync` does not short-circuit it: the close is still
  written and published before the line is released, so a second `Recover` run immediately after a
  cancelled one still yields exactly one `turn_end` (`TestCancelledRecoverStillClosesOnce`).
- `Recover` after `Close` returns `WF7000 session_closed` (the `s.closed` guard `CommitSync` now
  mirrors from `Commit`), not a raw connection error.
- A context cancelled between `Acquire` and the reservation is re-checked under the line and returns
  `ctx.Err()` without writing.
- `Recover` overlaps an in-flight async batch on the *same* store (a session hosting two
  conversations) and still serializes through the coordinator's per-store slot — the recovered
  `turn_end` is ordered after the batch's commits.
- A `WaitSync` timeout (`maxBatchWrite`) fails the session with `WF7002`; a reopen then re-runs
  `Recover` against stored truth and still produces exactly one `turn_end`.
- `Recover` is idempotent across reopen: run it twice on a torn transcript, assert one `turn_end`.
- `Recover` on a session with no interrupted turn appends nothing.

### Long-run growth

A 1M-entry synthetic session asserts: in-memory entries ≤ `tailEntries` (512, §4.5); open ≤ 300 ms;
`Context` p99 ≤ 100 ms; DB size linear in entries; WAL ≤ `journal_size_limit` after checkpoint; and
the idle-unload path closes a detached session leaving ≤ 1 KB of catalog state. Run nightly, not per
PR.

### Idle unload and attachment

- an **attached** session survives a `contextRetentionMs` gap (simulated clock) and keeps its tail;
  its next commit is resident and meets the tight p99;
- a **detached** session past the window is parked (tail + DB closed) and cold-opens on next commit;
- `maxOpenSessions` at the cap evicts the least-recently-active *unattached* session first and never
  an attached one;
- `wf session pin` keeps a detached session resident across the window.

### Benchmark methodology

Fixed payloads, pinned `GOMAXPROCS`, warm and cold cache, `benchstat` for deltas, and a machine
description in the JSON (`wfbench`). The coordinator PR must publish the on/off matrix; until then
the §5.2.7 gains remain projections.

### Conformance

The `Storage` suite runs against `MemoryStorage`, `SQLiteStorage{NORMAL}`, and `SQLiteStorage{FULL}`:
atomicity, prefix semantics, refusal index, reopen, checksum, and migration. `TurnEngine`/`Provider`
conformance stays in `internal/wfcore/conformance` (`conformance.go:15`, `:29`).

## 11. Rollout Plan

| Stage | Change | Flag | Rollback |
|---|---|---|---|
| 1 | Read-path index + context cache (no format change) | none | revert commit |
| 2 | Incremental load + paging + idle unload + FD cap | `session.sqlite.tail_entries` | set to 0 → full load |
| 3 | Coordinator + `CommitBatch` (line held) + metrics shim | `session.sqlite.group_commit` | false → old path |
| 4 | Storage off the line + reservation view | same flag | false → line-held path |
| 5 | Deferred commits + `Flush` | `session.sqlite.deferred` | false → immediate only |
| 6 | Durability knobs + lifecycle pragmas | `session.sqlite.synchronous` | `normal` |
| 7 | Catalog (local per host) + `Manager.ListInfo` | `session.sqlite.catalog` | false → directory scan |
| 8 | Ownership (`flock`) + read-only handles + FD/lease budget | `session.sqlite.lease` | false → single process assumed |
| 9 | Failure semantics + quarantine/repair | `session.sqlite.check_on_open` | false |
| 10 | Checksums (0 = unverified) + compression (v2 migration) | `session.sqlite.verify_checksums` | false |
| 11 | Export/prune/backup (+ B8 boundary) | none | operator action only |
| 12 | Fork + conversation records | none | no fork |
| 13 | CLI + control ops + observability (**SOTA-verified gate**) | none | ops unavailable |

Each stage is a separate PR (see the PR Plan) and ships behind a config flag that defaults to the safe value.
The schema stays at version 1 for additive changes; version 2 (compression) is PR 10 with an
explicit `VACUUM` migration and a documented refusal by older binaries.

---

## 12. Open Questions

1. **Should `Context` be strongly consistent with the latest commit, or is a one-commit-stale
   prefix acceptable?** Current design says stale-prefix (matching dsh). The engine never reads
   concurrently with its own commit, so this only affects external readers.
2. **Is `flock` available and reliable on every supported platform?** macOS/Linux yes; Windows
   needs `LockFileEx`. Do we ship Windows in v1? If not, the fallback is a PID+start-time file.
3. **Compression dependency.** zstd needs `klauspost/compress` (BSD) or stdlib `compress/zlib`.
   Prefer stdlib `flate` to avoid a new dependency? Trade-off: zstd is 2–3× better on JSON.
4. **Compaction ownership.** v1 uses the newest **reset** as `context_floor` (§5.3.2). When 0202
   lands, does it write a `KindCompaction` entry with a `head` pointer (pi-durable) or a
   `first_kept` Seq? The latter is simpler and matches `docs/013` §5.
5. **Retention default.** Should `prune` be opt-in forever, or is a default (e.g., 1 GB/session)
   acceptable? Auto-prune risks silently breaking replay for a user who expects full history.
6. **Hub backend trigger.** Is "beyond the measured saturation point (to be re-measured at 64/256
   sessions, §4.2)" the right trigger, or should it be a fixed "> 10,000 sessions"? The saturation
   point is payload-sensitive.
7. **`TurnLog` context change** is a `wfcore` ABI change; does it need `PluginABI` 2? It is a Go
   interface change, so yes for out-of-tree implementers; in-tree it is a mechanical update.
8. **Fork granularity.** Session-level fork (new file + prefix copy) vs conversation-level fork
   (same file, parent pointer). Both are in §6.3; which is the 0405/0401 dependency?

---

## 13. Risks

| Risk | Severity | Likelihood | Mitigation |
|---|---|---|---|
| Group commit changes publication timing and breaks commit-before-continue | **High** | Medium | Keep `Commit` returning only after durable+publish; the reservation view (no gate waits); crash matrix tests |
| Read cache serves stale context | **High** | Medium | Cache keyed by per-conversation `convSeq`; invalidated at publication; property test "cached == recomputed" |
| Multi-process split brain corrupts a session | **High** | Low | `flock` authoritative; catalog lease is metadata only; `statfs` pre-open check; `WF7004`/`WF7014` |
| Migration bricks existing sessions | **High** | Low | Additive-only default; one transaction; backup before v2; `WF7010` refuses newer |
| Compression adds a dependency and an ADR delay | Medium | Medium | Start with stdlib `flate`; revisit zstd with an ADR |
| Memory bound evicts entries needed by `Context` | Medium | Medium | `context_floor` guarantees the active tail; page on miss; metric `wf_context_paged_total` |
| `synchronous=FULL` makes p99 unacceptable | Medium | Medium | Group commit; document `NORMAL` as the default; SLO split by sync mode |
| Quarantine false positives | Medium | Low | `quick_check` opt-in; `repair` path; never auto-delete |
| Fork copies a huge prefix and doubles disk | Medium | Medium | Copy-on-write via `parent` pointer (conversation fork) for the common case; session fork only on demand |
| The design is too large to land incrementally | **High** | Medium | The 13-PR plan (PR Plan) is ordered so each PR is independently reviewable and revertible |

---

## 14. References

- `internal/wfdurable/session.go:12`, `:15`, `:88`, `:118`, `:132`, `:140`, `:155`–`:157` — mutation line, ID minting, commit.
- `internal/wfdurable/context.go:15`, `:118` — context derivation and per-call sort.
- `internal/wfdurable/sqlite.go:38`, `:43`, `:74`, `:80`, `:171`, `:184` — backend, connection, `schema_ahead`, load, commit index, commit.
- `internal/wfdurable/manager.go:25`, `:51`, `:75` — id validation, open, directory listing.
- `internal/wfengine/engine.go:218`, `:254`, `:267`, `:300`, `:334` — `RunTurn`, `Recover`, record ends, commit-before-continue.
- `internal/wfdurable/log.go:24`, `:53` — `context.Background()` in the TurnLog seam.
- `docs/013-durable-engine.md:89`, `:136` — storage table and multi-session note.
- `docs/006-sota-scorecard.md:20`, `:61` — D1.1, D4.2.
- `docs/009-engineering-standards.md` §1–§5 — reuse, size, tests.
- `refs/pi/packages/durable/docs/spec.md:44` — Session owns one mutation line.
- `refs/pi/packages/durable/docs/spec.md:82` — invariant 7 (group commit).
- `refs/pi/packages/durable/docs/spec.md:1876`–`:1899` — one job at a time, storage overlaps, gates.
- `refs/pi/packages/durable/docs/spec.md:1904` — 256 admitted jobs.
- `refs/pi/packages/durable/docs/spec.md:2019`–`:2060` — deferred commits and held documents.
- `refs/pi/packages/durable/docs/spec.md:305`–`:320` — context derivation with head.
- `refs/pi/packages/durable/docs/group-commit.md:9`–`:18` — problem and batching model.
- `refs/deepseek-harness/docs/subsystems/persistence.md:13` — single-writer ownership.
- `refs/deepseek-harness/docs/subsystems/persistence.md:57` — contiguous prefix reads.
- `refs/deepseek-harness/docs/subsystems/persistence.md:69`, `:82` — append vs flush barrier.
- `refs/deepseek-harness/docs/subsystems/persistence.md:108` — interrupted-turn closers.
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:141`, `:154` — batched append, modes.
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:439` — 64 KB lite read.
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:461`–`:480` — pre-compact boundary scan.
- SQLite WAL / `synchronous` semantics: <https://www.sqlite.org/pragma.html#pragma_synchronous> (retrieved 2026-12-21).
- SQLite `VACUUM INTO`: <https://www.sqlite.org/lang_vacuum.html> (retrieved 2026-12-21).
- `modernc.org/sqlite` v1.64.0 — `go.mod:19`.

---

## Appendix A — Worked capacity example (1,000 sessions)

```
N = 1000 sessions
C = 5 commits/turn
L = 5 s/turn
λ = 1000 × 5 / 5 = 1,000 commits/s
single-session measured rate ≈ 20,000 commits/s (§2.2)
demand ≈ 5% of a single session's rate

burst: recovery of all 1000 sessions × 5 commits in 5 s = 1,000/s (5%)
burst: streaming 10 Hz × 1000 = 10,000/s (50%)  [deferred, off by default]
extrapolated: 10,000 sessions → 10,000/s (50%); confirm at 64/256 (§4.2)

p99 budget per commit: 5 ms
  - admission wait: ≤ 1 ms (batch window)
  - storage write: ≤ 3 ms (24 KB, NORMAL)
  - publish + signal: ≤ 1 ms
```

**Memory and FDs at 1,000 sessions** (§4.5): 1,000 tracked sessions with most parked → ~0.5 MB
catalog state; 1,000 **resident** × 512 entries × ~3 KB ≈ 1.5 GB; `maxOpenSessions = 1,000` caps FDs
at ~4,000, requiring `ulimit -n` ≥ 8192. Measured by PR 8.

## Appendix B — File-size plan

| File | Est. lines | Note |
|---|---:|---|
| `coordinator.go` | 220 | batching, queues, priority |
| `batch.go` | 120 | `CommitBatch`, refusal types |
| `view.go` | 160 | `view` lock, reservation view |
| `reservation.go` | 140 | `Commit` reservation, `Tx` bases |
| `index.go` | 160 | `ConversationIndex` |
| `cache.go` | 90 | `ContextCache` |
| `catalog.go` | 240 | schema, CRUD, heartbeat |
| `catalog_schema.go` | 90 | DDL |
| `lock_unix.go` | 80 | `flock` |
| `check.go` | 180 | `Check`/`Repair` |
| `export.go` | 160 | `VACUUM INTO`, JSONL |
| `prune.go` | 140 | archive + watermark |
| `conversation.go` | 120 | fork records |
| `redact.go` | 80 | redaction pass |
| `maintenance.go` | 110 | vacuum, checkpoint |
| `metrics.go` | 120 | counters/histograms |

All are below the 400-line soft cap and well below the 600-line hard cap
(`scripts/check-file-size.sh`).

---

## Key Decisions

| # | Decision | Rationale |
|---|---|---|
| **KD-1** | Keep one logical mutation line per `Session`; move only the storage write off it. | Deterministic `Seq`, replay-equals-sent, and the engine's commit-before-continue contract all depend on a single ordered callback stream (`spec.md:44`, `:1876`). Concurrency comes from many sessions, not from reordering one transcript. |
| **KD-2** | File-per-session is the isolation unit; the worker pool is the cross-session throughput unit; group commit is the intra-file and burst unit. | The 8-session aggregate is only 1.7× the single-session rate, so sharding alone saturates; for one-conversation sessions the worker pool, not batching, gives throughput. Group commit still matters for multi-conversation files and bursts. A single DB is an opt-in "hub" backend, not the default. |
| **KD-3** | `Commit` returns only after the commit is durable **and** published; deferred commits are opt-in and limited to `latest`-history documents. | Preserves the storage-first invariant for everything that drives context; only cheap streaming progress may be ahead of storage (`spec.md:2019`). |
| **KD-4** | No per-key gate graph; the reservation view (published state + `pendingReq`, both `view`-guarded) satisfies every callback read under the line, except `Recover`, which is a line-held synchronous commit (`CommitSync`) that routes through the **same coordinator** as `Commit`. | A gate graph would deadlock against publication (§5.2.3). `Recover` must observe an earlier recovery's close, so it holds the line across a coordinator `WaitSync` (which ignores its context and returns only after publication; rare, once per turn), making the one-`turn_end` guarantee unconditional. Routing it through the coordinator — never a direct `CommitBatch` — keeps the per-store single-writer invariant (§5.2.4), and it mirrors `Commit`'s `closed`/`ctx.Err()` guards and `recordReservedReqs`, so it is not a second, weaker commit path. The hot path stays off the line. `pendingReq` is cleared by publication under `view`, so it cannot leak. Add keys if a hazard appears. |
| **KD-5** | The materialized tables are the source of truth; `wf_commits` is an ordered audit index. | The code already stores only record IDs in `wf_commits` (`sqlite.go:171`); the design makes the drift explicit and corrects `docs/013:89`. Repair and checksums work on the materialized rows. |
| **KD-6** | `synchronous=NORMAL` is the default; `FULL` is opt-in and documented as the power-loss guarantee. | `kill -9` is the crash model that matters for a local coding agent and `NORMAL` survives it without corruption; `FULL` costs an `fsync` per batch and is for compliance. |
| **KD-7** | Ownership is `flock`, authoritative; the catalog lease is operator metadata only. | `flock` is released by the kernel on process death, so recovery is never blocked; there is no lease-based takeover on a local filesystem. The lease gives `wf session show` a visible owner. |
| **KD-8** | Read path is incremental: per-conversation ordered index, `(conv, convSeq)` context cache, bounded tail (512), reset `context_floor`, shared immutable view. | Removes the O(n log n) per turn and O(history) open that make long sessions degrade; the v1 floor is the newest reset (compaction lands with 0202), so the active context is exact. |
| **KD-9** | Schema stays at version 1 for additive changes; version 2 only for `auto_vacuum`/compression, with an explicit `VACUUM` migration. | Additive `ALTER TABLE` is readable by older binaries, so a mixed fleet does not brick; breaking changes are rare and explicit. |
| **KD-10** | Postgres and a single shared DB are deferred with explicit triggers; no multi-host writes in v1. | Local-first is the product position (`docs/011`); the `Storage` interface keeps the door open without paying the operational cost now. |
| **KD-11** | Retention is an explicit operator action (`prune`), not automatic; compaction only moves the `context_floor`. | Silent pruning would break a user's expectation of full history and D1.1 replay; an explicit archive-then-delete keeps the loss visible and reversible. |
| **KD-12** | Redaction is injected (`WithRedactor`) and runs in `Tx.Append`/`PutDocument` before serialization. | The durable layer is the single choke point every transcript write passes through; a `wfcore.SecretRedactor` value (0504) keeps the import surface clean. Redacting later leaves a window where a secret is on disk (`docs/006` D6.3). |
| **KD-13** | `Commit` reserves `Seq`/IDs at admission and burns them on failure. | Two commits admitted before publication would otherwise mint identical `Seq`/IDs; advancing at admission keeps IDs unique and publication order equal to reservation order. Gaps are tolerated by `Load` (`MAX(...)`). |

---

## PR Plan

The plan is ordered so each PR is independently reviewable, mergeable, and revertible, and it maps
1:1 to the rollout table (§11). PRs 1–2 are pure read-path wins with no format or semantic change.
PRs 3–5 are the write-path core (coordinator, then off the line, then deferred commits). PRs 6–11
are operator/robustness surfaces. PR 12 is fork. PR 13 is the CLI/observability surface and the
only one that marks a scorecard criterion green (the **SOTA-verified gate**).

### PR 1 — Read path: per-conversation index and context cache

- **Files:** `internal/wfdurable/session.go`, `internal/wfdurable/context.go`, new
  `internal/wfdurable/index.go`, new `internal/wfdurable/cache.go`;
  `tests/wfdurable/read_path_test.go`.
- **Depends on:** none.
- **Changes:** Replace `orderedEntries`' per-call `sort.Slice` with an append-only
  `ConversationIndex`; add `ContextCache` keyed by `(conv, convSeq)` invalidated only on commits
  that touch the conversation; return a shared immutable view. Property test `cached ==
  recomputed` and a benchmark showing the removed sort.

### PR 2 — Incremental load, paging, and idle unload

- **Files:** `internal/wfdurable/types.go` (`LoadOptions`), `internal/wfdurable/sqlite.go`
  (`LoadIncremental`, `EntriesBefore`), `internal/wfdurable/session.go`
  (`EntriesPage`, tail cap 512, idle unload), `internal/wfdurable/context.go` (`context_floor`);
  `tests/wfdurable/load_test.go`, `tests/wfdurable/bench_test.go`.
- **Depends on:** PR 1.
- **Changes:** Load only the tail per conversation plus documents/submissions/meta; page older
  entries on demand; unload idle sessions (drop tail + close `sql.DB`) and reopen on demand
  (`maxOpenSessions` LRU); `Load()` remains a full-load wrapper.

### PR 3 — Commit coordinator and `CommitBatch` (line held)

- **Files:** new `internal/wfdurable/coordinator.go`, `internal/wfdurable/batch.go`;
  `internal/wfdurable/types.go` (`BatchStorage`, `CommitOptions`, `WF7012`);
  `internal/wfdurable/memory.go` (`CommitBatch`); `internal/wfdurable/sqlite.go` (`CommitBatch`
  with savepoints); `internal/wfdurable/session.go` (route through the coordinator, line still
  held); `internal/wferr/wferr.go` (`WF7012`); new `internal/wfdurable/metrics.go` (minimal
  counters); `tests/wfdurable/batch_test.go`, `tests/wfdurable/coordinator_test.go`.
- **Depends on:** PR 1 (index) and PR 2 (load).
- **Changes:** Introduce the process-wide coordinator with the per-store single-writer pool, the
  bounded queue, priority, and the bytes cap; the line is still held across the write (no semantic
  change). Declares `WF7012 commit_queue_full`. Adds a minimal metrics shim (commit counter +
  histogram) so p99 is measurable from this PR. Flag `session.sqlite.group_commit` (default on).

### PR 4 — Storage off the line and the reservation view

- **Files:** `internal/wfdurable/session.go` (reservation at admission, `Tx.entBase`/`subBase`,
  `CommitSync`), new `internal/wfdurable/view.go` (published `view` lock + reservation view), new
  `internal/wfdurable/reservation.go`; `internal/wfdurable/coordinator.go` (ordered publication,
  `done` after publish); `internal/wfdurable/context.go` (stale-prefix read);
  `tests/wfdurable/reservation_test.go`, `tests/wfdurable/publication_test.go`,
  `tests/wfdurable/concurrency_test.go` (concurrent `Recover`).
- **Depends on:** PR 3.
- **Changes:** Reserve `Seq`/IDs at admission and enqueue under the line; release the line before
  the write; publish under `view` in `Seq` order; `Append`/`Admit` mint from the reserved bases;
  `Admit` reads `pendingReq` under `view`. `Recover` uses `CommitSync`, which shares `Commit`'s
  admission code and guards (`closed`/`ctx.Err()`/`recordReservedReqs`) but enqueues through the
  same coordinator and waits on `WaitSync` (publication, ignoring `ctx`) with the line held —
  keeping the per-store single-writer invariant (§5.2.4) and closing a turn once under N concurrent
  recoveries, including after a cancelled `Recover`. This is the only PR that changes concurrency
  semantics, so it carries the randomized-interleaving oracle test, the 32-way concurrent-`Recover`
  test, a `Recover`-after-`Close` `WF7000` test, a cancelled-`Recover`-then-`Recover` test, a
  `Recover` overlapping an async batch on the same store, and a `-race`
  `Context`-during-publication test.

### PR 5 — Deferred commits and `Flush`

- **Files:** `internal/wfdurable/session.go` (`CommitOptions.Persist`, `Session.Flush`),
  `internal/wfdurable/coordinator.go` (held-document store + `withinMs` deadline),
  `internal/wfdurable/context.go` (`wf.live` watch); `tests/wfdurable/deferred_test.go`.
- **Depends on:** PR 4.
- **Changes:** Implement `PersistDeferred` for `latest`-history documents only, the hold rules, the
  `withinMs` deadline, and `Flush`/`Close` draining. Flag `session.sqlite.deferred`.

### PR 6 — Durability knobs and lifecycle pragmas

- **Files:** `internal/wfdurable/sqlite.go` (pragmas, checkpoint on close, `incremental_vacuum`),
  `internal/wfdurable/session.go` (`Stats`), new `internal/wfdurable/maintenance.go`;
  `tests/wfdurable/lifecycle_test.go`.
- **Depends on:** PR 3.
- **Changes:** `synchronous` config, `journal_size_limit`, `wal_autocheckpoint`,
  `auto_vacuum=INCREMENTAL`, `Close` truncates the WAL, `Stats`. Tests assert WAL size bounds and
  that `FULL` survives a simulated crash.

### PR 7 — Session catalog (local per host)

- **Files:** new `internal/wfdurable/catalog.go`, `internal/wfdurable/catalog_schema.go`;
  `internal/wfdurable/manager.go` (`ListInfo`, `Stats`); `internal/wfsession/sqlite.go`
  (catalog path; `sqlite.go:74` `schema_ahead` rename → `WF7010`);
  `internal/wferr/wferr.go` (`WF7010` `schema_ahead`);
  `tests/wfdurable/catalog_test.go`, `tests/wfsession/catalog_plugin_test.go`.
- **Depends on:** PR 6.
- **Changes:** `catalog.db` (one per session dir) with the `sessions` table + FTS; create/update on
  open/close/heartbeat; `Manager.ListInfo` returns `[]SessionInfo`; `List` stays ids-only;
  `Manager.Stats`. Heartbeat only for active owners. Flag `session.sqlite.catalog`.

### PR 8 — Ownership (`flock`), read-only handles, FD budget

- **Files:** new `internal/wfdurable/lock_unix.go`, `internal/wfdurable/lock_other.go`;
  `internal/wfdurable/manager.go` (`OpenRead`, `statfs` pre-open check), new
  `internal/wfdurable/fd.go` (`maxOpenSessions` LRU), `internal/wfdurable/catalog.go`
  (`owner_*`, `lease_until`); `internal/wferr/wferr.go` (`WF7004`, `WF7008`, `WF7014`);
  `tests/wfdurable/multiprocess_test.go`.
- **Depends on:** PR 7.
- **Changes:** `flock` write ownership; `OpenRead` with `LOCK_SH` + `query_only`; the lease as
  operator metadata; the network-filesystem `statfs` refusal; the FD/connection budget with a
  measurement of 1,000 concurrently open sessions. Tests spawn two processes.

### PR 9 — Failure semantics: failed state, quarantine, repair

- **Files:** `internal/wfdurable/session.go` (`Failed`), `internal/wfdurable/sqlite.go`
  (error mapping `SQLITE_FULL`/`IOERR`/`BUSY`), new `internal/wfdurable/check.go`
  (`Check`/`Repair`), `internal/wfdurable/catalog.go` (`status`); `internal/wferr/wferr.go`
  (`WF7005`, `WF7006`, `WF7007`); `tests/wfdurable/fault_test.go`, `tests/wfdurable/crash_test.go`.
- **Depends on:** PR 8.
- **Changes:** Fatal storage error fails the session; the `kill -9` matrix at boundaries B1–B7
  (B8 is PR 11); quarantine after 3 failed recoveries; `Check`/`Repair`. Carries the D4.2
  crash-matrix evidence for NORMAL.

### PR 10 — Checksums and compression (v2 migration)

- **Files:** `internal/wfdurable/sqlite.go` (checksum column, `0` = unverified, verify on load;
  compression), new `internal/wfdurable/blob.go`; `internal/wferr/wferr.go` (`WF7011`);
  `tests/wfdurable/checksum_test.go`, `tests/wfdurable/migration_test.go`.
- **Depends on:** PR 9.
- **Changes:** crc32c per entry/document row; verify only non-zero checksums; compress
  `model`/`data` > 4 KB with stdlib `flate`; **bump `schema_version` to 2** with an explicit
  `VACUUM` migration and a migration test. `docs/012` updated.

### PR 11 — Export, prune, backup

- **Files:** new `internal/wfdurable/export.go`, `internal/wfdurable/prune.go`;
  `internal/wfdurable/manager.go` (`Export`, `Prune`, `Delete`); `internal/wfdurable/sqlite.go`
  (`VACUUM INTO`); `tests/wfdurable/export_test.go`, `tests/wfdurable/prune_test.go`,
  `tests/wfdurable/crash_test.go` (B8).
- **Depends on:** PR 10.
- **Changes:** `VACUUM INTO` snapshots; JSONL export; archive-then-delete prune with a
  `pruned_before` watermark and `WF7009 pruned_history`; delete with `--force`; the B8 crash
  boundary. Prune/compact take the write lease; export/check are read-only.

### PR 12 — Fork and conversation records

- **Files:** new `internal/wfdurable/conversation.go` (`ConversationRecord`, parent/at);
  `internal/wfdurable/session.go` (`Fork`), `internal/wfdurable/context.go` (follow the parent
  chain up to `at`), `internal/wfdurable/manager.go` (session fork: new file + prefix copy);
  `tests/wfdurable/fork_test.go`.
- **Depends on:** PR 2 (paging) and PR 7 (catalog).
- **Changes:** conversation-level fork (same file, `parent` + `parent_at`) and session-level fork
  (new file, copy the prefix); context derivation follows the parent chain; tests for `at`
  semantics and replay.

### PR 13 — CLI, control ops, and observability (SOTA-verified gate)

- **Files:** `internal/wfcli/cli.go` (session verbs), new `internal/wfcli/session.go`;
  `internal/wfdurable/metrics.go` (histograms, `status --json` fields); `internal/wfengine/engine.go`
  (trace spans); `tests/wfcli/session_test.go`, `tests/wfdurable/bench_test.go` (matrix),
  `scripts/bench.sh`; `docs/013` update.
- **Depends on:** PR 12.
- **Changes:** `wf session …`, `session.*` ops (0701/0004 dependency), `--session`/`--durability` on
  `wf run`, metrics/tracing, `status --json` (with `open_sessions`/`fd_count`/`rss_bytes`), and the
  benchmark matrix checked into `benchmarks/results/`. **This is the only PR that marks a scorecard
  criterion green**: it publishes the on/off coordinator numbers and the 64/256-session saturation
  data that turn the §5.2.7 and §4.2 projections from `SOTA-design` into `SOTA-verified`.
