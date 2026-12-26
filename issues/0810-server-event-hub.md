# 0810 — server.event-hub: 多客户端事件扇出、回放隔离与断线补拉

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0810 |
| 插件 id | `server.event-hub` |
| 插件类型 (PluginKind) | Event Fan-out & Replay Hub |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0803, 0807 |
| blocks | 0814, 0815, 0819 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 复用 `wfcore.AgentEvent` / `MarshalAgentEvent`（`wf.event.v1` 序列化）与 durable entries 只读回放；不新引事件库 |

## 1. 背景与目标

在 C/S server 中，同一个 session 可能同时被多个客户端观察（TUI + 未来 GUI + 编辑器）。事件扇出面临四个典型陷阱：
(1) 多个订阅者共享一条 channel 互相抢事件；
(2) `session/load` 回放历史时，后台 turn 仍在实时产出事件，回放与实时流交错造成客户端画面跳乱；
(3) 慢客户端（GUI 卡顿）阻塞 server 或把内存吃爆；
(4) 客户端断线重连后漏掉中间几十秒的事件。本 issue 实现 `EventHub` 统一解决。

## 2. 参考实现剖析

- **grok-build**：Grok 的教训写得非常具体——在 leader `server.rs` 注释里：实时广播与 `session/load` 回放必须隔离，回放帧打上目标 client 标记后**只路由给正在 load 的那个客户端**，
  实时 turn delta 则继续广播给所有订阅者（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:424`–`:432`）。Grok 用一个专门的缓冲区（`load_live_buffer`）在 attach 响应完成前暂存实时广播，避免回放途中穿插实时增量。
- **pi**：`EventBus` 发布者/订阅者解耦，事件带类型与 payload，headless stream-json 顺序输出事件供消费者增量重放（`refs/pi/packages/tui/README.md:3` 的差分更新哲学也要求增量事件有序）。
- **claude-code-analysis**：多路事件经由查询引擎事件流分发给渲染层，消费慢会影响渲染帧率（`refs/claude-code-analysis/analysis/01-architecture-overview.md:314` TUI 与状态层章节）。
- **deepseek-harness**：SDK 规定等待返回前，等待期间提交的通知必须在同一传输上先于响应发出（`refs/deepseek-harness/packages/sdk/protocol/README.md:63` 末尾「Notifications committed during the wait precede its response on the same transport」）——**因果顺序保证**的好范例。

小结：`EventHub` 必须保证同一连接内「历史回放 → replay barrier → 实时流」严格有序，并为慢消费者与断线重连提供明确的补拉机制。

## 3. wonderful 的 SOTA 设计

1. **唯一事件信封 `SequencedEvent`**：每条经 Hub 的事件包含 `{sessionId, seq (单调 uint64), generation, type, payload(wf.event.v1 字节或对象), tsMs}`。
   由 Hub 单写者（每个 session 一个 `EventHub` goroutine 或无锁 seq 发号器）发号，保证同 session `seq` 严格递增无空洞（被丢弃的旧 generation delta 不占 seq 或用显式 tombstone 记录，保证消费端可检测空洞）。
2. **回放与实时隔离（核心正确性）**：
   - 当客户端调 `session/load` 或 `_com.wonderful/session/since_seq` 时，Hub 为该客户端建立一个「捕获队列」（recording buffer），在此期间发给该客户端的新实时事件**先进入捕获队列，不直接发网络**。
   - server 把持久历史（durable entries / 回放事件）以回放标记（`session/update` 的 `_meta["com.wonderful/isReplay"] = true`）**只发给发起请求的这个客户端**；全部历史写完后写入一个内部 barrier，再按序发送捕获队列里的实时事件。
   - 其它正在看实时流的客户端在这期间照常收到实时流，**绝不会被回放的旧 `text_delta` 刷屏**（直接修掉无隔离回放系统的串台 bug）。
3. **有界队列与慢消费者策略**：每个订阅者独立发送队列（默认 2048 帧）。队列满时：文本 delta 类高频率帧可合并（相邻同 `generation` 的 `text_delta` 拼接成一条，不丢字节），合并后仍满则向该客户端发 `_com.wonderful/lagged {lastSeq, droppedCount}` 并关闭该订阅连接（客户端收到后重连走 `since_seq` 补拉）；绝不阻塞引擎 turn！
4. **历史环形缓存 + 持久补拉**：Hub 内存保留最近 `N`（默认 10,000）条事件供 `since_seq` 快速补拉；更早的缺口从 `wfdurable.Session.Entries(conv)` 重建为快照提示客户端走 `session/load`（显式报错或返回 `requiresReload: true`，不伪造缺失事件）。

## 4. 接口与契约

```go
type EventEnvelope struct {
    SessionID  string          `json:"sessionId"`
    Seq        uint64          `json:"seq"`
    Generation uint64          `json:"generation,omitempty"`
    Type       string          `json:"type"`
    Payload    json.RawMessage `json:"payload"`
    TSMS       int64           `json:"tsMs"`
}

