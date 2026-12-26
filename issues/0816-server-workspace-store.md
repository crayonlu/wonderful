# 0816 — server.workspace-store: Dashboard 元数据持久化（pin/排序/标题）

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0816 |
| 插件 id | `server.workspace-store` |
| 插件类型 (PluginKind) | Dashboard Metadata Store (SQLite) |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0804 |
| blocks | 0822, 0823 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 复用已有 `modernc.org/sqlite`（BSD-3-Clause，纯 Go 无 CGO）与 `wfdb.Secure`（0600 文件权限辅助）；无新依赖 |

## 1. 背景与目标

Dashboard 不只是实时状态，还有用户的桌面布局元数据：哪些行 pin 了、手动排的先后顺序、自定义标题、按状态还是按目录分组。
这些必须持久化到 server 管理的磁盘数据库里（重启 server 后保留，且因为存在 server 端，所有客户端看到一致布局）。
本 issue 实现专门的 SQLite 元数据库，直接借鉴 Grok `xai-grok-dashboard-store` 经过验证的不变量。

## 2. 参考实现剖析

- **grok-build**：Grok 有专门的 crate `xai-grok-dashboard-store`，模块注释列出极严格的工程契约（`refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/lib.rs:7`–`:26`）：
  (1) 所有 SQL 集中在此模块、每条语句显式写列名（不用位置隐含顺序）；
  (2) `SessionId` 在程序里是类型化安全路径组件，`origin` 只在插入时写一次不可改（`:12`–`:13`）；
  (3) 成员容量上限 256（`refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/types.rs:13`），满时在同一事务内驱逐最久未变且未 pin 的成员；
  (4) 排名间隔 `RANK_GAP = 1024`，末尾追加取 `max_rank + 1024`、相邻间插入取中点（`types.rs:15`–`:16`）；
  (5) 未知 enum 字符串读写往返字节级一致（新版本字段不破坏旧版本可读性）；
  (6) 高版本 schema 或损坏文件绝不删除/截断（抛 `StoreError::Unusable` / `NewerSchema` 留给用户处理，`lib.rs:24`–`:26`）；
  (7) 单进程只持有一个句柄避免 `data_version` 误判（`lib.rs:19`–`:20` 所有权契约）。
- **pi**：UI 配置持久化在 `config.toml`/JSON 配置文件中，简单但缺乏原子 pin 排序事务。
- **claude-code-analysis**：TUI 偏好写本地设置文件，没有独立的会话成员布局表。
- **deepseek-harness**：强调配置只存引用（credentials README 原则），元数据与正文真源分离——我们同样只存布局元数据，会话正文真源仍在 `wfdurable`。

小结：对标 Grok 的契约实现同等强度的 SQLite 库，并把「pin 排序」和「roster 状态」显式分离（pin 在布局库，活动状态在 SessionRegistry），避免重启丢失排序。

## 3. wonderful 的 SOTA 设计

1. **存储位置与 schema**：`~/.wonderful/dashboard/workspace.db`（目录 `0700`、文件 `0600`；支持 `WF_DASHBOARD_DB` 覆盖测试路径），用 `wfdb.Secure` 保权限。
   表结构（DDL 常量集中在 `internal/...` 或 `server/store` 单个文件）：
   - `meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)`：`schema_version`（整数，当前 1）。
   - `members(session_id TEXT PRIMARY KEY, origin TEXT NOT NULL, pinned INTEGER NOT NULL DEFAULT 0, pin_rank INTEGER NOT NULL, title_override TEXT, last_seen_ms INTEGER NOT NULL, origin_kind TEXT NOT NULL DEFAULT 'local')`。
   - `layout(key TEXT PRIMARY KEY, value TEXT NOT NULL)`：存 `grouping`（`state`/`cwd`）、`preview_enabled`（0/1）。
