# 0814 — server.interactions: 多客户端共享交互与 first-answer-wins

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0814 |
| 插件 id | `server.interactions` |
| 插件类型 (PluginKind) | Shared Interaction Coordinator |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0808, 0809, 0810 |
| blocks | 0823, 0824 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 复用 `wfapproval.Broker` 原子 Resolve 语义与 server 内存交互注册表；不引分布式锁库 |

## 1. 背景与目标

C/S 架构下，会话 A 的一个权限弹窗（或 `ask_user` 问题）可能同时出现在 TUI 和另一块屏幕（未来 GUI）上。
如果 TUI 的用户按了 `y` 放行，GUI 上的弹窗还停在屏幕上等人点——用户一点就会变成第二次应答，轻则报错「ticket 不存在」，重则状态混乱。
Grok 对此有明确设计（first-answer-wins + 广播撤销），本 issue 在 server 侧统一实现这个协调器。

## 2. 参考实现剖析

- **grok-build**：Grok 把 `session/request_permission`、`ask_user_question`、`exit_plan_mode` 等反向请求列为共享阻塞交互，向每个订阅客户端广播，
  **任何客户端都可以渲染并回答，先到先得（first-answer-wins）**（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:507` 注释与 `:505`–`:515`）。
  每次交互用 `tool_call_id` 缓存 pending 状态以便新 attach 客户端重放弹窗（`server.rs:521` 注释），并在收到 `InteractionResolved`（`sessionUpdate == "interaction_resolved"`）时从缓存驱逐（`server.rs:538`）。
  TUI 侧测试明确验证：收到 `interaction_resolved` 后撤销匹配的权限弹窗、撤销问题弹窗、撤销 plan 审批、未知 `tool_call_id` 则无操作（`refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/tests/interactions.rs:5`）。
- **pi**：交互通过单一前端 handler 处理，天然只有一个答案来源，不存在多前端竞争但也没有多屏协同能力。
- **claude-code-analysis**：本地权限弹窗只绑定单个 UI 实例。
- **deepseek-harness**：`session/wait` 对空闲 parked input 子会话的处理说明状态变化通知必须先于等待响应发出（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`）。

小结：共享交互的关键不在「广播弹窗」，而在于 **服务端原子决议 + 广播已决议事件 + 新客户端 attach 时重放未决交互 + 重复应答幂等安全** 这四件事闭环。

## 3. wonderful 的 SOTA 设计

1. **统一交互注册表 `InteractionRegistry`**：server 内所有阻塞交互（权限 approval、`ask_user`、plan 审批）统一登记为一个结构：
   `{interactionId, sessionId, kind ("permission"|"ask"|"plan"), toolCallID, payloadJSON, createdAt, state ("open"|"resolved"|"cancelled"), resolvedBy?}`。
2. **first-answer-wins 原子性**：每个 `interactionId` 配一个原子 CAS（`state: open → resolved`）。
   - 第一个合法答案在 `sync.Mutex` 下完成「标记 resolved → 调用底层解除阻塞回调（Approve/Answer）→ 生成结果」，后续并发或迟到的应答不再调用底层解除阻塞回调，而是返回 `{accepted: false, alreadyResolved: true, outcome: <第一次的结果>}`（幂等提示，绝不报错吓到用户，也不二次执行工具）。
3. **撤销广播**：每当一个交互变为 `resolved` 或 `cancelled`，server 立即向该 session 所有订阅者发 `_com.wonderful/interaction/resolved` 通知：
   `{sessionId, interactionId, toolCallId, outcome}`。收到通知后各客户端弹窗立即关闭（0824 消费）。
4. **attach 重放**：客户端新 `session/load`、`session/resume` 或 `_com.wonderful/roster/subscribe` 后，server 自动把该 session（或所有可见 session）仍处于 `open` 状态的交互重发给这个新客户端（按 session 过滤，**重放只发新加入客户端**，不发给已有客户端以免已有客户端已处理的交互被误弹）。
5. **跨会话隔离**：不同 session 的交互 ID 独立命名空间，客户端应答时必须携带匹配的 `sessionId` 与 `interactionId`，不匹配拒绝。

## 4. 接口与契约

