# 0827 — tui.rewind-view: Rewind 检查点视图与 server Rewind seam

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0827 |
| 插件 id | `tui.rewind-view` |
| 插件类型 (PluginKind) | Rewind UI & Explicit Server Seam |
| 里程碑 | M7 |
| 优先级 | P2 |
| 状态 | proposed |
| depends-on | 0807, 0820 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P2` |
| 复用 (reuse) | 复用已有 `internal/wfrewind.Store`（`Checkpoints`/`Restore`/`UndoRestore`）与 shadowgit；无新依赖 |

## 1. 背景与目标

Rewind（回滚对话与文件状态到之前的检查点）是 coding agent 的杀手级恢复功能，仓库已有完整的 shadowgit 实现（`0503`，`wf rewind list|to|undo` CLI 可用），
但还没有可供前端调用的会话级 server seam 与可视化界面。本 issue 在 server 侧显式封装 `wfrewind.Store`，并在 TUI 提供检查点选择、影响预览与回滚结果展示。

## 2. 参考实现剖析

- **grok-build**：`rewind.rs` 定义了前端需要的完整数据结构（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/rewind.rs:11`–`:54`）：
  `RewindPointInfo`（`prompt_index`、`created_at`、`num_file_snapshots`、`prompt_preview`、`has_file_changes`），
  `RewindResponse`（`success`、`target_prompt_index`、`reverted_files`、`clean_files`、`conflicts`、`error`、`mode`、`prompt_text`），
  `RewindConflictInfo`（`path`、`conflict_type`），以及多阶段 UI 状态机 `RewindPhase`（`Loading` → `Picker{points, selected}` 等，`rewind.rs:57`–`:62`）。
- **pi**：会话 rewind 通过树形 entry 分支回到某个点（与本仓库 conversation reset 或 shadowgit restore 不同模型），TUI 列出可选点。
- **claude-code-analysis**：回滚以消息历史 checkpoint 与文件快照配合实现。
- **deepseek-harness**：UI 展示由客户端承担（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

本仓库接口核实：`wfrewind.Store` 已有 `Checkpoint(ctx, userEntryID)`、`Checkpoints() []Checkpoint`（按 session 过滤）、
`Restore(ctx, RestoreRequest{To, Scope: ScopeBoth|ScopeFiles|ScopeConversation, Force}) ([]Disclosure, error)` 与 `UndoRestore(ctx) error`
（`internal/wfrewind/store.go:116`、`:150`、`:185`、`:239`），且 `AttachSession` 支持按会话挂载（`internal/wfrewind/store.go:111`）。

## 3. wonderful 的 SOTA 设计

1. **server 侧显式 Rewind seam（并入 `internal/engineseam`）**：
   - 方法（符合 ADR 0008 `_` 前缀规范）：
     - `_com.wonderful/rewind/list` `{sessionId}` → `{points: [{entryId, createdAt, fileCount, promptPreview, hasFileChanges}], canUndo: bool}`；
     - `_com.wonderful/rewind/preview` `{sessionId, targetEntryId}` → 只读预检：列出预计受影响文件（或提示无法精确预检时的冲突列表说明）与提示摘要；
     - `_com.wonderful/rewind/to` `{sessionId, targetEntryId, scope: "both"|"files"|"conversation", force: bool}` → 执行 `Store.Restore` 并返回 `{success, revertedFiles, cleanFiles, conflicts, disclosures}`；
     - `_com.wonderful/rewind/undo` `{sessionId}` → 执行 `Store.UndoRestore`（回滚刚才的 restore）。
   - **安全不变量（硬约束）**：目标 session 正在 `working` 或 `needs_input` 时，`rewind/to` 一律先拒绝（返回 `session_busy`，要求用户先 `session/cancel`），绝不边跑工具边回滚工作区！
   - `wfrewind.Store` 实例归属 Runtime：0807 `OpenRuntime` 创建 Runtime 时从 graph 中获取（或 `AttachSession` 绑定）并暴露给 `TurnDriver` 的 `RewindSeam()`；`Store` 内部 `session` 必须等于当前 sessionID（配合 0806 的 Scope 隔离），防止回滚串到别的会话。
2. **TUI Rewind 视图（状态机 `RewindUIState`）**：
   - 打开方式：`Ctrl+R` 冲突注意——dashboard 上 `Ctrl+R` 是重命名，所以会话详情视图里用 `/rewind` 命令或 `Ctrl+Shift+R`（或用 Alt+R，文档写明）打开；
   - 阶段 `Loading` → `Picker{Points, Selected, Scope}`（列表显示时间、`prompt_preview` 截断到安全宽度、`fileCount`、是否可撤销回滚）→ `Confirm{Scope 选择: 对话+文件 / 仅文件 / 仅对话}` → `Result`（显示 `reverted_files`（已回退）、`clean_files`（无冲突已跳过）、`conflicts`（冲突路径+原因高亮）以及 `[撤销回滚 (Undo)]` 按钮）。
   - `force` 默认 `false`：遇到工作区有未快照的用户改动冲突时不强覆盖，如实展示冲突列表让用户决定是否勾选「强制覆盖」再发一次。

