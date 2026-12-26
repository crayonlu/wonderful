# 0204 — memory.search: session & memory search (FTS5, ranking, reindex)

| 字段 | 值 |
|---|---|
| ID | 0204 |
| 插件 id | `memory.search` |
| 插件类型 (PluginKind) | MemorySearch（`memory-search`；memory 检索复用 0203 的索引） |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | done (2026-12-21) |
| depends-on | 0203 |
| blocks | — |
| labels | `area:memory`, `type:plugin`, `type:search`, `sota:D9` |

## 1. 背景与目标

记忆与会话都要“找得到”。目标是把检索做成**可重建的派生物**：语料 = 0203 的 Markdown 文件 + 会话日志；SQLite FTS5 只做索引，删了能重建。两条查询面：

- **memory_search**：在 user/project/session 记忆里按 BM25 找，命中越多者排前（FTS5 `rank`）；CJK 查询走 `LIKE` 回退（unicode61 分词器对中文整词不切，先验 pi-go `~/Code/pi-go/internal/memory/store.go:39, 352`）。
- **session_search**：跨会话搜索标题 + 用户提示词正文，FTS5 按 `bm25(.title*10, content)` 排序；`cwd` 只是过滤维、不进 FTS 表。

并保证：索引清空后 `Reindex` 结果与全量构建一致；索引损坏隔离重建；不建向量索引（只留适配器接口，默认关）。

## 2. 参考实现剖析

- **grok-build（memory）**：`schema.rs` 三张表 `meta`/`chunks`/`chunks_fts`（contentless `fts5(text, content='')`）+ 可选 `chunks_vec`（`refs/grok-build/crates/codegen/xai-grok-memory/src/schema.rs:1-57`）；`chunks` 存 `hash`（blake3 内容哈希）用于增量跳过（同文件 `31-37`）；`search_fts` 用 `query_expansion::extract_keywords` 去停用词后以 `OR` 连接、`ORDER BY rank` 取 BM25 命中（`refs/grok-build/crates/codegen/xai-grok-memory/src/index.rs:470-490`），`search_fts_by_sources` 加 `source IN (…)` 过滤（`425-467`）；`reindex_file` 比较 chunk hash 只增删变化块，全部变更放同一事务（`index.rs:261-311`）；多进程重建有租约锁 `try_claim_reindex/release_claim`（`index.rs:645-683`）。`search.rs` 的分层：FTS5 BM25 常开 → 向量 KNN（可选）→ 归一化到 [0,1] → 跳过空/模板块 → 按天衰减（`global/workspace` evergreen 不衰减）→ 源权重 + 访问频率 → `min_score` 过滤 → MMR 去重（opt-in）→ `max_results`（`refs/grok-build/crates/codegen/xai-grok-memory/src/search.rs:1-14`）；BM25 归一化注明“FTS5 rank 为负，越负越好”（`search.rs:228-230`）；`query_expansion.rs` 管道 `小写 → 按非字母数字切 → 去停用词 → 去重`（`refs/grok-build/crates/codegen/xai-grok-memory/src/query_expansion.rs:1-8, 157`）。**坑**：contentless FTS 需要原文才能删（`index.rs:701, 787`），所以 `chunks` 表必须留 `text`。
- **grok-build（session search）**：独立 crate。`session_docs`（一行一会话） + `session_docs_fts` 为 **content-synced** FTS5（`content='session_docs'`），靠 `AFTER INSERT/UPDATE/DELETE` 触发器同步，调用方只写 `session_docs`（`refs/grok-build/crates/codegen/xai-grok-session-search/src/fts.rs:1-14, 200-240`）；`cwd` 故意不进 FTS、用 JOIN 过滤（同文件 `12-13`）；查询构造：按非字母数字切词、每词加引号为前缀词 `token*`、`AND` 优先失败再 `OR`（`650-685`）；查询是 UUID 或 ≥8 位十六进制前缀时走 `instr(lower(session_id), …)` 子串匹配而非 FTS（`687-691, 484-518`）；BM25 权重 title 10.0 / content 1.0，`ORDER BY rank ASC, updated_at DESC, session_id ASC`（`562-569`）；索引是**可重建缓存**：不可用时隔离一次再重建（`fts.rs:15`, `refs/grok-build/crates/codegen/xai-grok-session-search/src/lib.rs:1-12`）。**坑**：schema v3→v4 因“带 JSON 转义的消息被静默丢弃”强制重建（`fts.rs:29-32`）。
- **claude-code-analysis**：记忆召回不是全文库：`findRelevantMemories` 只把文件名 + 描述给轻量模型选最多 5 个文件，`alreadySurfaced` 过滤已展示过的（`refs/claude-code-analysis/src/memdir/findRelevantMemories.ts:25-47`）；无 FTS、无 session search 文档证据。
- **pi**：工具面只有 `grep`/`find`/`ls` 做文件检索（`refs/pi/packages/coding-agent/src/core/tools/index.ts:1-40`），无记忆/会话索引。
- **deepseek-harness**：未取正面证据；不引用。

