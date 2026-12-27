# 0835 — server.status-telemetry: 真实上下文占比、Git 分支零子进程探测与状态栏预警

> M8 — Harness 全栈 SOTA 精修（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0835 |
| 插件 id | `server.status-telemetry` |
| 插件类型 (PluginKind) | Runtime Seam & Roster Telemetry |
| 里程碑 | M8 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0807, 0812, 0828 |
| blocks | — |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 复用 `internal/wfcontext/tokens` 与纯文件 `.git/HEAD` 读取，零外部依赖、零子进程 |

## 1. 背景与目标 (Problem)

当前 `internal/wfrun/runtime.go` 的 `TurnDriver` 未暴露当前上下文窗口占用，`server/roster/roster.go` 的 `RosterEntry` 也未携带 `contextPercent` 与 `gitBranch`。结果 `tui/app/status_render.go` 只能一直拿到 `0% ctx` 与空 `git` 字段，`0828` 定义的「上下文 ≥80% 琥珀色自动压缩预警」与 `git:<branch>` 状态栏项在真实会话里从未生效。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / pi**：[unverified]（`refs/` 未 materialize；本仓 `issues/0828-tui-theme-status-keys.md` §2 已记录 Grok 状态栏在 `context` 接近 80% 变琥珀色以及展示 git 分支的规格）。
- **本仓既有基础**：`tui/status/status.go:45` 已有 `ContextAlarm(st State) bool`（默认 80%）和 `ItemGit` 渲染逻辑，`server/roster/roster.go` 已承载会话元数据广播，`specs/server/roster-entry.schema.json` 以 `additionalProperties: false` 严格校验字段。

小结：只需要在 `TurnDriver` 增加一个极薄的只读 seam 方法、在 server 侧做零子进程 `.git/HEAD` 读取、扩展 `RosterEntry` 与 schema，就能端到端打通真实状态栏遥测且不影响 100 会话广播 < 5ms 的性能预算。

## 3. wonderful 的 SOTA 设计 (Design)

1. **Core 显式 Seam（`internal/wfrun`）**：
   - 在 `runtime` 上实现可选只读方法 `ContextUsage() (usedTokens, windowTokens int)`（由 `lastUsage` / `comp.Meter` / 模型窗口计算；未有 turn 时返回当前已持久条目估算或 0）。不破坏现有 `TurnDriver` 实现兼容性。
2. **零子进程 Git 分支解析（`server/roster/git.go`）**：
   - `ReadGitBranch(cwd string) string`：向上查找 `.git`（最多 16 层，遇到文件则解析 `gitdir: <path>` 支持 git worktree），读 `HEAD` 首行：
     - `ref: refs/heads/<branch>` → `<branch>`
     - 40+ hex detached HEAD → 短 SHA（前 7 位）
     - 非 git 目录或任意 IO 失败 → `""`（绝不报错、绝不 `exec.Command("git")`）。
3. **协议与 Schema 扩展（`specs/server/roster-entry.schema.json` + `server/roster` + `server/app`）**：
   - 在 `RosterEntry` 与 `specs/server/roster-entry.schema.json` 新增两个可选字段：`contextPercent`（integer, 0..100, `omitempty`）与 `gitBranch`（string, `omitempty`）。
   - `server/app.recomputeRoster()` 填充上述字段；turn 完成更新 usage 后自动触发 `recomputeRoster` 广播最新 `contextPercent`。
4. **TUI 状态栏接入（`tui/reducer` + `tui/app/status_render.go`）**：
   - `reducer.RosterRow` 新增 `ContextPercent int` 与 `GitBranch string`。
   - `tui/app/status_render.go` 透传到 `status.State`；当 `status.ContextAlarm(st)` 为真时，以粗体 `NeedsInput`（琥珀色）高亮 `<pct>% ctx`；会话有真实 `ContextPercent > 0` 时始终显示，不再隐藏。

## 4. 接口与契约 (Interface & contracts)

