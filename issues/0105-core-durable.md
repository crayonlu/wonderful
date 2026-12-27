# 0105 — core.durable: 存储优先的会话内核（SQLite 主后端）

| 字段 | 值 |
|---|---|
| ID | 0105 |
| 插件 id | `core.durable` / `session.sqlite` |
| 插件类型 (PluginKind) | SessionStore |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0101 |
| blocks | #0102, #0202, #0401, #0503 |
| labels | `area:session`, `type:plugin`, `D1.1`, `D4.2` |

## 1. 背景与目标

会话内核是“上下文正确性”的 ground truth。旧设计（message 事件 + `StateLeaf`）只能重放消息，plan/todo/subagent/model/effort 仍在内存里，进程一死就丢。本 issue 改为 `pi-durable` 的 mutation-line 模型：**一次 commit 跨 entry/document/submission 原子提交，先落盘再展示，engine 每一步都从已提交状态继续**。

目标：SQLite 主后端；不可变 entry；可变 document；持久 submission；崩溃后确定性恢复；`Replay == Sent`。覆盖 D1.1（`docs/006-sota-scorecard.md:18`）与 D4.2（`:59`）。设计决策见 `docs/013-durable-engine.md`；多 session 吞吐与并发架构见 `docs/014-durable-multisession.md` 与 `docs/design/durable-multisession-full.md`。

## 2. 参考实现剖析

- **pi-durable**：一个 Session 拥有唯一 mutation line，commit 跨所有记录原子（`refs/pi/packages/durable/docs/spec.md:42`）；四类记录：entry（不可变 transcript）、document（可变 JSON）、task（持久状态机）、submission（持久输入）（`refs/pi/packages/durable/docs/spec.md:94`）。entry 携带 `model` 消息，`head`/`edits` 决定上下文（`refs/pi/packages/durable/docs/spec.md:302`）；`pi.agent` 存 model/thinking level/tools/cwd（`refs/pi/packages/durable/docs/spec.md:922`）；`pi.live` 存 run/generation/tools/compactions（`refs/pi/packages/durable/docs/spec.md:5420`）。崩溃后 `resume()` 从 task checkpoint 继续；无法重放的 tool 得到 interrupted 错误结果（`refs/pi/packages/durable/README.md:116`）。
- **deepseek-harness**：append-only 日志 + `deriveMessages()`（`refs/deepseek-harness/docs/subsystems/core.md:409`）；读取只返回合法连续前缀，撕裂尾部不返回（`refs/deepseek-harness/docs/subsystems/persistence.md:57`）；已提交事件永不改写（`:69`）；flush 是唯一 durability barrier（`:82`）；resume 计算 `interruptedTurnClosers` 补缺失工具错误与 `turn/end{interrupted}`（`:108`）。
- **claude-code-analysis**：transcript 是事件流日志而非可变快照（`refs/claude-code-analysis/analysis/04i-session-storage-resume.md:61`）；批量 `appendToFile`，权限 0600/0700（`:141`、`:154`）。
- **pi**：一次 commit 跨 record/document 原子，只有已提交状态可见（`refs/pi/packages/durable/docs/spec.md:38`）；投影为无结果调用合成错误结果，丢弃无前置调用的结果（`:325`）。

小结：pi-durable 的记录模型与 SQLite/JSONL 后端最完整；dsh 的前缀读取与 interrupted closers 最严谨；cca 证明事件流 + 批量追加可行。wonderful 取 pi-durable 的记录模型 + dsh 的恢复语义，用 SQLite 主后端落地，并把“请求 == 已提交上下文”变成机械测试。

## 3. wonderful 的 SOTA 设计

- **记录模型**（`internal/wfdurable`）：
  - `Entry{ID, Conversation, Kind, Model []message.Message, Data, Gen, ByTask, Seq}`：不可变；`Model` 是该 entry 对 provider 请求的精确贡献。
  - `Document{Conversation, Kind, Version, Value, UpdatedSeq}`：带类型的可变状态；`wf.agent` 存 model/effort/system/max_turns。
  - `Submission{ID, Conversation, RequestID, Kind, Content, Status, Seq}`：`requestID` 幂等。
  - 下一增量：`Task{ID, Conversation, Kind, Phase, Checkpoint, Owner, Status}`。
