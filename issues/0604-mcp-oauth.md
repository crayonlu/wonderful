# 0604 — mcp.oauth: HTTP MCP 的 OAuth 2.1（RFC 9728/8414/7591 + PKCE）

| 字段 | 值 |
|---|---|
| ID | 0604 |
| 插件 id | `mcp.oauth`（0603 `mcp.client` 的可选依赖） |
| 插件类型 | Provider（能力扩展） |
| 里程碑 | M3 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | 0603（mcp.client）、0005（credentials）、0002（config） |
| blocks | 认证类 MCP server（Linear、Sentry、GitHub、Notion…） |
| labels | `area:mcp`, `type:plugin`, `sota:D8.3`, `sota:D8.4` |

## 1. 背景与目标

`mcp.client` 现在只支持 `bearer_env`（一个静态 token 放进环境变量）与静态/环境变量请求头。pi 已实现完整的
OAuth 2.1 客户端（`refs/pi/packages/mcp/src/oauth/`：`flow.ts`、`discovery.ts`、`provider.ts`、
`auth-provider.ts`、`sign-in.ts`、`loopback.ts`、`client-settings.ts`）。grok-build 的 MCP 认证收敛在 hub
（`mcp-adapter`），本地没有可抄的实现，因此本 issue 的规范以 RFC 与 pi 为准。

目标：让 `wf` 连上“401 + `WWW-Authenticate`”的远程 MCP server，自动完成发现、动态客户端注册、PKCE
授权码流程、令牌存储与刷新，并把 access token 作为 `Authorization: Bearer` 交给 0603 的 HTTP transport。

## 2. 参考实现剖析

- **RFC 9728**（Protected Resource Metadata）：`GET {mcp-url}/.well-known/oauth-protected-resource`
  返回 `authorization_servers[]`。
- **RFC 8414**（Authorization Server Metadata）：`GET {issuer}/.well-known/oauth-authorization-server`
  返回 `authorization_endpoint`、`token_endpoint`、`registration_endpoint`、
  `code_challenge_methods_supported`。
- **RFC 7591**（Dynamic Client Registration）：`POST {registration_endpoint}`，body 含
  `redirect_uris`、`token_endpoint_auth_method: "none"`、`client_name`，返回 `client_id`。
- **RFC 7636**（PKCE）：`S256` code challenge；`code_verifier` 只留在本地。
- **RFC 6749 §6**（refresh_token）：`POST grant_type=refresh_token`；失败即重新走授权码流程。
- pi 的实现要点：`discovery.ts` 做 9728/8414 发现；`loopback.ts` 起回环端口收 `code`；`flow.ts` 编排
  状态机并持久化 client/token（`client-settings.ts`）；`auth-provider.ts` 接成 MCP SDK 的
  `AuthInfoProvider`。

## 3. wonderful 的 SOTA 设计

**新增 `internal/wfoauth` 包**，不依赖 `wfmcp`；0603 只消费一个
`func(ctx) (string, error)`，与现有 `Spec.Auth` 契约一致。

流程：`Source` 先尝试从 `CredentialStore` 读未过期的 access token；不足则
（1）发现 AS metadata（失败回退到 `ServerURL` 的 origin），
（2）有 `registration_endpoint` 则 DCR，否则用配置的 `client_id`，
（3）起 `127.0.0.1` 回环监听器 + PKCE challenge，
（4）`OpenURL` 打开授权页（无浏览器时 `ReadCode` 手动粘贴），
（5）用 code + verifier 换 token，
（6）写回 Store，并把 `Spec.Auth` 指向该 Source。

约束：

- client_id / refresh_token / expiry 全部经 `wfcore.CredentialStore`（0600 + 原子写）；明文不落 config、
  不进日志与 telemetry。
- 回环只监听 `127.0.0.1`，端口自动选择；`state` 随机且必须校验。
- DCR / 授权码交换 / 刷新失败一律 `WF6605`（附 server 名与阶段），不静默降级到无认证。
- `Source` 幂等：并发调用只跑一次流程（singleflight），因为 0603 每次请求都会调用它。