**小结**：grok 的 memory 与 session 两条索引是直接蓝本；我们要补 CJK 回退（它没做）与“清空重建一致性”的机械验收；沿用 `rank` 语义（越负越好）。

## 3. wonderful 的 SOTA 设计

`internal/wfmemory/search`，与 0203 共用 `index.sqlite`（WAL 模式；索引 DB 放 `~/.wonderful/index/`，不进仓库目录，避免 `-wal/-shm` 污染 git）。

- **memory 索引**：`memory_fts(path UNINDEXED, scope UNINDEXED, name UNINDEXED, content, tokenize='unicode61 remove_diacritics 2')`，命中 `ORDER BY rank LIMIT ?`；查询词先转义双引号成短语。**CJK 回退**：查询含非 ASCII 且 FTS 零命中（或查询本身报错）时改用 `content LIKE '%q%' OR name LIKE '%q%'`。
- **session 索引**：`session_docs(session_id, cwd, title, content, content_hash, updated_at)` + content-synced `session_docs_fts(title, content, content='session_docs', content_rowid='rowid')` + 三个触发器；`bm25(session_docs_fts, 10.0, 1.0)` 排序，并 `ORDER BY rank ASC, updated_at DESC, session_id ASC`；UUID/≥8 hex 前缀走 session_id 子串。
- **重建**：`Reindex` 是**增量 reconcile**：先 stat 每个会话文件，`mtime+size` 未变的直接跳过；变化的文件解出内容哈希，哈希相同只刷新 source stamp，哈希不同才 upsert 一行；会话文件消失则删行。全部变更在单事务内完成。`Rebuild` 是显式全量路径（损坏恢复/诊断）。`reindex_claim` 租约防止多进程同时重建（300s 过期）。`index.sqlite` 损坏时：移到 `index.sqlite.corrupt.<ts>`，新建空库并重建一次。
- **可选向量适配器（默认关闭）**：`Embedder` 接口（`Embed(ctx, texts) ([][]float32, error)`）+ 内置 `HTTPEmbedder`（OpenAI 兼容 `POST /embeddings`，`model`/`input` 批量，`api_key_env` 解析 Bearer）。`vector.enabled=true` 时 `Open` 才建 `entries_vec(entry_id, dim, vec)` 表并对每个被索引文件调 `Embed` 写入向量；查询时 FTS 结果照旧在前，向量命中（cosine ≥ `min_score`，默认 0.2，`Rank=round(sim*1000)`）去重后补在后面。默认 `vector.enabled=false`：不建向量表、不发任何 embedding 请求。embedding 失败 fail-open，FTS 仍回答。

错误码：`WF44xx`：`WF4401 EmptyQuery`、`WF4402 IndexCorrupt`（隔离失败）、`WF4403 ReindexInProgress`（租约被他人持有）。

配置：

```toml
[memory.search]
limit_default = 20
limit_max = 100
cjk_fallback = true          # LIKE 回退
session_title_weight = 10.0  # bm25 权重
[memory.search.vector]
enabled = false              # 向量适配器，默认关
endpoint = ""                # OpenAI 兼容 /embeddings URL
model = ""
api_key_env = ""
min_score = 0.2
```

## 4. 接口与契约

```go
// wfmemory/search.go (sketch)
type MemoryQuery struct {
	Text   string
	Scopes []Scope
	Limit  int
}

type Hit struct {
	Path    string
	Scope   string
	Snippet string
	Rank    float64 // rank 越小越好
}

type SessionQuery struct {
	Text   string
	Cwd    *string
	Limit  int
	Offset int
}

type SessionHit struct {
	SessionId string
	Cwd       *string
	Title     string
	UpdatedAt int64
	Score     float32
	Snippet   *string
}

// SearchIndex is goroutine-safe.
type SearchIndex interface {
	MemorySearch(ctx context.Context, q *MemoryQuery) ([]Hit, error)
	SessionSearch(ctx context.Context, q *SessionQuery) (Page[SessionHit], error)
	ReindexMemory(ctx context.Context) (ReindexReport, error)
	ReindexSessions(ctx context.Context) (ReindexReport, error)
}
```

不变量：
- **重建等价**：对同一语料，`reindex_*` 后 `memory_search`/`session_search` 的结果 id 集合与从空库重建一致。
- **排序稳定**：相同 `rank` 时 `session_search` 以 `updated_at DESC, session_id ASC` 定序。
- **CJK 可达**：含中文的查询至少返回在 `LIKE` 下匹配的文档（不因 unicode61 分词为空）。
- **损坏可恢复**：`IndexCorrupt` 场景下一次重试成功。

