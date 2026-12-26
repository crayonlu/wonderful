# 0806 — core.runtime-scope: 多会话并发作用域上下文（消除进程级 env 串扰）

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0806 |
| 插件 id | `core.runtime-scope` |
| 插件类型 (PluginKind) | Core Runtime Scope (explicit seam) |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | — |
| blocks | 0807, 0808, 0809 |
| labels | `type:plugin`, `area:runtime`, `priority:P0` |
| 复用 (reuse) | Go 标准库 `context` 值传递；不引入外部库 |

## 1. 背景与目标

用户选择「常驻 server 持有活跃 session」。在同一个 server 进程里并发跑两个会话时，目前代码依赖进程级全局环境变量：
会话 A 刚 `os.Setenv("WF_SESSION_ID", "A")`，会话 B 立刻覆盖成 `"B"`，A 下一次 hook 回调的 `session_id` 就会变成 B 的，
甚至 session DB 根 id、memory 作用域与 rewind 归属串台。这是 C/S 多会话架构的头号正确性风险，必须用显式作用域（Scope）注入消除。

## 2. 参考实现剖析

- **grok-build**：leader 在单机内集中管理多客户端与 agent 实例（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:7`），
  并向 `session/new` 注入客户端级 `_meta` 参数（如 `clientIdentifier`）区分来源（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/server.rs:660` 注释段）。
- **pi**：`createAgentSession` 每次创建独立实例，配置经参数对象显式传入而非改 `process.env`。
- **claude-code-analysis**：执行内核 `QueryEngine` 支持参数化实例化（`refs/claude-code-analysis/analysis/01-architecture-overview.md:239`）。
- **deepseek-harness**：SDK 协议明确把 `timeZone` 等会话级参数按请求显式携带并规范化，而非依赖进程环境（`refs/deepseek-harness/packages/sdk/protocol/README.md:69`）。

小结：凡属「每个 session 一份」的配置，都必须挂在对象/上下文上；CLI 单会话模式可以继续从环境变量读取作为默认值。

## 3. wonderful 的 SOTA 设计

现状核查（已逐行核实）：
- `internal/wfrun/run.go:64` `os.Setenv("WF_SESSION_ID", req.SessionID)`；
- `internal/wfsession/sqlite.go:57` 从 `os.Getenv("WF_SESSION_ID")` 取 session 根 id；
- `internal/wfmemory/plugin.go:147`、`internal/wfrewind/plugin.go:35` 从 env 取 session id；
- `internal/wfhooks/plugin.go:92`、`:116` 每次工具 hook 运行期都读 `os.Getenv("WF_SESSION_ID")` 与 `cwd()`；
- 10 处在 `Init` 读 `os.Getenv("WF_WORKSPACE")`，全 `internal/` 有 46 处读 `WF_CONFIG`。

设计：
1. **`wfcore.Scope`（不可变值容器）**：挂在 `context.Context` 上，定义明确键 `ScopeSessionID`、`ScopeWorkspace`、`ScopeConfigPath` 等。
2. **`PluginCtx` 携带 Scope**：`ResolvedGraph` 新增 `InstantiateContext(ctx context.Context)`（原 `Instantiate()` 委托给它），
   `PluginCtx` 暴露 `Context() context.Context`；新增 `wfcore.ScopeString(ctx, key, envName)`：Scope 有值优先用，无值回落 `os.Getenv(envName)`。
3. **运行期钩子走 Scope**：`wfhooks` 在 `Init` 时把 `SessionID` 与 `Workspace` 从 Scope/env 解析并缓存到结构体字段，不再每次运行期读进程 env；
   `session.sqlite`、`memory`、`rewind` 在 `Init` 通过 `ScopeString` 读取。
4. **CLI 兼容红线**：`wfrun` 移除多会话场景下的 `os.Setenv("WF_SESSION_ID", ...)` 全局写入，改把 `req.SessionID` 放进 `Scope`；
   直接读 `os.Getenv` 的外部 `sandboxEnv` 测试不受影响（Scope 回落 env）。并发 `Init` 时每个 graph 拿自己的 `ConfigPath`，不用全局改 `WF_CONFIG`。