## 4. 接口与契约

```go
package wfoauth

type Config struct {
    ServerURL    string                     // MCP endpoint
    ClientName   string                     // DCR 里的 client_name
    ClientID     string                     // 可选：server 不支持 DCR 时显式给出
    RedirectPort int                        // 0 = 自动
    HTTPClient   *http.Client               // 默认 30s
    OpenURL      func(string) error         // 打开浏览器；为空则只返回 URL
    ReadCode     func(ctx context.Context) (string, error) // 手动粘贴回退
    Store        wfcore.CredentialStore
    Ref          wfcore.CredentialRef       // 例如 oauth/linear
}

// Source 返回 access token 提供器；过期自动刷新，失败返回 WF6605。
func Source(ctx context.Context, c Config) (func(context.Context) (string, error), error)
```

`mcp.client` 侧配置：

```toml
[[mcp.servers]]
name = "linear"
url = "https://mcp.linear.app/mcp"
oauth = { credential = "oauth/linear" }
```

## 5. 验证方法

- 用 `httptest` 伪造 AS：`/.well-known/oauth-authorization-server`、`/register`、`/token`、
  授权页 `/authorize`（测试里直接把 `code` 回调到回环端口，跳过浏览器）。
- 断言：DCR body 的 `redirect_uris` 指向回环地址且 `token_endpoint_auth_method = "none"`；
  `code_verifier` 的 S256 与 `code_challenge` 匹配；刷新请求带 `grant_type=refresh_token`。
- 泄漏检查：遍历 config dump、日志缓冲、telemetry 事件，断言不含 client_secret / refresh_token /
  access token 字面量；Store 文件权限 0600。
- 并发：32 个 goroutine 同时调用 Source，断言 `/token` 只被打一次（singleflight）。

## 6. 测试方案

- `TestOAuthDiscovery`、`TestOAuthDiscoveryFallback`。
- `TestOAuthDynamicRegistration`。
- `TestOAuthAuthorizationCodeFlow`（含 state 校验）。
- `TestOAuthRefresh`、`TestOAuthRefreshFailureReauth`。
- `TestOAuthConcurrentSingleFlight`。
- `TestOAuthSecretsNotLeaked`。
- `TestOAuthManualCodeFallback`。
- `TestMcpServerOAuthConfig`（`Spec.Auth` 接到 0603）。
- `BenchmarkOAuthTokenCacheHit`（缓存命中路径，目标 < 10 µs）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 从 MCP URL 的 RFC 9728 文档（缺失时回退到 origin）发现 AS metadata；缺端点是 `WF6605` | `TestOAuthDiscoveryFallback`、`TestOAuthDiscoveryMissingEndpoints` | ✅ |
| AC-2 | 有 `registration_endpoint` 时自动 DCR 并持久化 `client_id` | `TestOAuthDynamicRegistration` | ✅ |
| AC-3 | PKCE 全流程：回环收到 `code`、state 校验、换到 access token 并写 Store | `TestOAuthAuthorizationCodeFlow` | ✅ |
| AC-4 | access token 过期自动刷新；刷新失败回到授权码流程 | `TestOAuthRefresh`、`TestOAuthRefreshFailureReauth` | ✅ |
| AC-5 | 并发 `Source` 只跑一次流程 | `TestOAuthConcurrentSingleFlight` | ✅ |
| AC-6 | client_id / refresh_token 不进 config、日志、telemetry；Store 0600 | `TestOAuthErrorsDoNotLeakSecrets` | ✅ |
| AC-7 | 无浏览器时 `ReadCode` 手动粘贴路径可用 | `TestOAuthManualCodeFallback` | ✅ |
| AC-8 | `mcp.client` 通过 `Spec.Auth` 接入，一个 `oauth = { ... }` 表即可 | `TestMcpServerOAuthConfig`、`TestMcpServerOAuthRejectsBearerCombination` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | grok-build | pi | wonderful 当前 | 目标 |
|---|---|---|---|---|
| 支持范围 | hub 侧认证 | 完整 OAuth 2.1 | 静态 bearer + 请求头 | OAuth 2.1 + PKCE + DCR |
| 安全 | 服务端收敛 | RFC 完整 + state 校验 | 依赖环境变量 | 同上 + 凭据走 CredentialStore |
| 无头可用 | — | 依赖浏览器 | — | `ReadCode` 手动粘贴回退 |