## 5. 验证方法

- **L1**：FTS 查询串构造（引号转义、CJK 判定、UUID 判定）；`bm25` 权重参数化结果。
- **L2**：`SearchIndex` 一致性套件：对固定语料做“内存去重集合(session_id/path)”同等断言：`reindex` 前后结果集合相等、等价于全量新建。
- **L4**：`wf search --json` 输出与库内查询一致；`wf memory search` 在中文查询下非空。
- **L6**：把 `index.sqlite` 写坏字节 → 首次查询失败 → 自动隔离并重建 → 第二次成功。

## 6. 测试方案

| 层 | 测试名 |
|---|---|
| L1 | `TestMemoryRankPrefersMoreMatches`、`TestTitleWeightPrefersTitleMatch` |
| L2 | `TestReindexRestoresHits`、`TestReindexEqualsFreshBuildAndTieBreak`、`TestCwdFilters` |
| L4 | `TestCJKSearchFallsBackToLike`、`TestCJKQueryFallsBackToLike`、`TestSessionIDPrefixMatches` |
| L6 | `TestCorruptIndexIsQuarantined`、`TestReindexLeaseBlocksSecondWriter` |
| L7 | `TestReindexEqualsFreshBuildAndTieBreak`（集合相等） |

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | `memory_search` 以 FTS5 `rank` 排序，命中词多的文档排在命中少的前；结果 `rank` 单调不增 | `TestMemoryRankPrefersMoreMatches`、`TestTitleWeightPrefersTitleMatch` | ✅ |
| AC-2 | 清空 `memory_fts` 后 `Reindex` 重建，命中 id 集合与重建前一致 | `TestReindexRestoresHits` | ✅ |
| AC-3 | `session_search` 复用同一套 FTS5/触发器，`cwd` 只作过滤；重建后集合一致 | `TestReindexEqualsFreshBuildAndTieBreak`、`TestCwdFilters` | ✅ |
| AC-4 | 中文查询（CJK）在 unicode61 下零命中时回退 `LIKE` 并返回匹配文档 | `TestCJKSearchFallsBackToLike`、`TestCJKQueryFallsBackToLike` | ✅ |
| AC-5 | 同 rank 时 `updated_at DESC` 优先，再 `session_id ASC` | `TestReindexEqualsFreshBuildAndTieBreak` | ✅ |
| AC-6 | `index.sqlite` 损坏后自动隔离一次并从 Markdown/日志重建成功 | `TestCorruptIndexIsQuarantined`、`TestReindexLeaseBlocksSecondWriter` | ✅ |
| AC-7 | 默认不建向量索引（`vector.enabled=false` 时 `chunks_vec` 不存在）；启用适配器才创建 | `TestNoVectorTableByDefault` | ✅ |
| AC-8 | UUID/≥8 hex 前缀作为查询时按 `session_id` 子串命中，而非 FTS | `TestSessionIDPrefixMatches` | ✅ |
| AC-9 | 增量重建：未变会话只做一次 stat、不重写；单会话追加只更新一行；删除会话移除行；全量重建与增量集合一致 | `TestIncrementalReindexSkipsUnchanged`、`TestIncrementalReindexUpdatesOneSession`、`TestIncrementalReindexDeletesRemovedSession`、`TestRebuildMatchesIncremental` | ✅ |
| AC-10 | 向量适配器默认关闭（无向量表、无请求）；启用后同义改写查询召回 FTS 命不中的记忆（召回对比 FTS 0/3 → 向量 3/3）；embedding 故障 fail-open 保留 FTS 结果；HTTP embedder 按 OpenAI 兼容格式发 model/input 与 Bearer key | `TestVectorAdapterDisabledByDefault`、`TestVectorSearchFindsSemanticMatch`、`TestVectorRecallComparison`、`TestVectorDegradesToFTSOnEmbedderFailure`、`TestHTTPEmbedderRoundTrip` | ✅ |

### 实现差异（2026-12-21）