type EventHub interface {
    Publish(ev wfcore.AgentEvent)                       // 非阻塞（引擎 turn 绝不因慢客户端卡住）
    Subscribe(sessionID string, clientID uint64) Subscription
    // CatchUp: 历史回放 + 期间捕获实时帧排入队列 + 然后才放实时帧；严格保序
    CatchUp(ctx context.Context, sub Subscription, sinceSeq uint64, replay func() error) (lastSeq uint64, err error)
}
```

不变量：(1) 同一订阅连接上 `seq` 单调不减且从不重复；(2) `CatchUp` 完成后该客户端看到的历史无缺口或收到显式 `requiresReload`；
(3) 慢订阅者队列满只影响该订阅者，其他客户端实时接收延迟 P99 < 10 ms；(4) 多订阅者每人都收到全量实时事件（不抢队列）。

## 5. 验证方法

1. 多播隔离测试：订阅者 A、B 同时订阅，发布 500 条事件，断言 A、B 各收到 500 条相同 seq 序列。
2. 回放竞态测试（关键）：goroutine 以极快速度持续 `Publish` 实时 delta，同时客户端调 `CatchUp` 回放 1000 条历史，断言该客户端收到的流严格是「纯历史前缀 + 严格接续的实时流」，且另一客户端 B 在全程收到的只有实时流、没有任何 replay 标记的旧帧。
3. 慢客户端压力测试：订阅者 C 不读 socket（或队列不消费）持续 30 秒，断言引擎 `Publish` 延迟与另一正常订阅者 D 的接收延迟不受明显影响；C 收到 `lagged` 或被断开并能用 `since_seq` 恢复。
4. 文本合并无损测试：相邻 delta 合并后拼接总文本与原始拼接逐字节一致。

## 6. 测试方案

- **L1 单测**：`TestEventHubMulticastsIdenticalSeq`、`TestEventHubMergesAdjacentTextLosslessly`、`TestEventHubCoalescesWithoutSeqGapConfusion`。
- **L3 并发集成**：`TestCatchUpIsolatesLiveBroadcastAndPreservesOrder`、`TestSlowSubscriberDoesNotBlockEngineOrPeers`。
- **L7 property**：`TestProptestEventOrderingAndMonotonicSeq`（随机并发 Publish/CatchUp/断开 500 轮）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0810-1 | 多个订阅者各自收到完整相同 seq 序列（互不抢事件） | `TestEventHubMulticastsIdenticalSeq` | ⬜ |
| AC-0810-2 | 回放期间实时帧被缓存到回放后发送，其它订阅者不收回放帧，因果顺序严格（回放 → barrier → 实时） | `TestCatchUpIsolatesLiveBroadcastAndPreservesOrder` | ⬜ |
| AC-0810-3 | 慢订阅者不会阻塞引擎 turn 或拖慢其他订阅者，滞后时显式发 lagged 或断连 | `TestSlowSubscriberDoesNotBlockEngineOrPeers` | ⬜ |
| AC-0810-4 | 文本 delta 合并字节无损，任意并发 Publish/CatchUp 下 `seq` 单调无重复 | `TestEventHubMergesAdjacentTextLosslessly`、`TestProptestEventOrderingAndMonotonicSeq` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader | wonderful（本 issue） |
|---|---|---|
| 回放隔离 | `_meta` 标记回放单播 + `load_live_buffer`（`server.rs:424`–`:432`） | 内建 Capture-buffer CatchUp 契约 + property 并发证明无交错 |
| 慢消费者 | 发现 channel closed 打 warn 继续发（`server.rs:2217`） | 文本合并 + 显式 `lagged` 序号告知客户端从哪里补拉 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:424` — 回放与实时广播需缓冲隔离。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:432` — 回放只路由给正在 load 的客户端。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — 通知先于同连接后续响应发出。
- `refs/pi/packages/tui/README.md:3` — 增量差分渲染要求增量流可靠。
- 本仓库：`internal/wfcore/events.go`（`EventBus`/`MarshalAgentEvent`/`IsStaleDelta`）。

## 10. 风险与回滚

- 风险：`text_delta` 合并导致 UI 打字感变化 → 合并只在队列积压时发生，默认空闲时每条实时即时发。
- 回滚：`EventHub` 是 server 新增组件，失败时可退化为「只广播不缓存、重连走全量 `session/load`」的降级策略。