## 9. 溯源

- `refs/pi/packages/mcp/src/oauth/{flow,discovery,provider,auth-provider,sign-in,loopback,client-settings}.ts`
- RFC 9728 / RFC 8414 / RFC 7591 / RFC 7636 / RFC 6749 §6
- `internal/wfmcp/transport.go`（现有 `Spec.Auth` 契约：`func(ctx) (token, error)`，401 刷新一次）
- `docs/012-library-decisions.md`

## 10. 风险与回滚

- **依赖外部浏览器**：无头环境用 `ReadCode`，并由 `wf mcp auth <server>` 打印完整授权 URL。
- **server 不支持 DCR**：允许 `client_id` 显式配置。
- **回滚**：`mcp.oauth` 未启用时 `mcp.client` 行为与现在完全一致；`bearer_env` 与 `header_env` 路径保留。

## 11. 落地记录（2026-12-25）

实现 `internal/wfoauth`（`config.go`/`discovery.go`/`pkce.go`/`loopback.go`/`store.go`/`source.go`），不依赖 `wfmcp`；`wfmcp.ServerSpec.SpecWithStore` 把它接成 `Spec.Auth`。

- **发现**：先取 `{server}/.well-known/oauth-protected-resource`（RFC 9728），失败再取 origin 版本，仍失败则把 MCP origin 当作 issuer；随后取 `/.well-known/oauth-authorization-server`（RFC 8414）。缺 `authorization_endpoint`/`token_endpoint` → `WF6605`。
- **DCR**：`token_endpoint_auth_method = "none"`、`grant_types = [authorization_code, refresh_token]`、`redirect_uris` 指向回环；`client_id` 立即持久化，第二次运行不重复注册。
- **PKCE**：S256；AS 未声明支持 S256 时拒绝（`WF6605`），不降级到 plain。
- **回环**：只监听 `127.0.0.1`，端口自动选择，`state` 必须匹配。
- **刷新**：`grant_type=refresh_token`；失败即回到授权码流程。
- **并发**：`singleflight`，32 路并发只打一次 `/token`。
- **存储**：token blob（access/refresh/expiry/token_url/client_id）以 JSON 存进 `CredentialStore`，经 `wfcore.CredentialWriter`（`FileStore` 已实现）；只读 store 则仅驻留内存。
- **不泄漏**：错误只带阶段与 HTTP 状态码，不带 token/code（`TestOAuthErrorsDoNotLeakSecrets`）。
- **无头**：`wfmcp.DefaultOAuthHooks()` 用平台浏览器打开授权页；stdin 不是终端时退回 `ReadCode`，两者都不可用时 `WF6605` 提示先 `wf mcp auth`。

与初版设计的差异：未从 401 的 `WWW-Authenticate` 反推 metadata（改为直接从 server URL 发现）；`wf mcp auth` 子命令尚未实现，交互式授权目前依赖 `wf run` 所在终端。

插件形态说明：实现为 `internal/wfoauth` 包，由 `mcp.client` 直接消费，**没有**注册成独立插件。理由：OAuth 只对 HTTP transport 有意义，独立插件会引入一条没有其他消费者的能力边；若将来需要独立授权入口，`wf mcp auth` 只需构造同一个 `wfoauth.Config`（见 `BF-0604-CLI`）。