2. **契约不变量（对齐并验证 Grok 的 7 条）**：
   - 所有 SQL 显式列名；读写只通过 `Store` 的 typed 方法（`GetSnapshot()`、`UpsertSeen([]Entry)`、`SetPinned(id, on)`、`Reorder(id, beforeID, afterID)`、`SetTitleOverride(id, title)`、`Remove(id)`、`SetGrouping(mode)`），不允许业务代码直接拼 SQL。
   - `SessionID` 校验类型 `SessionID`（构造函数校验非空、≤255 字节、无 `/` `\`、无控制字符、非 `.`/`..`、不以点或空格结尾），`origin` 一旦写入永不更新。
   - 容量上限 256：在单事务内插入超限成员时，先删除「未 pin 且 `last_seen_ms` 最旧」的行腾位；若全部被 pin 则回滚并返回 `WF-STORE-FULL` 类型错误（不静默丢弃 pinned）。
   - 排序 `pin_rank`：中点插入，若相邻 `rank` 差 ≤ 1 则在同事务内重排全部 pinned 行恢复 `1024` 间隔（防浮点/整数耗尽精度）。
   - 枚举容错与只读升级保护：分组值未知时回退 `state` 并在下次写入时保留/兼容；若数据库 `schema_version > 1`，只读可读（可选）、**所有写操作拒绝**返回 `NewerSchema` 错误；文件损坏（非 SQLite 头）报 `Unusable` 错误，绝不 `os.Remove` 或重建覆盖原文件。
3. **与 SessionRegistry 衔接**：server 启动时加载布局库；roster 输出前把 `Pinned` 与 pin 顺序应用到 `MergeRoster`（0812）；重命名 `session/set_title` 与布局 `title_override` 明确优先级：用户 `SetTitleOverride` > 自动标题。

## 4. 接口与契约

```go
type Store interface {
    Snapshot() (LayoutSnapshot, error)
    RecordActivity(ids []string, nowMS int64) (evicted []string, err error) // 超容同事务驱逐非 pinned 最旧
    SetPinned(id string, pinned bool) error
    MovePinOrder(sessionID string, prevID, nextID string) error            // 移到 prevID 与 nextID 之间
    SetTitleOverride(sessionID, title string) error
    Remove(sessionID string) error
    Close() error
}
```

不变量：(1) 成员数恒 `<= 256`；(2) `pinned=true` 的成员绝不会被自动驱逐；(3) 任意操作后所有 pinned 行的 `pin_rank` 严格递增且两两不相等；
(4) 高版本或损坏 DB 从不被删除/修改一个字节；(5) `origin` 列不可变。

## 5. 验证方法

1. 容量与驱逐测试：插入 300 个非 pin 成员（时间递增），断言库里恰剩 256 个且最旧的 44 个被驱逐；把剩下 256 个全部 pin 后再插第 257 个，断言返回错误且原 256 个全在、无部分写入（事务原子性）。
2. 排序中点耗尽测试：连续在两个 pinned 项之间执行 `MovePinOrder` 50 次（迫使中点耗尽触发重排），断言每次移动后顺序都符合请求且 rank 严格递增。
3. 高版本/损坏保护测试：手动把 `schema_version` 改成 99 并记录原始文件 sha256，调用写方法 → 返回 `NewerSchema` 错误且文件 sha256 不变；把文件前 16 字节改成乱码 → 返回 `Unusable` 且文件原样保留。
4. 跨重启持久化测试：写入 pin、顺序、自定义标题和分组，关闭 `Store` 再重新打开，断言完全恢复。

## 6. 测试方案

- **L1 单测**：`TestStoreCapacityEvictsOnlyUnpinnedInTransaction`、`TestStorePinOrderMidpointAndRebalance`、`TestStoreTitleOverridePriority`。
- **L6 故障注入**：`TestStoreRefusesNewerSchemaWithoutTouchingBytes`、`TestStoreRefusesCorruptFileWithoutTruncating`。
- **L4 持久化 e2e**：`TestStoreSurvivesReopen`。
- **L7 property**：`TestProptestPinOrderAndCapacityInvariants`（随机 1000 次插入/pin/移动/删除）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0816-1 | 成员容量恒 ≤256，满时只驱逐最旧未 pin 项；全 pin 时拒绝写入且原数据零变化 | `TestStoreCapacityEvictsOnlyUnpinnedInTransaction` | ⬜ |
| AC-0816-2 | `MovePinOrder` 在任意相邻位置精确移动且 `pin_rank` 恒严格递增（含 50 次连续插序重排） | `TestStorePinOrderMidpointAndRebalance` | ⬜ |
| AC-0816-3 | 高版本 schema 拒绝写入且文件字节不变；损坏文件绝不删除/截断 | `TestStoreRefusesNewerSchemaWithoutTouchingBytes`、`TestStoreRefusesCorruptFileWithoutTruncating` | ⬜ |
| AC-0816-4 | pin/顺序/标题/分组跨进程重启完整保留，文件权限为 0600 | `TestStoreSurvivesReopen` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok dashboard-store | wonderful（本 issue） |
|---|---|---|
| 契约严谨度 | 显式列、容量 256、RANK_GAP、拒绝破坏原文件 | 完整继承并加 property 随机序列验证与 `-race` 多句柄保护 |
| 多进程读写 | 要求单进程单句柄 | server 集中持有单句柄，所有客户端经协议读写，天然满足所有权约束 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/lib.rs:7` — SQL 集中与显式列名约定。
- `refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/lib.rs:12` — 安全 SessionId、origin 只写一次、容量 256 不变量。
- `refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/lib.rs:24` — 损坏/高版本文件绝不删除截断原则。
- `refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/types.rs:13` — 容量常量 256。
- `refs/grok-build/crates/codegen/xai-grok-dashboard-store/src/types.rs:15` — `RANK_GAP = 1024` 与中点插序。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/state.rs`（Grouped 排序配合布局顺序）。
- 本仓库：`modernc.org/sqlite`（已在 go.mod，BSD-3-Clause）、`internal/wfdb`（`Secure`）。

## 10. 风险与回滚

- 风险：`MovePinOrder` 在并发 reorder 下丢失更新 → `Store` 内部加互斥锁并把移动包装在单个事务里。
- 回滚：删除 `workspace.db` 只丢失 pin 排序和自定义标题，所有会话内容在 `wfdurable` 中完好无损。
