# 0819 — tui.client-transport: TUI 协议客户端、断线重连与增量恢复

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0819 |
| 插件 id | `tui.client-transport` |
| 插件类型 (PluginKind) | Client Protocol Transport |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0804, 0805 |
| blocks | 0820, 0831 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 标准库 `net`/`encoding/json` + 自实现窄接口帧读写（对齐 0803 schema）；不引 TUI 之外的网络框架 |

## 1. 背景与目标

TUI 是一个纯协议客户端：所有 session 状态、对话历史、工具事件、审批弹窗都来自 server，TUI 自己不跑引擎。
因此 TUI 需要一个稳健的传输层：把网络收发完全隔离在后台 goroutine 中，把进来的帧解析成类型化消息投递给 UI 主循环；
断线时自动重连并恢复现场；连不上或 server 重启时 UI 不卡死、不崩溃。

## 2. 参考实现剖析

- **grok-build**：`LeaderBridge` 负责把底层 socket 通道桥接成 ACP channel，源码注释专门处理「旧连接发失败的行不能重发到新连接」（避免重复发送），
  有 `DroppedStale` 结果枚举（`refs/grok-build/crates/codegen/xai-grok-pager/src/acp/leader_bridge.rs:35`）并处理重连超时与取消（`leader_bridge.rs:25`–`:40` 区域的 cancel 逻辑）。
  重连参数（基础延迟、最大退避、有界次数）由 `ReconnectPolicy` 控制（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:120`），并用递增的 `generation` 让观察者即使遇到快速状态翻转也能识别重连（`mod.rs:896`）。
- **pi**：`rpc-client.ts` 管理子进程 stdin/stdout 请求与响应 ID 关联，协议帧按 JSONL 一一对应。
- **claude-code-analysis**：CLI 的会话连接与流式消费断开通过中断令牌取消（`refs/claude-code-analysis/analysis/01-architecture-overview.md:239` 的 `QueryEngine` 无 UI 设计使网络层可替换）。
- **deepseek-harness**：`session/wait` 承诺等待期间产生的通知先于响应返回（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`），客户端可以安全地先订阅再等响应。

小结：客户端网络层必须满足三条硬性质：**UI 主循环零阻塞、旧连接延迟到达的帧不能污染新会话视图、重连后按明确游标补齐状态**。

## 3. wonderful 的 SOTA 设计

1. **双向 goroutine 隔离**：`Transport` 含读循环与写队列两个 goroutine：
   - 读循环：逐帧读取（`FrameReader` 语义），解析为 `Envelope`（响应按 `id` 分发到 pending channel，通知/`_` 请求进入 `events chan InboundMsg`）。UI 主循环从 `events` 消费，网络抖动绝不阻塞渲染。
   - 写队列：单 writer goroutine 消费 `outCh`（容量有界，默认 256），通过 `Send(ctx, method, params, result any) error` 分配单调递增整数请求 `id` 并登记 pending 表；`Notify(...)` 只入队不登记 pending。
2. **超时与取消**：所有带 `id` 的请求支持调用方 `ctx` 取消：ctx 结束时从 pending 表移除该 id 并关闭对应 channel（迟到响应直接丢弃），调用方返回 `ctx.Err()`。
3. **自动重连状态机**：连接断开时：
   - 把全部未完成 pending 请求以明确错误 `ErrDisconnected` 唤醒（避免调用方永久等待）；
   - 发布状态事件 `ConnectionState{State: "reconnecting", Attempt: n, Generation: g}`（每次重连成功 `g` 递增，类似 Grok `generation` 机制）；
   - 按指数退避重试：`100ms → 200ms → ... → 5s` 上限，带 ±20% 随机抖动；按需模式（`autoSpawn`）在达到第 3 次失败后可触发 connect-or-spawn（0818）。
   - 重连成功后的恢复流程严格有序：重新 `initialize`（交换客户端能力与 token 握手）→ 对每个已打开会话发 `session/resume` → 用本地最后收到的 `lastSeq` 调 `_com.wonderful/session/since_seq`（若 server 提示缺口或 replay 不支持，则对该会话执行 `session/load` 全量恢复）。
4. **旧连接垃圾帧隔离**：`Transport` 内部每个物理连接实例有独立读 goroutine，重连时旧读 goroutine 被取消并关闭其 event 入口，只有当前活跃连接的帧才转发给上层（消除 `DroppedStale` 类竞态）。

