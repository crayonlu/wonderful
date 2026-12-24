# 0503 — rewind.shadowgit: 回退/检查点（shadow-git 文件还原 + 副作用披露）

| 字段 | 值 |
|---|---|
| ID | 0503 |
| 插件 id | `rewind.shadowgit` |
| 插件类型 (PluginKind) | RewindStore |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | #0105, #0302 |
| blocks | — |
| labels | `area:recovery`, `type:plugin`, `sota:D1.5` |
| SOTA level | SOTA-verified (AC-01..04 全绿) |

## 1. 背景与目标

长会话里用户会说「回到上一轮重来」。只截断对话而不还原文件，会让模型基于旧上下文继续操作已经被改坏的工作区；只还原文件而不说明已经发生的远端副作用（ pushed commit、后台任务、subagent、MCP 写），又会给出虚假的「完全撤销」错觉。两种残缺都不可接受。

本 issue 交付 `rewind.shadowgit`：每个工作目录维护一个 shadow git（不污染用户 `.git`）；每个用户回合记录 checkpoint；`restore` 支持「仅会话 / 仅文件 / 两者」；被放弃区间内的不可逆副作用逐条披露 `side effect not reverted`；还原动作本身可 undo（回到还原前状态）。这是记分卡 D1.5（`docs/006-sota-scorecard.md:22`）。

## 2. 参考实现剖析

- **grok-build**：`/rewind`（别名 `/undo`）把对话回到更早一轮，但源码文档明确「该轮之后的文件改动在磁盘上保持原样」（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md:143`），甚至强调「`/rewind` 不恢复磁盘文件，只截断对话历史」（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md:158`）。检查点是 `rewind_points.jsonl`，每 user prompt 一个（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md:35`）。chat-state 层提供「截断到目标 prompt index」的 actor 查询（`refs/grok-build/crates/codegen/xai-chat-state/src/actor/queries.rs:34`）。取舍：会话树清晰，但文件与副作用完全交给用户。
- **本机 pi-go（本地先验，非 refs 主证据）**：`~/Code/pi-go/docs/16-sota-acceptance.md:45` 的 AC-A8 规定 rewind 必须披露不可逆副作用——远端 `run_shell` / `background=true` / `spawn_subagent` / `toolhome_exec` 分别记为 `shell_remote` / `background_task` / `subagent` / `mcp_write`，逐条打印 `side effect not reverted`，且文件恢复后仍可 undo；`~/Code/pi-go/docs/16-sota-acceptance.md:42` 的 AC-A5 规定 checkpoint 按 `user_event_id` 匹配且 `Turns` 只枚举 active branch。本文复用其验收**方法论**，不复用其代码。
- **pi**：项目信任先问后加载（`refs/pi/packages/coding-agent/src/core/project-trust.ts:26`），提示「回退前是否需要确认」有可借鉴的 UI 语义；pi 本体不提供文件级 rewind 契约。
- **deepseek-harness**：权限/沙箱强调「有边界、可披露」（`refs/deepseek-harness/packages/sandbox/README.md:12` 的一次性升级），但未提供会话级回退。

小结：grok 给出了 checkpoint 数据结构与「只回会话」的诚实边界；pi-go 补上了副作用披露与文件恢复的可测判据。我们要把两者合并，并让披露内容成为结构化事件而非纯文本。

## 3. wonderful 的 SOTA 设计

`RewindStore` interface 由 #0105 的 append-only session log 驱动；shadow git 位于 harness 私有目录，形如 `<wf-home>/shadow/<sha256(canonical_workdir)>/`，以 git object 存文件快照，**不写用户仓库的 `.git`**，也不改工作树。

核心状态机：

1. `Checkpoint(ctx, user_event_id, tree_hash)`：每个用户回合写入一条 `Checkpoint` 类型的 `SessionEvent`，记录当时的文件树哈希与 turn 代号。
2. `restore(target, scope)`：`scope ∈ {ConversationOnly, FilesOnly, Both}`。`ConversationOnly` 截断 log 并建立 active branch（沿用 grok 的 prompt index 语义，`queries.rs:34`）；`FilesOnly` 从 shadow git 检出目标 tree；`Both` 同时执行并写一条 `Rewind{To: to}` 事件。
3. 副作用披露：扫描被放弃区间的 `ToolResult` + `CapabilityEvent`，按 `shell_remote` / `background_task` / `subagent` / `mcp_write` 四类计数与逐条说明；每条输出固定字符串 `side effect not reverted`。披露是 `RewindDisclosure` 事件，headless 可直接读。
4. 可 undo：还原前先把当前 tree 写入 shadow git 作为 `restore-revert` commit；`undo_restore()` 检出它，恢复文件到还原前状态。**不可逆副作用不在 undo 范围内**，仍保留披露。
5. 错误码：`WF7101` checkpoint 不存在、`WF7102` shadow git 损坏、`WF7103` 目标树不可检出、`WF7104` 副作用扫描不完整（拒绝声称「无副作用」）。

相对参考更强/更严：grok 明确不还原文件（`17-sessions.md:158`）；pi-go 的 AC-A8 证明披露+undo 可做。我们把披露做成结构化事件并与 replay 绑定——`replay(log)` 在 rewind 后必须等于实际发出的 messages（`docs/005-testing-and-verification.md:50`），这是参考没有的契约。

## 4. 接口与契约

```go
// wf-core/rewind (sketch)
type RewindScope string // ConversationOnly | FilesOnly | Both
type SideEffectKind string // ShellRemote | BackgroundTask | Subagent | McpWrite