- **插件拆分**：`memory.search`（kind `memory-search`）提供会话检索；记忆检索的 rank/CJK 回退落在 0203 的 `memory.markdown-fts` 上，因为两者共享同一个 `index.sqlite` 与写锁，再开一个连接只会制造两套视图。
- **会话索引独立**：会话库在 `WF_SESSION_DIR`，与记忆根无关，因此会话 FTS 放在 `~/.wonderful/index/sessions.sqlite`（可用 `WF_SESSION_INDEX` 覆盖）。它仍是可重建缓存，会话库是唯一真源。
- **会话文档解码复用 0105 codec**：`wfdurable.UnmarshalItems` 解出 canonical item，再取 user text；索引不会与存储格式漂移。
- **`cwd` 来源**：`wf.agent` 文档新增 `cwd`，`wf run` 启动时写入；老会话没有该字段时按空处理。
- **错误码**：`WF4401-4403` 已被 prompt 占用，搜索域改用 `WF4410 EmptyQuery`、`WF4411 IndexQueryFailed`、`WF4412 ReindexInProgress`。
- **租约**：`reindex_claim` 单行表，TTL 300 秒；持有者释放或过期后其他进程可接管。
- **`updated_at`**：取会话数据库文件 mtime；同一 mtime 时按 `session_id ASC`。
- **增量 reconcile**：`mtime+size` 先过滤，内容哈希再确认；未变会话零提取、零写入，单会话追加只 upsert 一行，删除文件移除一行。`Rebuild` 保留为显式全量路径。`wf search` 默认先做一次增量 reconcile，因此结果总是跟上最新会话。
- **向量适配器（BF-0204-VECTOR 已关闭）**：落在 `internal/wfmemory/vector.go`；配置走共享表 `[plugins.options.memory.search.vector]`（`wfmemory.Config.Search.Vector`）。`SetEmbedder` 供测试/宿主注入；`TestVectorRecallComparison` 用确定性 toy embedder 做召回对比：同义改写查询 FTS-only 召回 0/3，启用向量 3/3。

## 8. 为什么这是 SOTA

| 维度（docs/006） | 参考基线 | 本 issue |
|---|---|---|
| D9（检索质量与可重建） | grok 有 BM25+向量混合但没有 CJK 回退、无重建等价测试 | FTS5 rank + CJK LIKE 回退 + 重建等价 AC + 增量 reconcile（mtime/size/hash 三级） |
| 排序确定 | grok 有 `rank ASC, updated_at DESC, session_id ASC` | 同样式，且 tie-break 单测固化 |
| 可恢复 | session-search 隔离重建但不覆盖 memory_fts | 两套索引都做隔离重建 |
| 无向量负担 | grok 需要 `sqlite-vec` 可选 | 默认纯 FTS，向量留适配器 |

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-memory/src/schema.rs:1-57` — `chunks`/`chunks_fts`/`chunks_vec` 表定义。
- `refs/grok-build/crates/codegen/xai-grok-memory/src/index.rs:261-311, 425-490, 645-683, 1110-1122` — reindex 事务、FTS 查询、租约、append 后可搜。
- `refs/grok-build/crates/codegen/xai-grok-memory/src/search.rs:1-14, 228-230` — 混合检索分层与 BM25 归一化。
- `refs/grok-build/crates/codegen/xai-grok-memory/src/query_expansion.rs:1-8, 157` — 关键词抽取管道。
- `refs/grok-build/crates/codegen/xai-grok-session-search/src/fts.rs:1-14, 29-32, 200-240, 445-482, 484-518, 562-569, 650-691` — content-synced FTS、触发器、BM25 权重、UUID 子串、切词与前缀。
- `refs/grok-build/crates/codegen/xai-grok-session-search/src/lib.rs:1-12` — 会话索引是“可重建缓存”。
- `refs/claude-code-analysis/src/memdir/findRelevantMemories.ts:25-47` — 轻量 manifest 召回（无 FTS）。
- `refs/pi/packages/coding-agent/src/core/tools/index.ts:1-40` — pi 无记忆/会话 FTS。
- 本地先验（非 refs）：`~/Code/pi-go/internal/memory/store.go:39, 324-360`（`unicode61 remove_diacritics 2` + CJK `LIKE` 回退）；`~/Code/pi-go/docs/16-sota-acceptance.md` AC-C5（FTS5 按 rank 排序、CJK LIKE 回退、`Reindex` 重建）。
- `[unverified]` grok `Dream`/`MMR` 的排序贡献值（未读 `mmr.rs` 主体，仅从 `search.rs:11` 注释得知 opt-in）。
- `[unverified]` deepseek-harness 的检索实现：未定位。

## 10. 风险与回滚

- **分词器差异**：unicode61 对 CJK 整词不切 → 已明确 `LIKE` 回退；后续可切 trigram，不改默认。
- **`rank` 符号误解**：FTS5 rank 越负越好（`search.rs:228`），接口 `score` 取 `-rank`，测试固化。
- **并发重建**：`reindex_claim` 到期即抢占；被抢占后的旧写者以 `updated_at`/hash 检查让路。
- **回滚**：`disable=["memory.search"]` 后 `memory`/`session` 检索工具返回不可用，0203 的存储与真源不受影响；索引文件可直接删除重建。
- **后续**：push 式索引更新（0105 事件钩子）可在增量 reconcile 之上进一步省掉 stat 扫描，留给 0105 的扩展点。