## 4. 接口与契约

```go
// internal/wfcore/scope.go
type ScopeKey string
const (
    ScopeSessionID  ScopeKey = "session_id"
    ScopeWorkspace  ScopeKey = "workspace"
    ScopeConfigPath ScopeKey = "config_path"
)
func WithScopeValue(ctx context.Context, key ScopeKey, val any) context.Context
func ScopeValue[T any](ctx context.Context, key ScopeKey) (T, bool)
func ScopeString(ctx context.Context, key ScopeKey, envName string) string

// internal/wfcore/running.go / ctx.go 扩展
func (g *ResolvedGraph) InstantiateContext(ctx context.Context) (*Running, error)
func (c *PluginCtx) Context() context.Context
```

不变量：(1) 同进程并发 `InstantiateContext` 32 个不同 SessionID/Workspace 的 graph，各自读到的值等于自己的输入；
(2) `context.Background()` 完全回落到原有环境变量行为；(3) `internal/wfrun` 不再调用 `os.Setenv`。

## 5. 验证方法

1. 并发压测：32 个 goroutine 并发实例化含 `session.sqlite`、`tool.fs`、`hooks.claude-compat` 的图，各自 SessionID 落在自己的 DB 根 id 与 hook payload 中，`-race` 零竞争。
2. CLI 回归：跑现有 `tests/wfrun`（resume、replay bytes、hooks、memory、rewind）确认不设 Scope 时字节级不变。
3. 静态源码扫描：断言 `internal/wfrun` 非测试文件不含 `os.Setenv(`。

## 6. 测试方案

- **L1 单测**：`TestScopeOverridesEnvPerContext`、`TestScopeFallsBackToEnvWhenUnset`、`TestNoGlobalSessionSetenvInRun`。
- **L3 并发集成**：`TestConcurrentGraphsIsolateSessionIDAndWorkspace`（32 并发 graph + `-race`）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0806-1 | `PluginCtx` 暴露 Context，`InstantiateContext` 传递 Scope，`Instantiate()` 兼容原签名 | `TestScopeOverridesEnvPerContext` | ⬜ |
| AC-0806-2 | 32 个并发 graph 的 session DB 根 id、工具工作区与 hook 载荷 SessionID 100% 隔离且 `-race` 无竞争 | `TestConcurrentGraphsIsolateSessionIDAndWorkspace` | ⬜ |
| AC-0806-3 | 未传 Scope 时回落原有环境变量，现有 headless 测试 100% 通过 | `TestScopeFallsBackToEnvWhenUnset` | ⬜ |
| AC-0806-4 | `internal/wfrun` 非测试代码不再调用 `os.Setenv` | `TestNoGlobalSessionSetenvInRun` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 现状（wonderful 当前 headless） | wonderful（本 issue） |
|---|---|---|
| 会话标识隔离 | 进程 env（并发即串台） | context Scope 优先注入，物理隔离 |
| 工具工作区 | 进程 env `WF_WORKSPACE` | Scope `Workspace` 按 graph 隔离 |
| CLI 兼容 | — | 缺省回落 env，既有测试零改动通过 |

## 9. 溯源

- 本仓库代码：`internal/wfrun/run.go:64`、`internal/wfsession/sqlite.go:57`、`internal/wfmemory/plugin.go:147`、`internal/wfhooks/plugin.go:92`。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:7` — leader 集中管理多客户端与 agent 实例。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:69` — 会话参数按请求显式携带而非读进程环境。
- ADR 0010（`docs/adr/0010-explicit-engine-seams-and-session-scope.md`）。

## 10. 风险与回滚

- 风险：遗漏某处运行期读 env 的插件 → 静态扫描脚本列出所有 `os.Getenv("WF_SESSION_ID")`/`WF_WORKSPACE` 并逐一改走 Scope。
- 回滚：`Instantiate()` 仍以 `context.Background()` 调用，行为与现状一致。
