# 0203 — memory.markdown-fts: memory store — file truth + FTS index + inbox proposals

| 字段 | 值 |
|---|---|
| ID | 0203 |
| 插件 id | `memory.markdown-fts` |
| 插件类型 (PluginKind) | MemoryStore |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | 0105 |
| blocks | 0204 |
| labels | `area:memory`, `type:plugin`, `type:memory-store`, `sota:D1.4` |
| SOTA level | SOTA-verified (AC-1..9 全绿，含跨进程与索引重建) |

> **Reuse-first (2026-12-20)**: SQLite FTS5 用 `modernc.org/sqlite`（pure Go，CGO-free，含 FTS5），不手写索引。见 `docs/012-library-decisions.md`。

## 1. 背景与目标

模型自发写“记忆”是长期会话里最容易产生隐性错误的路径：写进去的是错的、用户看不见、下个会话被悄悄注入 prompt。参考里要么模型直接写文件（Claude Code，无审核），要么由后台“dream”自动归纳（grok，用户最终看到的是空模板，本地先验 `~/Code/pi-go/docs/04-context-and-lifecycle-design.md` §1.1）。目标：

- **真源是 Markdown 文件**：`user` / `project` / `session` 三层目录；SQLite 只是可删可重建的派生物。
- **模型写入先进 inbox**：`memory` 工具发起的写入一律作为提案（`ADD|UPDATE|DELETE|NONE`）落到 `inbox.jsonl`，用户 `wf memory review` 接受/拒绝后才进真源；`auto_write = false` 默认（只有用户显式 `/remember` 才直写）。
- **写后读回**：写入返回前文件已落盘且 FTS 已更新，跨进程可读可搜（同 grok 修过的 “append 后必须立刻可搜”，`refs/grok-build/crates/codegen/xai-grok-memory/src/index.rs:1110-1122`）。
- **审计**：`memory_events(ts, actor, op, path, before_sha, after_sha)` 记录每次真源变更。
- **session 隔离**：session scope 的提案与条目只属于当前会话路径，不进其他会话的检索。

## 2. 参考实现剖析

- **claude-code-analysis**：目录不是数据库。`ENTRYPOINT_NAME='MEMORY.md'`、`MAX_ENTRYPOINT_LINES=200`、`MAX_ENTRYPOINT_BYTES=25_000`（`refs/claude-code-analysis/src/memdir/memdir.ts:34-38`），`truncateEntrypointContent` 先行截 200 行再在最后一个换行处字节截断（同文件 `57-90`）；`buildMemoryLines` 给模型“先写 topic 文件，再在 MEMORY.md 加索引行”的双步法提示（同文件 `199-220`）；`buildMemoryPrompt` 在同步路径读入口文件，超限即截（同文件 `272-300`）。召回不是全塞：`findRelevantMemories` 扫文件头 → 过滤 `alreadySurfaced` → 让 Sonnet 从 manifest 选，最多 5 个（`refs/claude-code-analysis/src/memdir/findRelevantMemories.ts:25-47`）。开关 `isAutoMemoryEnabled` 有 5 级优先级（`refs/claude-code-analysis/src/memdir/paths.ts:29-55`）。**无**审核队列：模型写入直接生效。
- **grok-build**：v2 是隔离的“主题 + 不可变观测 inbox”：每个 scope 拥有 `topics`、`observations/_inbox`、`archive`、生成的 `MEMORY.md` 与 durable state db（`refs/grok-build/crates/codegen/xai-grok-memory/src/v2.rs:1-6, 185-196`）；观测以原子发布写入 inbox（`v2.rs:225-282`）；`MEMORY.md` 预算由 config 固定、每个 writer 用同一预算保证“盘上文件 == 注入 prompt 的视图”（`v2.rs:118-145, 357-370`），`compact()` 仅标题索引 8 KB（`v2.rs:132-142`）；legacy 路径把文件放 `~/.grok/memory/<slug>-<hash8>/` 避免污染仓库（`refs/grok-build/crates/codegen/xai-grok-memory/src/storage.rs:1-4`）；写入有 `write_long_term` / `append_to_memory` / `save_remember_note`（`storage.rs:229, 256, 299`）。**无**用户 accept/reject 队列：观测进 inbox 后由 Dream 归纳进主题。
- **pi**：`core/tools/` 下没有 memory 工具（只有 bash/edit/read/grep/find/ls 等，`refs/pi/packages/coding-agent/src/core/tools/index.ts:1-40`），`core/` 里的 “memory” 只是内存内对象（如 `SessionManager.inMemory`）。**pi 无持久记忆子系统** → 这是参考集合中的空白。
- **deepseek-harness**：本 issue 未取正面证据；不引用。

