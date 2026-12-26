# ADR 0010 — 显式 Agent 内部插入点与多会话作用域隔离

Status: accepted · 2026-12-27
关联: ADR 0007、issues 0806–0810、0817。

## Context

用户要求：UI 和 server 尽可能解耦，**涉及 agent 内部逻辑的部分必须做显式的插入以及架构设计**。本 ADR 记录代码核查发现的现状障碍与对策。

代码核查事实（2026-12-27 逐行核实）：

1. **进程级全局环境变量串扰**：`internal/wfrun/run.go:64` 用 `os.Setenv("WF_SESSION_ID", req.SessionID)` 设置会话 ID；`internal/` 内共有 **7 处** 读取 `os.Getenv("WF_SESSION_ID")`（`internal/wfsession/sqlite.go:57` 决定 session DB 根 id、`internal/wfmemory/plugin.go:147`、`internal/wfrewind/plugin.go:35`、`internal/wfhooks/plugin.go:92` 等）、**10 处** 读取 `os.Getenv("WF_WORKSPACE")`、**46 处** 读取 `os.Getenv("WF_CONFIG")`。若同一 server 进程里同时跑两个 session，互相 `Setenv` 会把 session DB 根 id、memory 作用域、rewind 归属、hook 载荷的 `session_id` 串到别的会话！
2. **进程级审批钩子串扰**：`internal/wfapproval/plugin.go` 用包级变量 `frontendHook` 做前端审批回调；两个会话同时安装 `ApprovalSink` 后只有一个生效（后到者覆盖前者，恢复顺序出错）。
3. **`PluginCtx` 无上下文作用域**：`internal/wfcore/running.go:17` 的 `Instantiate()` 不接收 `context.Context`；`internal/wfcore/ctx.go:29` 的 `PluginCtx` 只有 `id`/`features`/`shared`。
4. **每次 prompt 重建图**：`wfrun.Run` 每次 `NewResolvedGraph` + `Instantiate()`，且 `TurnCtx.Chain` 写死 `"run"`；而 `wfcore.TurnEngine` 的 `Steer`/`FollowUp`/`Interrupt` 按 `ChainID` 路由（`internal/wfcore/capabilities.go:51`–`:56`）。因此 `wf op call` 下这三个 op 与 `context.compact` 目前返回 `WF8103`（`internal/wfcli/opseams.go` 顶部注释明确记载）。

## Decision

1. **RuntimeScope（0806）**：
   - 在 `wfcore` 新增只读 `Scope` 值容器（挂在 `context.Context` 上）与 `ResolvedGraph.InstantiateContext(ctx)`（原 `Instantiate()` 改为 `InstantiateContext(context.Background())` 以保持兼容）。
   - 新增 `ScopeLookup[T any](ctx, fallbackEnv string)`：优先取 Scope 中的 per-session 值，缺失时才读 `os.Getenv`。
   - 把 `WF_SESSION_ID`、`WF_WORKSPACE` 以及 per-session `WF_CONFIG` 路径在插件 `Init` 与 hook 运行期读取处改为走 Scope；进程内 **禁止** 为多会话调用 `os.Setenv`。

2. **持久 `SessionRuntime` 与 `TurnDriver`（0807）**：
   - 在 `wfrun` 拆出 `OpenRuntime(ctx, scope) (*Runtime, error)`：建一次图、绑定 session durable log、创建 `wfask.Service`/`wfplan.Gate`/`Compactor`/`Chain`；`Runtime` 提供 `SubmitPrompt`、`Steer`、`FollowUp`、`Interrupt`、`Compact`、`State`、`Close`。
   - 原 `wfrun.Run` 改为 `OpenRuntime` + 一次 `SubmitPrompt` + `defer Close()` 的薄封装，保证 headless 请求/事件字节级一致。
   - `TurnDriver` 接口（定义在 `internal/wfrun` 或 `internal/engineseam`）是 server 调用引擎的唯一入口；同时把 `ControlCtx` 的 `Turn`/`Compact` seam 在 per-runtime 上下文里接上，使这 3 个原本恒 WF8103 的 op 变为真实现。

3. **会话级审批与远端问答（0808 / 0809）**：
   - `ApprovalSink` 存入 RuntimeScope（不再是包级 `frontendHook`；`SetFrontendHook` 标记兼容保留并指向 Scope 缺省回落）。
   - `wfask.Service` 增加显式 `SetHandler(h Handler)`，server 注入网络 Handler 把问题发给客户端并等待；无远端时保持 headless policy。

4. **边界门禁（0804）**：server 非 seam 适配文件不得 import 引擎内部插件包（如 `internal/wfengine`、`internal/wfplan`），仅允许 import `internal/engineseam` 与 `internal/wfdurable`（持久只读视图）与协议类型。用 `go list` 静态测试机械执行。

## Consequences

- 同进程并发多 session 不会互串 session id、workspace、审批人或 ask 回复；同时 CLI 单会话路径行为完全不变。
- 显式 seam 数量少而固定，未来新增 agent 能力（如新增交互类型）必须先在 seam 定义里加方法并走 issue，而不能在 server 里直接类型断言内部结构体。
