# 0837 — tui.op-feedback: Slash 控制操作结果解码与可读转录回显

> M8 — Harness 全栈 SOTA 精修（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0837 |
| 插件 id | `tui.op-feedback` |
| 插件类型 (PluginKind) | Control Op Result Presenter |
| 里程碑 | M8 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0817, 0829 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `encoding/json` 与 `tui/reducer` 既有 `EntryNotice`/`EntryCompaction`，零新依赖 |

## 1. 背景与目标 (Problem)

当前 `tui/app/session_ctl.go:53-64` 的 `opCall` 通过 `callCmd` 调用 `_com.wonderful/op/call`，把结果参数写死为 `nil`（`m.tr.Call(ctx, method, params, nil)`），**直接丢弃了服务端返回的全部 JSON 数据**。导致用户在 `wf-tui` 输入 `/status`、`/usage`、`/doctor`、`/skills`、`/mcp`、`/hooks`、`/compact`、`/plan-view`、`/model` 时，服务端执行成功但屏幕上没有任何可见反馈。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / pi / claude-code-analysis**：[unverified]（`refs/` 未 materialize；本仓 `issues/0817-server-control-bridge.md` 与 `issues/0829-tui-commands-autocomplete.md` 定义了 `_com.wonderful/op/call` 返回 `{"ok": true, "result": <json>}`）。
- **本仓既有基础**：`tui/reducer/types.go` 已有 `EntryNotice` 与 `EntryCompaction`，`tui/app/render_session.go` 已按 `EntryKind` 语义着色。

小结：把 `opCall` 升级为带类型响应的 `opResultMsg`，用一个纯函数格式化器将 `result` 转为简洁可读的转录条目并同步本地状态（模型名/会话标题），即可让所有内置 slash 命令真正闭环可用。

## 3. wonderful 的 SOTA 设计 (Design)

1. **带结果回传的 `opCall`（`tui/app/session_ctl.go` + `update.go`）**：
   - 解码 `_com.wonderful/op/call` 响应 `{ok bool, result json.RawMessage}` 为 `opResultMsg{sessionID, op, args, result, err}`。
   - 若 `err != nil`，继续通过 `pushError(err)` 呈现错误；若成功，调用纯函数 `formatOpResult(op, result)` 生成简洁多行可读文本。
2. **纯函数结果格式化器（`tui/app/op_format.go`）**：
   - `context.compact` → 追加 `EntryCompaction`（展示压缩摘要/释放信息，如 `compacted context` + summary）。
   - `context.status` / `usage.get` / `cost.get` / `doctor.run` → 格式化关键 `key: value` 摘要（token 数、窗口占比、sessions/spans/p95 等，过滤空值，最多 12 行不刷屏）。
   - `skill.list` / `mcp.list` / `hooks.list` / `model.list` → 格式化紧凑条目列表（空时明确显示 `none configured`）。
   - `model.set` / `effort.set` / `session.rename` → 输出明确确认（如 `model set to <id>`、`session renamed to <title>`），并**立即更新本地 `Roster` 对应会话的 `ModelID`/`Title`** 使状态栏与顶栏实时刷新！
   - `plan.enter` / `plan.view` → 展示计划状态或计划正文摘要。
   - 其它任意 op → 优雅降级为紧凑 `key: value` 或单行 JSON 摘要（上限 512 字节）。
3. **纯 Reducer 消息（`tui/reducer`）**：
   - 新增 `AppendEntryMsg{SessionID, Kind, Text}`（支持 `EntryNotice`/`EntryCompaction`/`EntryError`），保持 `Reduce` 100% 纯函数不直接修改 `m.state.Sessions` 内部切片。

## 4. 接口与契约 (Interface & contracts)

```go
// tui/reducer/types.go
type AppendEntryMsg struct {
    SessionID string
    Kind      EntryKind
    Text      string
}

// tui/app/op_format.go
func formatOpResult(op string, args, result json.RawMessage) (reducer.EntryKind, string)
```

不变量：(1) 每个成功的 `_com.wonderful/op/call` 都在当前会话产生一条可见、非空的转录反馈条目；(2) `context.compact` 产出 `EntryCompaction`，其余产出 `EntryNotice`；(3) `model.set` 与 `session.rename` 成功后状态栏/顶栏立即反映新值；(4) 超大 JSON 响应经有界截断，绝不撑爆渲染。

## 5. 验证方法 (Verification)

- L1 单测覆盖各类 op 响应（对象/数组/空列表/超大响应）的纯函数格式化；
- L2 `tui/tests/app/` 集成测试验证输入 `/status`、`/compact`、`/model`、`/rename`、`/skills` 后转录出现对应格式化输出且状态栏/顶栏同步更新。

## 6. 测试方案 (Test plan)

- L1：`TestFormatOpResultCoversCoreOpsAndBoundsSize`
- L2：`TestAppSlashOpFeedbackRendersInTranscriptAndUpdatesHeader`、`TestAppCompactOpAppendsCompactionEntry`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0837-1 | `_com.wonderful/op/call` 响应不再丢弃，`/status`、`/usage`、`/doctor`、`/skills`、`/mcp` 在转录中渲染可读 `EntryNotice` | `TestAppSlashOpFeedbackRendersInTranscriptAndUpdatesHeader` | ⬜ |
| AC-0837-2 | `/compact` 成功后在转录中追加 `EntryCompaction` 条目（含摘要或确认文案） | `TestAppCompactOpAppendsCompactionEntry` | ⬜ |
| AC-0837-3 | `/model <id>` 与 `/rename <title>` 成功后即时刷新状态栏模型名与会话顶栏标题 | `TestAppSlashOpFeedbackRendersInTranscriptAndUpdatesHeader` | ⬜ |
| AC-0837-4 | 格式化器对空列表、未知 op 及超大 JSON（>4 KiB）均有界、无 panic、输出简洁可读 | `TestFormatOpResultCoversCoreOpsAndBoundsSize` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 静默丢弃 op 返回值 | wonderful（本 issue） |
|---|---|---|
| 命令闭环 | 敲 `/status` 毫无反应 | 结构化摘要内联进转录 + 状态栏即时同步，所见即所得 |

## 9. 溯源 (Sources & traceability)

- `tui/app/session_ctl.go:53` — 当前丢弃响应的 `opCall`。
- `server/app/control.go:59` — `_com.wonderful/op/call` 返回 `{"ok": true, "result": out}`。
- `issues/0817-server-control-bridge.md` & `issues/0829-tui-commands-autocomplete.md` — 控制面桥接与 slash 规格。
- [unverified] 未 materialize `refs/`，以上均溯源至本仓源码与规格。

## 10. 风险与回滚 (Risks & rollback)

- 风险：后台发现调用 `op.list`/`skill.list`（`syncOnReady` 内部触发）不该污染用户转录 → 仅用户显式执行的 `opCall` 产出 `opResultMsg` 写入转录，`syncOnReady` 继续使用独立的 `syncDoneMsg`。
- 回滚：纯展示层增量，不影响 wire 协议与 server。
