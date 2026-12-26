# 0826 — tui.plan-approval: Plan 预览与审批评审视图

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0826 |
| 插件 id | `tui.plan-approval` |
| 插件类型 (PluginKind) | Plan Preview & Review Modal |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0814, 0824 |
| blocks | 0833 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | Markdown 渲染复用 `charm.land/glamour/v2` v2.1.0；按键/焦点用纯函数 reducer |

## 1. 背景与目标

Plan 模式要求模型「先探索、写方案、请求批准后才动代码」。在 C/S 架构下，用户在 TUI 中应该能看到方案正文、清楚选择「批准 / 提修改意见 / 放弃退出 plan 模式」。
最容易出错的地方是：把「提修改意见」当成「批准」，或者 `plan.md` 为空时弹窗白屏或卡在「Waiting…」无法操作。Grok 对这些细节有专门处理，我们照单吸收并加测试。

## 2. 参考实现剖析

- **grok-build**：`plan_approval_view.rs` 处理了一系列关键边角：
  - `EMPTY_PLAN_PLACEHOLDER`：当 `exit_plan_mode` 挂起但 plan 文件为空/纯空白时，给一段占位 Markdown 说明三个选项（Approve 离开并实施 / Request changes 打回规划 / Quit 放弃并关闭 plan 模式），因为空的 body 会被 Markdown viewer 拒绝（`refs/grok-build/crates/codegen/xai-grok-pager/src/views/plan_approval_view.rs:10`–`:21`）；
  - `plan_approval_status_label(has_plan)`：空 plan 时状态栏明确显示 `"No plan written: approve or request changes"` 而不是像死机一样的 `"Waiting..."`（同文件 `:23`–`:32`）；
  - `PlanApprovalFocus` 三态焦点：`Preview`（看方案滚动）、`Prompt`（决策提示）、`Commenting`（输入修改意见）（同文件 `:34`–`:39`）；
  - `PlanReviewSource` 区分 `Inline` 与 `FileBacked`（`:41`–`:45`）；
  - `PlanReviewOutcome` 明确：**提修改意见（revision）不是一种终态结果——审批评审重新打开，plan 模式保持开启**（同文件 `:47`–`:50` 注释与定义）。
- **pi**：plan 模式作为只读工具模式由 `set_mode` 切换；plan 文本作为 Markdown 消息渲染。
- **claude-code-analysis**：ExitPlanMode 工具请求用户批准计划后才允许退出只读态并执行写入。
- **deepseek-harness**：协议不带 plan 展示卡（`refs/deepseek-harness/packages/acp/acp/README.md:175`），ACP 层把 plan 留给客户端。

小结：plan 审批是一个**保持上下文状态的三态评审器**（Approve / Request changes / Quit），Request changes 只提交评审意见而不退出 plan 模式，空计划有明确文案与占位。

## 3. wonderful 的 SOTA 设计

1. **server 侧交互映射（并入 0814 交互注册表）**：当 `wfplan.Gate` 处于 `AwaitingApproval`（plan 提交 `Submit()` 后）时，
   `TurnDriver` 通过显式 seam 挂起等待审批决策；server 将它登记为一个 `kind:"plan"` 的 `Interaction` 并向订阅者发送交互请求（`_com.wonderful/session/plan_review`，或映射为带 plan options 的标准 `session/request_permission` 扩展——为保证 UI 能拿到完整 plan 正文，采用 `_com.wonderful/session/plan_review` 自定义方法，参数 `{sessionId, interactionId, planFile, planText, source, promptIndex}`，响应 `{decision: "approve"|"request_changes"|"quit", comment?: string}`）。
2. **绑定 `wfplan.Gate` 三态转换（显式 seam，server 直接调已有方法）**：
   - `approve` → 调 `gate.Approve(ApprovalSourceUI)`（复用 `wfplan` 的审批来源类型）并退出计划门控，turn 继续执行；
   - `request_changes`（必须附非空 `comment`；空意见拒绝提交）→ 调 `gate.Reject(comment)` + `gate.Revise()`（`internal/wfplan/plan.go` 已有 `Reject(reason)` 与 `Revise()` 方法），把 `comment` 作为带 `SyntheticSystemReminder` 的用户反馈送回引擎继续规划，plan 模式保持开启（**绝不调用 Approve**）；
   - `quit` → 调 `gate.Exit()` 关闭 plan 模式（turn 以 plan 未批准状态收尾，由 `wfrun` 已有的 `PlanApproved` 字段如实返回 false）。
   - 决策是共享交互（0814）：任一客户端给出决定后其他客户端收到撤销广播。