**小结**：Claude Code 的入口截断与 manifest 召回、grok 的隔离 scope + 强制预算 / 原子发布是最佳借鉴；两者共同的缺口是“模型写入无需用户确认”。我们保留文件真源与预算，但把模型来源的写入全部导入 inbox。

## 3. wonderful 的 SOTA 设计

`internal/wfmemory`，一个 `MemoryStore` 插件，目录布局：

```
~/.wonderful/memory/
  user/    MEMORY.md  inbox.jsonl  topics/*.md  events.log   (migrated per-sha in sqlite)
  index.sqlite                                    (FTS + memory_events, 可删可重建)
<project>/.wonderful/memory/   project/ 同上（可入 git）
~/.wonderful/sessions/<sid>/memory/  session/ 同上（随会话）
```

- **真源**：`<scope>/MEMORY.md`（入口索引，只存链接 + 一行描述）+ `topics/<slug>.md`。任何 SQLite 文件删除后 `wf memory reindex` 从 Markdown 全量重建。
- **提案对象**：`Proposal{id, scope, action: Add|Update|Delete|None, target, text, reason, session_id, ts, status: Pending|Accepted|Rejected}`，追加写 `<scope>/inbox.jsonl`（`0600`），accept 时改写该行状态并合并进 `MEMORY.md`（UPDATE 保留旧条目为 `~~…~~ (superseded YYYY-MM-DD)`，DELETE 为删除线），随后触发该文件的 `reindex_content`。
- **写入路径**：`MemoryStore.Propose`（模型调用，永远进 inbox）；`MemoryStore.Remember`（`/remember` 或 CLI 显式，直写真源 + 记 `actor=user`）；`auto_write = true` 时 `propose` 等价 `remember`（仅显式开启）。
- **去重**：规范化文本（小写、折叠空白）做 SHA-256，与现有条目比对，命中只更新 `last_seen`。
- **页面预算**：`MEMORY.md` 注入前按 `max_lines=200` 与 `max_bytes=25000` 双截断（对齐 Claude Code 常量），超出部分只留标题索引；单文件 > 25 KB 时在行边界截断并写 `[truncated: N bytes]`。
- **安全**：`SafeJoin`（Clean → 解析符号链接 → 前缀检查，拒绝 `..`、`%2e`、NUL、指向根目录外的链接）；写入用 `flock` + 临时文件 rename；session scope 目录权限 `0700`，文件 `0600`。
- **审计**：`memory_events(id, ts, actor, op, path, before_sha, after_sha, session_id)`；`wf memory log` 展示 diff，自动提交开关关闭。

错误码：`WF43xx`：`WF4301 PathEscape`、`WF4302 InvalidName`、`WF4303 ProposalNotFound`、`WF4304 AlreadyDecided`、`WF4305 IndexRebuildFailed`。

配置（节选）：`scope_default = "user"`、`auto_write = false`、`max_lines = 200`、`max_bytes = 25000`、`inbox_ttl_days = 30`、`project_dir = ".wonderful/memory"`。

## 4. 接口与契约

```go
// wfmemory/store.go (sketch)
type LineRange struct {
	Start uint32
	End   uint32
}

// MemoryStore is goroutine-safe.
type MemoryStore interface {
	View(ctx context.Context, scope Scope, path string, lines *LineRange) (string, error) // lines=nil 表示整文件
	Search(ctx context.Context, q *MemoryQuery) ([]Hit, error)                            // 0204 实现排序细节
	Propose(ctx context.Context, p Proposal) (ProposalId, error)                          // 模型写入 -> inbox
	Remember(ctx context.Context, scope Scope, text string) (string, error)               // 显式直写
	ListInbox(ctx context.Context, scope *Scope) ([]Proposal, error)
	Accept(ctx context.Context, id ProposalId) error
	Reject(ctx context.Context, id ProposalId) error
	Reindex(ctx context.Context) (ReindexReport, error)                                   // 删库可重建
}

// MemoryWrite is either Propose(Proposal) or Direct(WriteOp).
type MemoryWrite interface {
	isMemoryWrite()
}
```

配置：

```toml
[memory]
auto_write = false
max_lines = 200
max_bytes = 25000
inbox_ttl_days = 30
```