- **Session**：`Open(Storage)` 加载物化视图；`Commit(fn)` 串行分配 Seq、原子写 storage、成功后应用内存；失败不应用。`Recover(conv)` 幂等关闭撕裂 turn：补缺失 tool result、追加 `turn_end{interrupted}`；孤立 result 报 `WF4002`，绝不静默丢弃。
- **上下文派生**：entry 按 Seq 合并；reset 清空；assistant 后的 tool calls 与 results 按调用序紧邻；缺失 result 合成错误；compaction head 留给 #0202。
- **Engine 接缝**：`wfcore.TurnLog`（Recover / NextGeneration / Messages / RecordAssistant / RecordToolResults / RecordTurnEnd）；`engine.default` 在每次 request 前 `Recover` + 派生，assistant/tool results/turn end 全部 commit 后才继续。`TurnCtx.Log == nil` 时保留旧内存路径。
- **SQLite**：`wf_commits`（append-only 源）、`wf_entries`、`wf_documents`、`wf_submissions`、`wf_meta`；一个事务写 commit 行 + 所有物化行；WAL + `synchronous=NORMAL`。
- **错误码**：`WF7000` session closed、`WF7002` storage failure、`WF7003` invalid record，沿用 `WF7001` schema/plugin 图不可重放。
- **更强点**：dsh 只有消息日志；cca 是闭源 transcript；pi-durable 是 TS/Node。wonderful 在 Go/SQLite 上把“原子 commit + 请求等价 + 幂等恢复 + model/effort 持久化”同时做成 AC。

## 4. 接口与契约

```go
// wfdurable (sketch)
type Storage interface {
	Load() (*State, error)
	Commit(*Commit) error
	Close() error
}

type Session struct{ /* mutation line */ }
func Open(Storage) (*Session, error)
func (s *Session) Commit(ctx context.Context, fn func(*Tx) error) (Seq, error)
func (s *Session) Context(ConversationID) ([]message.Message, error)
func (s *Session) Recover(ctx context.Context, ConversationID) (int, error)
func (s *Session) Agent(ConversationID) AgentState
func (s *Session) SetAgent(ctx context.Context, ConversationID, AgentState) error

// wfcore
type TurnLog interface {
	Recover() error
	NextGeneration() message.Generation
	Messages() ([]message.Message, error)
	RecordAssistant(gen message.Generation, a message.ItemAssistant, calls []message.ItemToolCall) error
	RecordToolResults(gen message.Generation, results []message.ItemToolResult) error
	RecordTurnEnd(gen message.Generation, reason ExitReason) error
}
```

```toml
[plugins.options.session.sqlite]
dir = "~/.local/state/wonderful/sessions"   # one DB per session
session_id = "root"
```

`path`/`WF_SESSION_DB` remains for a single legacy file; its directory becomes
the session dir and its base name the root id.

不变量：
1. 一个 commit 跨 entry/document/submission 原子。
2. 已提交 entry 字节不变；ID 不复用。
3. 请求上下文只来自已提交 entry。
4. 任意崩溃点恢复后仍是合法请求。
5. `requestID` 重复不产生第二个 submission。

## 5. 验证方法

L2 conformance：Memory/SQLite 的 commit/load/reopen/migration；L3 引擎 fake provider：请求 == 已提交上下文；L6 崩溃注入：assistant 后/工具后/turn end 前 kill，`Recover` 后请求合法；L7 随机 entry/截断；L8 SQLite 吞吐。

## 6. 测试方案