## 4. 接口与契约

```go
type ConnState int
const (
    ConnConnecting ConnState = iota
    ConnReady
    ConnReconnecting
    ConnClosed
)
type StatusEvent struct {
    State      ConnState
    Generation uint64
    Attempt    int
    Err        error
}
type Client interface {
    Call(ctx context.Context, method string, params any, result any) error
    Notify(ctx context.Context, method string, params any) error
    Inbound() <-chan Inbound      // 上层（reducer 的 cmd）读取；含 ResponseErr、SessionEvent、ServerRequest
    Status() <-chan StatusEvent
    Close() error
}
```

不变量：(1) `Inbound()` 通道关闭后 `Call` 立即返回错误不再挂起；(2) 单连接下请求-响应 `id` 匹配率 100%，无串响应；
(3) 重连成功 `generation` 严格 +1，且恢复完成前 UI 收到明确的 `reconnecting` 横幅状态；(4) 未读 `Inbound` 达上限时不触发无界内存增长（写端阻塞背压有上限，超限报 lagged）。

## 5. 验证方法

1. 请求关联测试：用一个假 server 故意**乱序返回** 20 个并发 `Call` 的响应，断言每个 `Call` 都拿到自己参数对应的返回结果。
2. 断线重连测试：用内存 socket pair（或本地测试 server 主动 kill 连接）发起慢请求 → 中途断开 server 连接 → 断言挂起 `Call` 在 1 秒内返回断开错误而非超时；自动重连成功（`generation` 变 1）后新的 `Call` 正常完成。
3. 垃圾旧帧测试：模拟旧连接在关闭瞬间延迟投递一帧 `session/update`，断言重连后的新会话状态不受任何影响。
4. 取消测试：`Call` 的 `ctx` 在 50ms 后超时，断言 `Call` 在 100ms 内返回 `context.DeadlineExceeded` 且迟到响应不泄漏到后续请求。

## 6. 测试方案

- **L1 单测**：`TestTransportMatchesOutOfOrderResponses`、`TestTransportCallContextTimeout`。
- **L6 故障注入**：`TestTransportDisconnectFailsPendingAndReconnects`、`TestTransportIgnoresStaleConnectionFrames`。
- **L4 集成**：`TestTUIClientHandshakeToLocalServer`（与本地 test server 完成 token 握手 + `initialize`）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0819-1 | 20 个并发请求响应乱序返回时客户端按 `id` 精确匹配无串包 | `TestTransportMatchesOutOfOrderResponses` | ⬜ |
| AC-0819-2 | 连接断开立即以错误结束所有挂起请求，自动重连成功后 `generation` +1 且新请求可完成 | `TestTransportDisconnectFailsPendingAndReconnects` | ⬜ |
| AC-0819-3 | 请求 `ctx` 超时/取消后调用及时返回且迟到响应被丢弃，不污染后续请求 | `TestTransportCallContextTimeout` | ⬜ |
| AC-0819-4 | 旧连接断开瞬间投递的残留帧不会进入新连接的 `Inbound` | `TestTransportIgnoresStaleConnectionFrames` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader bridge | wonderful（本 issue） |
|---|---|---|
| 脏帧隔离 | `DroppedStale` 按发送失败启发式（`leader_bridge.rs:35`） | 每物理连接独立 reader + 重连替换代际 `generation`，确定性隔离 |
| UI 线程安全 | 桥接通道与 UI 混线 | 严格后台收发 + `Inbound()` 通道给 reducer 消费 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/leader_bridge.rs:35` — `DroppedStale` 旧连接行丢弃枚举。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:120` — 重连基础退避与上限参数。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:896` — 重连 `generation` 递增让观察者不漏跳变。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:63` — 同连接通知先于响应的顺序保证。
- ADR 0008（协议与错误码）。

## 10. 风险与回滚

- 风险：重连时重发 `prompt` 请求导致模型重复执行 → 明确规定 **`session/prompt` 非幂等，客户端绝不自动重发**；重连后只做 `resume` 与 `since_seq`/`load`，让用户看到 turn 当前进度。
- 回滚：传输层是 `tui` 独立接口，可用内存管道 `NetPipe` 测试替身替换。