不变量：
- **文件即真源**：任何 `search`/`view` 命中都能在磁盘找到对应字节，且 `index.sqlite` 不存在时 `MemoryStore.Open` 后 `Reindex` 恢复等价结果。
- **模型写不可直改真源**：`auto_write=false` 时，任何 `propose` 调用之后真源文件 mtime/sha 不变，只 `inbox.jsonl` 增长。
- **accept 幂等**：同一 proposal 二次 `accept` → `WF4304`；已 `Rejected` 的不能再 `accept`。
- **scope 隔离**：给定 `session_id`，`search` 的 session 结果只来自该会话目录。
- **写后可搜**：`accept`/`remember` 返回前，该条内容被 `search` 命中（同一进程内）。

## 5. 验证方法

- **L1**：`SafeJoin` 向量（`../`、绝对路径、符号链接、`%2e`、NUL）；`MAX_ENTRYPOINT_*` 截断边界；proposal 状态机（Pending→Accepted/Rejected 不可逆）。
- **L2**：`MemoryStore` 一致性套件：`remember` 后 `view` 读回逐字节一致；`propose` 不改真源；`accept` 后条目出现在 `MEMORY.md` 与 `topics/`。
- **L3**：与 agent 回合集成：模型调用 `memory` → inbox 多一条、真源不变；`wf memory review --accept <id>` → 真源变、下回合 system 不含新条（session 内冻结）。
- **L4**：跨进程 `wf memory add/read/search` 后重启仍可读可搜；删除 `index.sqlite` 后 `wf memory reindex` 恢复。
- **L6**：`inbox.jsonl` 末行半截 JSON → 忽略坏行不崩；FTS 文件损坏 → 隔离并重建。

## 6. 测试方案

| 层 | 测试名 |
|---|---|
| L1 | `memory::path::safe_join_rejects_traversal_and_symlink_escape`、`memory::entrypoint::truncates_lines_then_bytes`、`memory::inbox::accept_reject_state_machine` |
| L2 | `memory::conformance::remember_then_view_exact`、`memory::conformance::propose_does_not_touch_truth`、`memory::conformance::accept_merges_into_memory_md_and_reindexes` |
| L3 | `memory::it::model_memory_tool_lands_in_inbox_not_truth`、`memory::it::accepted_entry_not_injected_same_session` |
| L4 | `memory::e2e::wf_memory_add_read_search_across_processes`、`memory::e2e::delete_index_then_reindex_restores_hits` |
| L6 | `memory::fault::truncated_inbox_line_is_ignored`、`memory::fault::corrupt_index_is_rebuilt` |
| L7 | `memory::prop::random_ops_never_escape_root_and_truth_matches_disk` |

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | `auto_write=false` 时模型 `memory` 工具调用只写 inbox：真源文件 sha 不变、inbox 条数 +1 | `TestProposeDoesNotTouchTruth`、`TestMemoryToolLandsInInbox` | ✅ |
| AC-2 | accept 后条目合并进 `MEMORY.md`/`topics` 且立即可被 `search` 命中；reject 不改真源 | `TestAcceptMergesAndIsSearchable` | ✅ |
| AC-3 | 会话隔离：session A 的提案/条目在 session B 的 `search` 结果中不出现 | `TestSessionScopeIsolation` | ✅ |
| AC-4 | 跨进程：进程 1 `remember` 后进程 2 可 `view` 且 `search` 命中；重启后仍在 | `TestCrossProcessAddReadSearch` | ✅ |
| AC-5 | 删除 `index.sqlite` 后 `reindex` 从 Markdown 重建，命中集合与原索引一致 | `TestReindexRestoresHits` | ✅ |
| AC-6 | 路径穿越/符号链接逃逸全部被拒（`WF4301`），无文件写到根外 | `TestSafeJoinRejectsTraversalAndSymlink` | ✅ |
| AC-7 | `MEMORY.md` 超过 200 行或 25 KB 时按行后再按字节截断，并带 `[truncated: …]` 标记 | `TestEntrypointTruncation` | ✅ |
| AC-8 | 每次真源变更在 `memory_events` 留一条含 `actor/op/path/before_sha/after_sha` | `TestAuditEvents` | ✅ |
| AC-9 | 同一 proposal 二次 accept 返回 `WF4304`；已 reject 的不能再 accept | `TestInboxStateMachine` | ✅ |

### 实现差异（deltas from spec）