type Disclosure struct {
	Kind   SideEffectKind
	Detail string // e.g. "ssh host && git push"
	Line   string // always "side effect not reverted"
}

type RewindStore interface {
	Plugin
	Checkpoint(ctx context.Context, userEventID uint64, tree plumbing.Hash) error // go-git hash
	Restore(ctx context.Context, to uint64, scope RewindScope) ([]Disclosure, error)
	UndoRestore(ctx context.Context) error
	Checkpoints() []Checkpoint
}
```

```toml
[plugins]
enable = ["rewind.shadowgit", "session.jsonl"]

[rewind]
shadow_dir = "~/.local/share/wonderful/shadow"
disclose_irreversible = true   # 关闭需托管层显式允许（#0602）
auto_checkpoint = "user_turn" # user_turn | off
```

不变量：
1. shadow git 从不写用户仓库对象库；`restore(FilesOnly)` 不改变 session log。
2. 每个 `Checkpoint` 的 `user_event_id` 唯一；`Turns` 只枚举 active branch（对齐 `~/Code/pi-go/docs/16-sota-acceptance.md:42`）。
3. `restore(Both)` 必须先写 `undo` 快照再改文件；任何步骤失败都保持原子性（`WF7103`）。
4. 被放弃区间内每类副作用至少一条 `Disclosure`；扫描失败 → `WF7104`，禁止输出「无副作用」。
5. rewind 后的 replay 与真实请求字节一致（`docs/002-architecture.md:79`）。

## 5. 验证方法

用 L4 二进制 e2e 驱动「edit → run_shell(远端) → rewind → undo」全链：断言文件内容回到目标 checkpoint、`side effect not reverted` 逐条出现、undo 后文件回到还原前、shadow git 未触碰用户 `.git`。L5 用 checked-in replay fixture 断言 rewind 后 messages 等于实际请求。L6 注入 shadow git 损坏、目标 tree 缺失、副作用源不可读，分别断言 `WF7102`/`WF7103`/`WF7104` 且没有虚假成功披露。L7 随机历史检查 active branch 唯一性与 checkpoint 对齐。

## 6. 测试方案

- **L1 单测**：`test::shadow_dir_is_private`、`test::disclosure_kind_vectors`、`test::checkpoint_lookup_by_user_event_id`。
- **L2 一致性**（`RewindStore` conformance）：`test::conformance_checkpoint_restore_roundtrip`、`test::conformance_undo_is_exact`、`test::conformance_active_branch_only`。
- **L3 假 provider 集成**：`test::scripted_rewind_truncates_then_resumes`、`test::scripted_disclosure_from_tool_events`。
- **L4 二进制 e2e**：`test::e2e_rewind_files_and_undo`、`test::e2e_remote_shell_side_effect_disclosed`、`test::e2e_shadow_git_not_in_user_repo`。
- **L5 golden/replay**：`test::replay_after_rewind_equals_recorded_requests`。
- **L6 故障注入**：`test::shadow_git_corrupt_fail_closed`、`test::missing_target_treeWF7103`、`test::side_effect_scan_incomplete_denies_success`。
- **L7 property**：`test::proptest_active_branch_unique`、`test::proptest_checkpoint_ids_unique`。
- **L8 benchmark**：`test::bench_checkpoint_ms`（每回合 checkpoint < 20 ms）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | `restore(Both)` 后文件内容与目标 checkpoint 逐字节一致；用户 `.git` 的 object 数不变 | `TestRestoreRoundtripAndGitIsolation` | ✅ |
| AC-02 | 放弃区间内 `shell_remote`/`background_task`/`subagent`/`mcp_write` 各产生至少一条含 `side effect not reverted` 的结构化披露 | `TestDisclosureKinds` | ✅ |
| AC-03 | `undo_restore()` 精确回到还原前文件状态；shadow git 损坏/树缺失/扫描不完整分别报 `WF7202`/`WF7203`/`WF7204`，无虚假成功 | `TestUndoIsExact`、`TestFailClosed` | ✅ |
| AC-04 | rewind 后 `replay(log).messages` 等于假 provider 实际收到的请求；`Turns` 只枚举 active branch | `TestConversationRewindTruncates`、`TestRewindTruncatesNextRequest` | ✅ |

### 实现差异（deltas from spec）

1. **错误码改为 WF7201–WF7204**：issue 原文的 WF7101 已被 0207 的附件失败占用。
2. **shadow 仓是 bare git 对象库**（go-git），快照 = blob/tree/commit，checkpoint 存在 `refs/checkpoints/<user_entry_id>`，索引在 `checkpoints.json`；从不创建 worktree、不写用户 `.git`。
3. **会话截断是追加式**：`Session.Rewind` 追加 `KindRewind{to_seq}` 条目，投影忽略其后的条目；日志仍 append-only，`Entries` 可查。
4. **force 规则**：restore 前比较当前树与最近 checkpoint 树，不一致且未 `--force` 返回 `WF7203`（避免冲掉用户改动）。
5. **披露 fail-closed**：`disclose_irreversible=true` 且未挂载 session 时返回 `WF7204`，绝不声称“无副作用”。
6. **快照预算**：`max_snapshot_bytes`（默认 256MB）超限 `WF7202`；`.gitignore` 生效，符号链接不跟随。

## 8. 为什么这是 SOTA

| 轴 | grok-build | 本机 pi-go（先验） | wonderful（本 issue） |
|---|---|---|---|
| 文件恢复 | 明确不做（`17-sessions.md:158`） | AC-A8 文件恢复 + undo（本地文档 :45） | shadow-git 恢复 + undo，且与用户 git 隔离 |
| 副作用披露 | 无 | AC-A8 四类披露（本地文档 :45） | 结构化 `RewindDisclosure` 事件 |
| 与 replay 耦合 | 无公开契约 | AC-A5 checkpoint 对齐（本地文档 :42） | rewind 后 replay 等于实发请求 |

对应 `docs/006-sota-scorecard.md:22` 的 D1.5：目标「exact + side-effect disclosure」由 AC-01/02/03/04 机械验证。grok 选择只回会话是诚实但残缺的边界；我们把文件、副作用、replay 三者放进同一个可断言契约。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md:143` — `/rewind` 丢弃后续轮次，文件改动留在磁盘。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md:158` — 明确不恢复磁盘文件。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/17-sessions.md:35` — `rewind_points.jsonl` 每 prompt 一个点。
- `refs/grok-build/crates/codegen/xai-chat-state/src/actor/queries.rs:34` — 截断到目标 prompt index 的 actor 查询。
- `~/Code/pi-go/docs/16-sota-acceptance.md:45` — 本地先验：AC-A8 副作用披露 + 文件恢复 + undo。
- `~/Code/pi-go/docs/16-sota-acceptance.md:42` — 本地先验：AC-A5 checkpoint 按 user_event_id 匹配。
- `docs/005-testing-and-verification.md:50` — replay 等于真实请求的可执行判据。
- `docs/006-sota-scorecard.md:22` — D1.5 目标与基线。
- [unverified] grok 是否在任何路径上对 rewind 的文件做补偿：快照文档只声明不恢复文件；未找到相反实现，故按文档表述。