## 4. 接口与契约

```go
type RewindPointView struct {
    EntryID         uint64 `json:"entryId"`
    CreatedAt       string `json:"createdAt"`
    FileSnapshots   int    `json:"numFileSnapshots"`
    PromptPreview   string `json:"promptPreview"`
    HasFileChanges  bool   `json:"hasFileChanges"`
}
type RewindResultView struct {
    Success     bool     `json:"success"`
    Reverted    []string `json:"revertedFiles"`
    Clean       []string `json:"cleanFiles"`
    Conflicts   []string `json:"conflicts"`
    CanUndo     bool     `json:"canUndo"`
}
```

不变量：(1) `working`/`needs_input` 会话调用 `rewind/to` 时文件零改动且返回 busy 错误；
(2) 回滚成功后 UI 重新加载该 session 会话上下文（触发一次 `session/load` 刷新转录），旧转录残留提示明确展示在结果卡片中；
(3) `canUndo=true` 时 Undo 能恢复 restore 前状态。

## 5. 验证方法

1. server seam e2e：Runtime 跑两轮修改文件的 fake 工具 turn（产生 2 个 checkpoint）→ `_com.wonderful/rewind/list` 返回 ≥2 个点 → 回滚到第 1 个 → 断言磁盘文件恢复为第 1 轮后的字节且 `revertedFiles` 非空 → 调 `undo` 断言文件再次恢复为回滚前字节。
2. 忙碌保护测试：turn 正在跑时调 `rewind/to` → 返回错误且磁盘文件未变。
3. 会话隔离测试：session A 和 session B 各自在不同目录有 checkpoint，A 调 rewind 只恢复 A 的文件不影响 B。
4. UI 状态机测试：Picker 上下移动 → 选 scope → Confirm → Result 展示冲突列表 → 点 Undo 成功提示；`force=false` 冲突时勾选强制再提交传 `force:true`。

## 6. 测试方案

- **L1 单测**：`TestRewindUIStateTransitions`。
- **L3 集成**：`TestServerRewindListRestoreAndUndo`、`TestServerRewindRejectsBusySession`、`TestRewindScopedToSingleSession`。
- **L5 golden**：`TestRewindPickerAndResultGolden`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0827-1 | `rewind/list`/`to`/`undo` 经 server seam 真实回滚并撤销恢复文件与对话上下文 | `TestServerRewindListRestoreAndUndo` | ⬜ |
| AC-0827-2 | `working`/`needs_input` 会话回滚被拒且磁盘零修改 | `TestServerRewindRejectsBusySession` | ⬜ |
| AC-0827-3 | 回滚只影响目标 session 的文件与检查点 | `TestRewindScopedToSingleSession` | ⬜ |
| AC-0827-4 | TUI Picker→Confirm→Result 流程与冲突/Undo 展示 golden 一致 | `TestRewindUIStateTransitions`、`TestRewindPickerAndResultGolden` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | CLI `wf rewind` | wonderful（本 issue） |
|---|---|---|
| 使用方式 | 手抄 entry id 再执行 | 可视化 preview 列表 + 三档 scope + 冲突高亮 + 一键 Undo |
| 并发安全 | 单进程无冲突 | server 强制 busy 拒绝 + Scope session 隔离 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/rewind.rs:11` — `RewindPointInfo` 字段。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/rewind.rs:31` — `RewindResponse` 结果字段。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/rewind.rs:57` — `RewindPhase` 阶段状态机。
- 本仓库：`internal/wfrewind/store.go:111`–`:116`、`internal/wfrewind/store.go:150`、`internal/wfrewind/store.go:185`、`internal/wfrewind/store.go:239`、`internal/wfcli/rewind.go`（参数与 scope 映射参考）。

## 10. 风险与回滚

- 风险：`Restore` 后正在打开的引擎内存上下文与回滚后的持久对话不一致 → 执行回滚前要求 `Runtime` 处于 idle，回滚后通过 Runtime 的 `ReloadContext` 钩子从 durable log 重投影上下文（显式加在 0807 `TurnDriver` 上的可选方法 `ReloadFromDurable(ctx)`，本 issue 包含其实现与测试）。
- 回滚：`_com.wonderful/rewind/*` 失败不影响普通 prompt。
