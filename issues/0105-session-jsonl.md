# 0105 — session.jsonl: 会话存储（append-only 日志 / 重放 / 迁移）

| 字段 | 值 |
|---|---|
| ID | 0105 |
| 插件 id | `session.jsonl` |
| 插件类型 (PluginKind) | SessionStore |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | #0101 |
| blocks | #0202, #0503 |
| labels | `area:session`, `type:plugin`, `D1.1`, `D4.2` |

## 1. 背景与目标

会话日志是"上下文正确性"的 ground truth。可观察故障：进程在任意字节处被 kill 后重开，日志尾部半行导致整场会话不可读；重放得到的 messages 与当时真正发给模型的请求不一致（压缩、工具结果乱序、fork 截断）；发布过的格式被原地改写，老会话无法重放；rewind 后副作用未披露；FTS 索引损坏后无法恢复。

目标：实现 append-only JSONL 事件树 + state leaf，`Replay(log) → Projection` 必须等于真正发出的 messages（逐字节）；任意字节边界可恢复；迁移链 v0→vN 且已发布代不改写；会话头记录完整 plugin 图（id+version）供重放；rewind 安全；FTS 索引可重建。覆盖 D1.1（`docs/006-sota-scorecard.md:18`）与 D4.2（`:59`）。

## 2. 参考实现剖析

- **deepseek-harness**：`Session` 是 append-only `SessionEvent` 日志，消息历史由 `deriveMessages()` 派生（`refs/deepseek-harness/docs/subsystems/core.md:409`–`:410`）。持久化层规定：读取只返回合法连续前缀，"撕裂的物理尾部永不返回"（`refs/deepseek-harness/docs/subsystems/persistence.md:57`）；追加的首事件 seq 必须等于 stored next-seq，已提交事件永不改写（`:69`）；只有 `flush` 解析后才承诺跨崩溃存活（`:72`）；`flush` 是唯一 durability barrier（`:82`）。崩溃恢复的配合方式：resume 侧计算 `interruptedTurnClosers`（缺失工具错误、未闭合 `step/end`、合成 `turn/end{reason:interrupted}`）并通过同一写句柄追加（`:108`–`:110`）；`interrupted` 是唯一不由 loop 发出的 `TurnEndReason`（`:110`）。格式版本由单一常量控制，已接受 schema 与迁移记录不可变（`refs/deepseek-harness/docs/session-format-status.md:20`、`:35`），发布记录与 writer 版本分离（`:22`、`:45`）。已提交代路径永不重命名/替换/删除，迁移链是静态相邻步骤（`refs/deepseek-harness/docs/architecture.md:128`）。`tool/call` 保留模型原始 JSON 参数字符串，`tool/result` 带 `isError`（`refs/deepseek-harness/docs/subsystems/session.md:104`、`:120`）；`deriveMessages()` 返回的数组每次是新鲜快照、内部消息 deep-frozen（`:653`–`:668`）。

- **claude-code-analysis**：transcript 被明确设计为"事件流日志而非可变快照"（`refs/claude-code-analysis/analysis/04i-session-storage-resume.md:61`、`:67`）；`isTranscriptMessage()` 只认 user/assistant/attachment/system，把 progress 排除在主链外（`:76`–`:89`）；写盘先入内存队列再批量 `appendToFile`，权限固定 0600/0700（`:141`、`:154`、`:172`）。属闭源第三方分析，仅作行为对照。

- **pi**：`Session` 的原子性写在 spec 中：一次 commit 跨 record/document 原子，只有已提交状态可见（`refs/pi/packages/durable/docs/spec.md:38`、`:61`）；可见进度均为 durable，except deferred（`:73`–`:77`）。投影规则明确要求"为每个无结果的调用合成错误结果，并丢弃无前置调用的结果"（`:325`），并要求只有首条 system 消息移到最前以保证重放得到相同 sections/tools（`:343`）。写入器维护单一 mutation line、按 line order 发布（`refs/pi/packages/durable/src/session/writer.ts:1`、`:9`）。行扫描器增量处理 BOM 与 UTF-8（`refs/pi/packages/durable/src/env/line-scan.ts:11`、`:15`、`:40`）。崩溃后 `resume()` 继续未完成工作（`refs/pi/packages/durable/README.md:127`）。