```go
// internal/wfrun (optional seam implemented by *runtime)
type ContextUsageReader interface {
    ContextUsage() (usedTokens, windowTokens int)
}

// server/roster/git.go
func ReadGitBranch(cwd string) string
```

不变量：(1) `ReadGitBranch` 永不派生子进程，单次调用 < 500 µs，支持普通仓库、子目录、detached HEAD 与 `gitdir:` worktree；(2) `contextPercent` 恒在 `[0, 100]` 闭区间内且通过 `specs/server/roster-entry.schema.json` 校验；(3) 100 会话 roster 广播 P95 仍 < 5 ms。

## 5. 验证方法 (Verification)

- L1 单测覆盖普通 `.git/HEAD`、子目录向上查找、detached HEAD、worktree `gitdir:` 文件与非 git 目录；
- L2 Schema 校验测试确保扩展后的 `RosterEntry` 符合 `specs/server/roster-entry.schema.json`；
- L3 集成测试验证真实 `wf-server` 完成 turn 后广播非零 `contextPercent` 与 `gitBranch`；
- L1 TUI 测试验证 `ContextPercent >= 80` 时状态栏采用 `NeedsInput` 颜色高亮并展示 `git:<branch>`。

## 6. 测试方案 (Test plan)

- L1：`TestReadGitBranchRepoWorktreeDetachedAndMissing`、`TestStatusLineShowsRealContextAlarmAndGitBranch`
- L2：`TestRosterEntrySchemaAllowsContextPercentAndGitBranch`
- L3：`TestServerRosterBroadcastsContextPercentAndGitBranch`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0835-1 | `ReadGitBranch` 纯文件零子进程解析普通仓、子目录、detached HEAD（7 位 SHA）与 worktree `gitdir:` | `TestReadGitBranchRepoWorktreeDetachedAndMissing` | ✅ |
| AC-0835-2 | `RosterEntry` 的 `contextPercent`/`gitBranch` 通过 `specs/server/roster-entry.schema.json` 校验且兼容旧字段 | `TestRosterEntrySchemaAllowsContextPercentAndGitBranch` | ✅ |
| AC-0835-3 | 真实 `wf-server` 执行 turn 后 `roster/changed` 携带真实 `contextPercent`（1..100）与 `gitBranch` | `TestServerRosterBroadcastsContextPercentAndGitBranch` | ✅ |
| AC-0835-4 | TUI 状态栏展示真实 `git:<branch>` 与 `<pct>% ctx`，且 `contextPercent >= 80` 时用 `NeedsInput` 语义色高亮 | `TestStatusLineShowsRealContextAlarmAndGitBranch` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 每帧 `exec("git")` + 硬编码 0% | wonderful（本 issue） |
|---|---|---|
| 性能（D5） | 100 会话广播 fork 100 个 git 进程 | 纯文件读 `.git/HEAD`，零子进程，保持 100 会话广播 < 5ms |
| 预警准确性 | 永远 0%，用户不知道快触顶 | 真实 token 占比 + ≥80% 琥珀色自动压缩预警 |

## 9. 溯源 (Sources & traceability)

- `internal/wfrun/runtime.go:39` — `TurnDriver` seam 定义。
- `server/roster/roster.go:44` — `RosterEntry` 结构。
- `specs/server/roster-entry.schema.json` — roster JSON Schema。
- `tui/status/status.go:45` — `ContextAlarm` 与 `ItemGit`。
- `issues/0828-tui-theme-status-keys.md` — 80% 琥珀色预警与 git 状态栏规格。
- [unverified] 未 materialize `refs/`，参考设计通过本仓 0828 规格溯源。

## 10. 风险与回滚 (Risks & rollback)

- 风险：`.git` 指向无效路径或循环符号链接 → `ReadGitBranch` 限制向上 16 层且文件读上限 4 KiB，异常一律返回 `""`。
- 回滚：两字段均为可选 `omitempty`，旧客户端自动忽略无破坏性。
