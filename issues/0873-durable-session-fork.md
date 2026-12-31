# 0873 — durable.session-fork: 把会话日志复制到新 session id

> M10 — 真实 `/fork` 的存储前提（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0873 |
| 插件 id | `durable.session-fork` |
| 插件类型 (PluginKind) | SessionStore |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | in-progress |
| depends-on | 0105 |
| blocks | 0874, 0875 |
| labels | `type:plugin`, `area:session`, `priority:P0` |
| 复用 (reuse) | 复用 `Manager`/`Session.Flush` 与 SQLite 文件；零新依赖 |

## 1. 背景与目标 (Problem)

`session.fork` 目前只在源会话日志里追加 lineage，不产生新 session。Grok `/fork` 要求保留当前历史并得到新会话。目标：`Manager.Fork(src, dst)` 在 Flush 后复制源库到新 id，源会话不变，目标可独立 Open。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`/fork` 分支当前会话并保留至此的历史（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:42-44`）。
- **本仓 0004**：当前 fork 只记 lineage（`issues/0004-core-control.md:154`）。
- **设计**：`docs/design/durable-multisession-full.md` 规定 session fork = 新文件 + 前缀复制。[unverified] 本轮按全量复制实现 clone/fork 的第一刀。

小结：没有独立副本就没有真实 fork。

## 3. wonderful 的 SOTA 设计 (Design)

1. `Manager.Fork(srcID, dstID)`：校验 id，Flush 源会话，checkpoint 后复制 `.db`（及 wal/shm 若仍存在）到目标文件。
2. 目标 id 已存在则失败。
3. 源文件保持不变；随后 `Open(dst)` 读到相同 entries。
4. 不在本 issue 改 TUI。

## 4. 接口与契约 (Interface & contracts)

```go
func (m *Manager) Fork(srcID, dstID string) error
```

不变量：Fork 后源 Seq 与 entries 不变；目标 entries 数量与源一致。

## 5. 验证方法 (Verification)

写入源会话若干 user/assistant 条目，Fork 后分别 Open，断言条数与文本相同，再向目标追加不影响源。

## 6. 测试方案 (Test plan)

- L1：`TestManagerForkCopiesIndependentSession`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0873-1 | Fork 复制历史且源/目标随后写入互不影响 | `TestManagerForkCopiesIndependentSession` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

真实 fork 必须产生独立 durable 会话，而不是只在源日志写一行 lineage。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:42` — `/fork`。
- `internal/wfcontrol/handlers.go:66-71` — 当前 lineage-only。

## 10. 风险与回滚 (Risks & rollback)

复制时若未 checkpoint，wal 可能漏数据。实现必须先 Flush。回滚：删除 `Fork`。