```go
type Interaction struct {
    ID         string          `json:"interactionId"`
    SessionID  string          `json:"sessionId"`
    Kind       string          `json:"kind"` // permission | ask | plan
    ToolCallID string          `json:"toolCallId,omitempty"`
    State      string          `json:"state"` // open | resolved | cancelled
    Payload    json.RawMessage `json:"payload"`
}

type ResolveResult struct {
    Accepted       bool   `json:"accepted"` // true = 本次应答生效；false = 已处理过（幂等）
    AlreadyClosed  bool   `json:"alreadyClosed"`
    Reason         string `json:"reason,omitempty"`
}

type InteractionRegistry interface {
    Open(in Interaction) Interaction // 登记并返回，若同 ID 已存在则返回现有
    Resolve(sessionID, id string, answer func() error) (ResolveResult, error) // answer 只在 CAS 成功者里执行
    CancelSession(sessionID string) []Interaction                           // turn 取消时批量关闭并返回需广播的项
    OpenForSession(sessionID string) []Interaction                          // attach 重放
}
```

不变量：(1) 对同一 `id` 并发调用 `Resolve` N 次，`answer` 回调恰被执行 0 或 1 次（成功应答则恰为 1 次）；
(2) 关闭操作与 `OpenForSession` 线性一致：一旦 `Resolve` 返回，随后任何 `OpenForSession` 不再包含该 `id`；
(3) 非法 sessionID 与 interactionID 配对被拒绝。

## 5. 验证方法

1. 50 并发竞争测试：对同一个 open interaction 起 50 个 goroutine 同时提交不同答案（25 个 allow、25 个 deny），断言：
   `accepted:true` 恰有 1 个、`accepted:false` 有 49 个、底层 `answer` 回调恰执行 1 次、关闭通知广播恰发送 1 次，且最终工具结果与唯一胜者的答案一致。
2. attach 重放测试：开 2 个交互，客户端 A 接入收到重放并答掉 1 个；客户端 B 随后接入只收到剩下 1 个 open 交互，收不到已关闭的那个。
3. turn 取消测试：`CancelSession` 把本 session 全部 open 交互标记 cancelled，其它 session 的不受影响。

## 6. 测试方案

- **L1 单测**：`TestInteractionRegistryIdempotentResolve`、`TestInteractionCancelSessionOnlyAffectsTarget`。
- **L3 并发集成**：`TestFiftyConcurrentResolvesExactlyOnce`、`TestInteractionReplayForLateAttachOnlyOpen`。
- **L7 property**：`TestProptestInteractionLifecycleLinearizable`（`go test -race` 下 200 轮随机并发 open/resolve/cancel）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0814-1 | 50 并发竞争应答时底层回调恰执行 1 次，其余 49 次幂等返回 `accepted:false` | `TestFiftyConcurrentResolvesExactlyOnce` | ⬜ |
| AC-0814-2 | 每次决议恰好触发一次撤销广播，供所有客户端撤回弹窗 | `TestFiftyConcurrentResolvesExactlyOnce` | ⬜ |
| AC-0814-3 | 新接入客户端只重放当前仍 open 的交互，已关闭的不重放、不重复发给老客户端 | `TestInteractionReplayForLateAttachOnlyOpen` | ⬜ |
| AC-0814-4 | 取消会话只撤销该会话交互；任意随机并发序列下状态线性一致且 `-race` 通过 | `TestInteractionCancelSessionOnlyAffectsTarget`、`TestProptestInteractionLifecycleLinearizable` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader | wonderful（本 issue） |
|---|---|---|
| 先到先得 | 广播弹窗 + InteractionResolved（`server.rs:507`、`interactions.rs:5`） | 同等模型 + 显式原子注册表与幂等返回契约 |
| 类型统一 | 4 种方法各走自己的解析器（permission/ask/plan/elicit） | 统一 `Interaction` 闭集（permission/ask/plan），一套状态机管理 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:507` — 共享交互广播与 first-answer-wins。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:525` — 按 toolCallId 提取交互标识缓存 pending。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:538` — `InteractionResolved` 事件驱逐缓存。
- `refs/grok-build/crates/codegen/xai-grok-pager/src/app/acp_handler/tests/interactions.rs:5` — 权限/问题/plan 撤销测试清单。
- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— `session/request_permission` 响应格式。

## 10. 风险与回滚

- 风险：`answer` 回调里又回调进 `InteractionRegistry` 造成死锁 → `Resolve` 在锁内只做状态变更，锁释放后（或独立 goroutine 串行化完成后）再执行底层 `answer` 回调并先占住「executing」状态防重复。
- 回滚：单客户端时 `Resolve` 直接生效，行为与普通阻塞请求一致。