1. **布局收敛到一个 root**：`<root>/user`、`<root>/project`（可用 `project_dir` 指到仓库）、`<root>/session/<sid>`，索引在 `<root>/index.sqlite`；session 隔离由索引的 `session` 列 + 查询过滤保证，而不是三套独立根。
2. **FTS5 用普通表**（非 contentless）：删除按 rowid，避免 contentless 表不能 DELETE 的限制；索引损坏时自动隔离为 `index.sqlite.corrupt-<ts>` 并从 Markdown 重建。
3. **去重键**取 topic 文件正文（去掉 `# 标题` 行）的规范化哈希，因此 `remember` 的重复文本不会生成第二个文件。
4. **并发**：单进程内 `Store` 用互斥串行化，写入是临时文件 + rename；未使用 `flock`。跨进程并发 accept 依赖 rename 的原子性，`before_sha` 冲突检测留到 0204。
5. **TTL 只在读取时标记 `expired`**，不自动删除或改状态（`wf memory review` 可见）。
6. `auto_write = true` 时提案直接落真源并记为 `accepted`。
7. **system prompt 注入未接线**：`Store.Entrypoint` 已实现截断视图，注入到 system prompt 属 0205（BF-0203-INJECT）。

## 8. 为什么这是 SOTA

| 维度（docs/006） | 参考基线 | 本 issue |
|---|---|---|
| D1.4（压缩/记忆召回不丢事实） | Claude Code 直接写文件；grok 由 Dream 归纳，用户只见生成视图 | 文件真源 + 用户 accept/reject + 审计 |
| 安全 | Claude Code 有 `createMemoryFileCanUseTool` 路径精确匹配（仅摘要 subagent） | 所有写入过 `SafeJoin`，写前写后 sha |
| 索引一致性 | grok 曾出现“append 后不可搜”需修（`index.rs:1110-1122`） | AC-2 写后可搜作为验收行 |
| 层级 | Claude Code user/project/local；grok global/workspace | user/project/session 三层 + session 隔离 AC |

## 9. 溯源 (Sources & traceability)

- `refs/claude-code-analysis/src/memdir/memdir.ts:34-38, 57-90` — 入口常量、双截断。
- `refs/claude-code-analysis/src/memdir/memdir.ts:199-220, 272-300` — `buildMemoryLines` / `buildMemoryPrompt`。
- `refs/claude-code-analysis/src/memdir/findRelevantMemories.ts:25-47` — manifest 召回与 `alreadySurfaced`。
- `refs/claude-code-analysis/src/memdir/paths.ts:29-55` — `isAutoMemoryEnabled` 优先级链。
- `refs/claude-code-analysis/analysis/04-agent-memory.md:92-108, 151-192` — 入口索引定位与截断保护（分析文档）。
- `refs/grok-build/crates/codegen/xai-grok-memory/src/v2.rs:1-6, 118-145, 185-196, 225-282` — v2 隔离布局、预算一致、inbox 原子发布。
- `refs/grok-build/crates/codegen/xai-grok-memory/src/storage.rs:1-4, 229, 256, 299` — legacy storage 布局与写入口。
- `refs/grok-build/crates/codegen/xai-grok-memory/src/index.rs:1110-1122` — append-then-reindex 回归测试。
- `refs/pi/packages/coding-agent/src/core/tools/index.ts:1-40` — pi 工具面无 memory 工具。
- 本地先验（非 refs）：`~/Code/pi-go/docs/04-context-and-lifecycle-design.md` §1.1（inbox 提案、`SafeJoin`、去重、`MEMORY.md` 200 行/25 KB 预算）、§1.3（FTS 放 `~/.pi-go/index` 避免 WAL 污染）。
- `[unverified]` grok `dream.rs` 归纳流程的具体触发；本次只确认 v2 布局与 inbox 发布路径，未读 `dream.rs` 主体。
- `[unverified]` deepseek-harness 是否提供记忆模块：未在 `refs/deepseek-harness` 定位到。

## 10. 风险与回滚

- **inbox 堆积**：`inbox_ttl_days=30` 后 `wf memory doctor` 提示过期条目，不自动删。
- **并发编辑冲突**：用户手改 `MEMORY.md` 同时 accept 合并 → `flock` 串行化，冲突以 `before_sha` 失配报 `WF4304` 并要求重读。
- **路径逃逸**：`SafeJoin` + symlink 禁止，测试覆盖；`safe_root` 为 session 目录时仍检查。
- **回滚**：`disable=["memory.markdown-fts"]` 时 `memory` 工具不注册、system prompt 不含记忆段；已写文件保留，可直接删目录恢复干净。
- **后续**：`memory_fts` 的排序/重建/检索细节归 0204；run 级 `continue` 消费记忆归 0404；向量检索留适配器口子不做。