小结：dsh 的 durability barrier 与不可变代最严谨；pi 的投影规则最贴近"重放等于发送"；Claude Code 证明批量追加 + 排净 UI 状态可行。wonderful 组合三者，但把"重放等于发送"变成与 fake provider 记录逐字节比对的 AC。

## 3. wonderful 的 SOTA 设计

```go
// sketch
type SessionHeader struct {
    Version     uint32          // 当前 writer
    PluginGraph []PluginVersion // 完整 id+version
    CreatedAt   uint64
}
type PluginVersion struct {
    ID      PluginId
    Version semver.Version
}

type LogEntry interface{ logEntry() }          // 每行一个 JSON
type SessionEntry struct{ Event SessionEvent } // 0101/0104 的 durable 事件
type StateLeaf struct {
    Key   string
    Value JsonValue
}
type Checkpoint struct{ Seq uint64 }

func Replay(log []LogEntry) (Projection, error)
func Migrate(from, to uint32, log []LogEntry) ([]LogEntry, error)
```

- **追加与崩溃安全**：文件以 `O_APPEND` 打开，每行以 `\n` 结尾并跟 `fsync` 或 `flush` barrier；读取时只接受以 `\n` 结尾的完整 UTF-8 行，尾部落单字节丢弃并计 `WF7011`，不改写已提交行。写入前用 `write mutex` 保证单写者。
- **重放等于发送**：`Replay(log)` 调用 0101 的 `Project()`，产出 `[]Message`；L5 测试把 fake provider 实际收到的请求逐字节序列化后与之一致（D1.1）。并行工具结果按调用序写回（0102），压缩只在 `Summary` 处插入（0101）。
- **迁移链**：`Migrate(v, v+1)` 是纯函数，每次生成新版本文件（`.vN.jsonl`），旧文件永不改写；已发布代即使 writer 升级也保留。格式版本与发布状态分离，对齐 dsh 的 writer/release 双记录。
- **plugin 图**：会话头记录 `(id, version)` 全量；重放时若当前二进制无法重建该图，返回 `WF7002` 而非静默降级（`docs/003-plugin-abi.md:92`–`:95`）。
- **rewind / FTS**：rewind 以 `Generation` 为界截断投影但不删日志，并追加副作用披露事件；FTS 索引是可重建派生品，损坏时用 `rebuild-fts` 从日志重建。

错误码：`WF7001` 格式不支持、`WF7002` plugin 图不可重建、`WF7011` 尾部截断、`WF7012` 迁移链断裂。

## 4. 接口与契约

```toml
[plugins.session.jsonl]
path = "~/.wf/sessions"
flush = "per-turn"          # per-event | per-turn | manual
fsync = true
retain_versions = "all"     # 已发布代不改写
```

契约：
1. `Append()` 只追加；已提交行在本会话生命周期内字节不变。
2. `Replay(log).Messages()` 与引擎实际发出的请求逐字节相等（同一 binary + config + plugin 图）。
3. 任意字节边界 kill 后重开：接受完整行前缀，丢弃尾部不完整行，不损坏之前的状态。
4. 迁移产物写新版本文件，旧文件保留；`Migrate` 链相邻且可组合。
5. 会话头 plugin 图是重放输入的一部分；缺失或不可重建 ⇒ `WF7002`。

## 5. 验证方法

L4 真实二进制对 fake provider 跑脚本场景，落盘 NDJSON；L5 把 `Replay(log)` 的 `Messages()` 与 fake provider 记录的请求逐字节比对；L6 在写入任意字节处 kill 进程后重开，断言其余完整行可读、尾部可丢弃；L7 随机生成事件序列 + 随机截断位置，断言前缀安全；L2 用 SessionStore conformance 跑 append/replay/migration round-trip；L1 测迁移函数与 FTS 重建。

## 6. 测试方案