- `TestSQLiteReopenPreservesContextAndDocs`（AC-01）
- `TestEngineCommitBeforeContinue`（AC-02、AC-06）
- `TestContextSynthesizesMissingResultAndReset`（AC-03、AC-07）
- `TestRecoverClosesInterruptedTurnIdempotently`（AC-04）
- `TestSubmissionRequestIDIdempotent`（AC-05）

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0105-01 | SQLite 重开后 entries/documents 与关闭前一致 | `TestSQLiteReopenPreservesContextAndDocs` | ✅ |
| AC-0105-02 | 每次 provider 请求 == 当时已提交 entry 派生出的 messages | `TestEngineCommitBeforeContinue` | ✅ |
| AC-0105-03 | 缺失 tool result 合成错误结果；孤立 result 报 `WF4002` | `TestContextSynthesizesMissingResultAndReset` | ✅ |
| AC-0105-04 | 任意崩溃点恢复幂等，恢复后请求合法 | `TestRecoverClosesInterruptedTurnIdempotently` | ✅ |
| AC-0105-05 | `requestID` 去重，重启后不产生第二个 submission | `TestSubmissionRequestIDIdempotent` | ✅ |
| AC-0105-06 | model/effort 存在 `wf.agent` 并传入 provider | `TestEngineCommitBeforeContinue` | ✅ |
| AC-0105-07 | reset 清空活动上下文，历史 entry 保留 | `TestContextSynthesizesMissingResultAndReset` | ✅ |
| AC-0105-08 | `wf.live` 运行状态与 task 记录（document 层 + engine 接线） | `TestLiveStateDeferredAndPersisted`、`TestTaskLifecycleAndCheckpoint`、`TestAbortCascadesOwnerTasks`、`TestEngineWritesLiveAndTaskRecords` | ✅ |
| AC-0105-09 | 迁移链 v0→vN 与旧代不可变（事务、有序、幂等、版本追踪，未来版本拒绝 `WF7010`） | `TestMigrationChainV0ToVNAndLegacyImmutability`、`TestMigrationRejectsFutureVersion`、`TestMigrationIsIdempotentAcrossReopens`、`TestMigrationChainOrderAndTransactionality` | ✅ |
| AC-0105-10 | 并发 commit 串行、并发 Recover 只关闭一次、Context 读快照无竞态 | `TestConcurrentCommitsSerializeMemory`、`TestConcurrentCommitsSerializeSQLite`、`TestConcurrentRecoverClosesTurnOnce`、`TestConcurrentContextReadsSeeCommittedSnapshots` | ✅ |
| AC-0105-11 | 多 session 并行写：每 session 独立库文件，Manager 打开/列出/重开，互不阻塞 | `TestParallelSessionsHaveIndependentWriters`、`BenchmarkParallelSessionsCommit` | ✅ |
| AC-0105-12 | 写路径 admission/publication 分离：line 外等待存储、并发 admission 可继续、per-store 批次按 Seq 发布、队列满 `WF7012`、结果未知 `WF7007` | `TestAdmissionRunsWhileEarlierBatchIsInFlight`、`TestBatchesPublishInSeqOrderPerStore`、`TestBackgroundQueueFullWF7012` | ✅ |
| AC-0105-13 | 增量加载/分页/tail/idle unload：长历史 Context 与全量一致、`EntriesPage` 可取旧条目、detached 空闲会话被卸载后可重开、resident 上限驱逐 | `TestIncrementalLoadKeepsContextExactWithReset`、`TestContextPagesWithoutReset`、`TestIdleUnloadReopens`、`TestResidentCapEvictsUnattached` | ✅ |
| AC-0105-14 | deferred commits + `Flush`：doc-only 提交立即可见、Flush/WithinMS 落盘、带 entry 时回退 immediate | `TestDeferredDocsVisibleBeforeStore`、`TestDeferredWithinMSFlushes`、`TestDeferredWithEntriesFallsBackToImmediate` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| 原子 multi-record commit | pi-durable 有，dsh 无 document/task | SQLite 事务覆盖 commit 行与物化表 |
| Replay == Sent | pi-durable 有，dsh 由 deriveMessages | entry 携带精确 `Model`，请求等价测试 |
| 崩溃恢复 | dsh interrupted closers，pi-durable task checkpoint | `Recover` 幂等 + `turn_end` 标记 |
| 运行时状态 | pi-durable documents，dsh seams | `wf.agent` 已落地，`wf.live`/task 下一增量 |
| 主存储 | pi-durable 多后端 | SQLite WAL 主后端 |

## 9. 溯源

- `refs/pi/packages/durable/docs/spec.md:42`, `:94`, `:302`, `:325`, `:922`, `:5420` — mutation line、记录模型、entry 上下文、投影、agent、live。
- `refs/pi/packages/durable/README.md:116` — persist/resume 与 interrupted 语义。
- `refs/pi/packages/durable/docs/group-commit.md:9` — 单写线与 group commit。
- `refs/deepseek-harness/docs/subsystems/core.md:409` — append-only 与 deriveMessages。
- `refs/deepseek-harness/docs/subsystems/persistence.md:57`, `:69`, `:82`, `:108` — 前缀读取、不可改写、flush barrier、interrupted closers。
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:61`, `:141`, `:154` — 事件流日志与批量追加。
- `docs/013-durable-engine.md` — 本 issue 的设计决策与 AC。
- [unverified] pi-durable 的 group commit 在 SQLite 上的具体吞吐数字未在本机复测，本 issue 只引用其语义。

## 10. 风险与回滚

风险：SQLite 写放大与单写者吞吐；缓解：WAL、group commit（后续）、每 commit 批量写。记录模型迁移会让旧会话不可读；缓解：schema_version 拒绝未来版本，旧代文件保留。回滚：engine 的 `TurnCtx.Log == nil` 保留内存路径；禁用 `session.sqlite` 后内核不参与，现有插件测试不受影响。后续项：`wf.live`、task scheduler、`session.jsonl` 导出、计划/待办/subagent 迁移到 document/task。