## 10. 风险与回滚

- **误删用户改动**：shadow git 以快照为准，覆盖式检出可能冲掉 rewind 后用户在外部编辑器写入的内容；缓解：restore 前比较 tree hash，变化时要求 `force` 并披露。
- **副作用漏报**：后台任务/MCP 写入可能没有对应 `ToolResult`；缓解：`WF7104` fail-closed，禁止「无副作用」结论；事件源清单需与 #0301/#0603 同步。
- **存储膨胀**：每回合快照增长；缓解：git object 去重 + 保留窗口配置，旧的 checkpoint 标 `WF7101` 而非静默缺失。
- **回滚**：配置 `auto_checkpoint = "off"` 可禁用自动检查点；禁用插件后 `rewind` 命令报未知能力，不动 session log。遗留项：跨工作目录的联合回退、远端执行器的反向操作均不在本 issue 范围。

## 12. Dogfooding 修正（checkpoint 会话隔离）

shadow git 每个工作目录一个，但 checkpoint ref 与索引只有 `refs/checkpoints/<user_entry_id>`。user entry id 是**每会话**的，同一工作区两个会话会互相覆盖：`wf rewind list` 对两个会话返回同一组 id，回退会拿到另一个会话的快照。现在 `Config.Session`（来自 `WF_SESSION_ID`，缺省 `root`）进入 ref 名 `refs/checkpoints/<session>/<id>`，`Checkpoints`/`find`/`latest` 都按会话过滤；插件与 CLI 都注入。`TestCheckpointsAreSessionScoped` 与 CLI 实测（两个会话各自 checkpoint、`rewind to --force` 还原正确内容）覆盖。