- **L1** `session::tests::migrate_v0_to_v1_is_pure`、`session::tests::fts_rebuild_from_log`、`session::tests::header_plugin_graph_roundtrip`。
- **L2** `session::conformance::append_replay_roundtrip`、`session::conformance::migration_chain`。
- **L3** `integration::replay_equals_recorded_requests`。
- **L4** `e2e::kill_at_byte_boundary_then_resume`、`e2e::rewind_keeps_log_and_discloses_side_effects`。
- **L5** `golden::session_replay_v1`、`golden::event_stream_v1`。
- **L6** `fault::torn_tail_discarded`、`fault::plugin_graph_unavailable_is_wf7002`。
- **L7** `proptest::any_byte_boundary_recoverable`、`proptest::replay_deterministic_over_random_histories`。
- **L8** `bench::replay_50_turn_session`（与 1002 共享）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0105-01 | `Replay(log).Messages()` 与 fake provider 记录的请求逐字节相等（100% fixture） | `integration::replay_equals_recorded_requests`、`golden::session_replay_v1` | ⬜ |
| AC-0105-02 | 在任意字节边界 kill 后重开，完整行全部可读、尾部不完整行被丢弃 | `proptest::any_byte_boundary_recoverable`、`e2e::kill_at_byte_boundary_then_resume` | ⬜ |
| AC-0105-03 | 迁移链 v0→vN 可组合，旧代文件字节不变 | `session::conformance::migration_chain`、`session::tests::migrate_v0_to_v1_is_pure` | ⬜ |
| AC-0105-04 | 会话头含完整 plugin 图；不可重建时返回 `WF7002` 而非降级 | `fault::plugin_graph_unavailable_is_wf7002`、`session::tests::header_plugin_graph_roundtrip` | ⬜ |
| AC-0105-05 | rewind 不删日志且追加副作用披露；FTS 索引可从日志重建 | `e2e::rewind_keeps_log_and_discloses_side_effects`、`session::tests::fts_rebuild_from_log` | ⬜ |

## 8. 为什么这是 SOTA

对应 D1.1（`docs/006-sota-scorecard.md:18`）与 D4.2（`:59`）。参考实现中 pi/Claude Code 不发布"重放等于发送"契约，dsh 有 durability barrier 与不可变代但事件类型可声明合并扩展。wonderful 把重放等价性变成与 fake provider 请求逐字节比对的机械测试，并把崩溃安全变成随机字节边界的 fuzz 测试。SOTA 来自**公开且被测的确定性契约**，而不是"日志能恢复"。

## 9. 溯源

- `refs/deepseek-harness/docs/subsystems/core.md:409`, `:410`, `:472` — append-only 日志与派生历史、branded ID。
- `refs/deepseek-harness/docs/subsystems/persistence.md:57`, `:69`, `:72`, `:82`, `:108`, `:110`, `:362` — 前缀读取、不可改写、durability barrier、崩溃闭合。
- `refs/deepseek-harness/docs/session-format-status.md:20`, `:22`, `:35`, `:45` — writer/release 双记录与不可变 schema。
- `refs/deepseek-harness/docs/architecture.md:128` — 不可变代与相邻迁移链。
- `refs/deepseek-harness/docs/subsystems/session.md:104`, `:120`, `:491`, `:653` — 工具事件、头信息、投影快照。
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:61`, `:67`, `:76`, `:141`, `:154`, `:172` — 事件流日志、transcript 过滤、批量追加。
- `refs/pi/packages/durable/docs/spec.md:38`, `:61`, `:73`, `:325`, `:343` — 原子提交、合成错误结果、system 首条规则。
- `refs/pi/packages/durable/src/session/writer.ts:1`, `:9` — 单一 mutation line 与按序发布。
- `refs/pi/packages/durable/src/env/line-scan.ts:11`, `:15`, `:40` — BOM/UTF-8 增量行扫描。
- `refs/pi/packages/durable/README.md:109`, `:112`, `:127` — 条目序列与崩溃后 resume。
- `docs/003-plugin-abi.md:92`, `docs/006-sota-scorecard.md:18`, `:59` — plugin 图重放约束与 D1.1/D4.2。

## 10. 风险与回滚

风险：flush 过于频繁会拖慢吞吐；缓解：`flush = per-turn` 为默认，与 dsh 的 `session/flush` 检查点语义一致（`refs/deepseek-harness/docs/subsystems/persistence.md:82`）。迁移到新版本后老二进制无法读新文件；缓解：保留旧代文件、新代文件带版本号、拒绝未来版本并报 `WF7001`。plugin 图升级会让老会话无法重放；缓解：会话头锁定版本，必要时保留兼容 shim。回滚：可禁用 `session.jsonl` 并切换到另一 SessionStore 实现（若存在），但历史会话需迁移。后续项：与 0202 的压缩事件、0503 的 rewind 事件共用同一日志格式。