3. **TUI 审批评审视图（纯 reducer）**：
   - 渲染完整 Markdown `planText`（空/纯空白时替换为 `EMPTY_PLAN_PLACEHOLDER` 中文或对应英文说明文案），状态文案 `has_plan` 分支与 Grok 一致；
   - 焦点 `Preview`（上下滚动 plan，`Tab` 切到 Prompt）→ `Prompt`（选项卡片：`1. Approve`、`2. Request changes`、`3. Quit plan mode`）→ `Request changes` 切到 `Commenting` 文本输入框（输入意见后 `Enter` 提交）；
   - `Esc`：在 `Commenting` 回到 `Prompt`（放弃未发意见）；在 `Prompt`/`Preview` 按 `Esc` 视为 `Quit plan mode` 还是 `request_changes`？为避免误丢计划，**Esc 不直接批准也不直接 Quit**：在 `Prompt` 中把光标移到 Quit 按钮供确认（或弹二次确认），保证没有一键意外改状态。

## 4. 接口与契约

```go
type PlanReviewFocus int
const (
    FocusPlanPreview PlanReviewFocus = iota
    FocusPlanPrompt
    FocusPlanComment
)
type PlanReviewModalModel struct {
    InteractionID string
    SessionID     string
    PlanFile      string
    PlanText      string
    Focus         PlanReviewFocus
    Selected      int // 0=Approve 1=Request changes 2=Quit
    CommentDraft  string
    Scroll        int
}
```

不变量：(1) `PlanText` trim 后为空时渲染占位文案且状态行说明无计划；(2) `Request changes` 提交的 decision 绝不能映射到 `Approve`；
(3) 空 `comment` 的 `Request changes` 不发送（提示需要填写意见）；(4) 三焦点循环切换合法且 `Esc` 在 Comment 态退回 Prompt。

## 5. 验证方法

1. 三选项端到端测试（连真 `wfplan.Gate` 与 fake provider）：plan gate 挂起 → TUI 收到 plan 正文 → 分别走三条分支：
   - `approve` → `gate.State()` 变为 `PlanApproved` 且工具写被放行；
   - `request_changes`（带 `"把数据库换成 SQLite"`）→ `gate` 保持非 Approved 且回到 planning 状态，模型下一轮 provider 请求里收到这条修改意见，且 session 仍处于 plan mode；
   - `quit` → `gate.Exit()` 生效，退出 plan 模式且本次 plan 结果标记未批准。
2. 空计划测试：`PlanText = "  \n"` 时渲染结果含占位标题与三个操作说明，状态栏不含误导性正常等待文案。
3. 焦点切换测试：`Preview →(Tab)→ Prompt →(选 2)→ Comment →(Esc)→ Prompt` 的完整状态序列断言。

## 6. 测试方案

- **L1 单测**：`TestPlanReviewEmptyPlaceholderAndLabel`、`TestPlanReviewFocusTransitions`。
- **L3 集成**：`TestPlanApproveUnlocksExecution`、`TestPlanRequestChangesKeepsPlanModeAndSendsFeedback`、`TestPlanQuitExitsWithoutApproval`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0826-1 | 空计划显示明确占位与说明文案，不出现误导性的普通等待状态 | `TestPlanReviewEmptyPlaceholderAndLabel` | ⬜ |
| AC-0826-2 | `Approve` 将 plan gate 转为已批准并放行后续工具执行 | `TestPlanApproveUnlocksExecution` | ⬜ |
| AC-0826-3 | `Request changes` 保持 plan 模式且把意见发给模型继续规划，绝不触发批准 | `TestPlanRequestChangesKeepsPlanModeAndSendsFeedback` | ⬜ |
| AC-0826-4 | `Quit` 退出 plan 模式且不标记批准；三焦点与 Esc 切换正确 | `TestPlanQuitExitsWithoutApproval`、`TestPlanReviewFocusTransitions` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 简化审批弹窗（只给 Yes/No） | wonderful（本 issue） |
|---|---|---|
| 评审反馈 | 只有批准/拒绝二选一 | 支持带意见的 Request changes 回到规划循环 |
| 空计划处理 | 空白弹窗卡死 | 明确占位与状态文案（对齐 Grok） |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/plan_approval_view.rs:10` — `EMPTY_PLAN_PLACEHOLDER` 内容。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/plan_approval_view.rs:26` — 空计划状态文案函数。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/plan_approval_view.rs:34` — 三焦点枚举 `PlanApprovalFocus`。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/plan_approval_view.rs:47` — Request changes 非终态结果注释。
- `internal/wfplan/plan.go`（本仓库 `Approve`/`Reject`/`Revise`/`Exit` 方法）。

## 10. 风险与回滚

- 风险：长 plan Markdown 渲染慢 → 仅在 plan 文本首次加载或窗口宽度变化时用 `glamour` 渲染一次并缓存行切片。
- 回滚：plan gate 的 `wfplan` 原有 headless `Plan:true` 无交互路径不经过新交互方法，保持不变。
