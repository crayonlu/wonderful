# 0603 — mcp.client: MCP 客户端（stdio + http）

| 字段 | 值 |
|---|---|
| ID | 0603 |
| 插件 id | `mcp.client` |
| 插件类型 (PluginKind) | McpClient |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | #0301 |
| blocks | — |
| labels | `area:interop`, `type:plugin`, `sota:D8.3` |

## 1. 背景与目标

MCP 是 wonderful 唯一的「外部工具」网络 seam：第三方 server 以 stdio 子进程或 Streamable HTTP 提供工具。若不做命名空间治理，两个 server 的 `search` 会在工具池里互相覆盖；若不做输出整形，OpenAPI 派生的 server 能把 15–60 KB 描述塞进 system prompt（`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:136`）；若断线不退避会重连风暴；若标识符编码不可逆会造成 pin 无法回指。

本 issue 交付 `mcp.client`：stdio + http 传输；握手与能力协商；工具注入加命名空间避免冲突；断线指数退避重连；24 KB head/tail 输出 shaping；每 server 并发限制；可逆 identifier 编码。对应 D8.3（`docs/006-sota-scorecard.md:107`）。MCP server 本身是外部进程，不违反「插件全部内置」——内置的是客户端插件（`docs/003-plugin-abi.md:102`）。

## 2. 参考实现剖析

- **claude-code-analysis**：工具名统一为 `mcp__${serverName}__${toolName}`（`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:25`）；传输按类型选择 sse / ws / http / 默认 stdio（`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:63`、`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:67`），四种协议对照见 `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:87`。工具描述设 `MAX_MCP_DESCRIPTION_LENGTH = 2048` 防止上下文爆炸（`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:138`）。连接并发用 `pMap(..., { concurrency: batchSize })` 控制（`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:160`）。认证缓存避免「认证雪崩」（`refs/claude-code-analysis/analysis/04d-mcp-implementation.md:164`）。
- **grok-build**：客户端把跨 provider 的函数名上限固定为 64 字符、目录键上限 256 字符（`refs/grok-build/crates/codegen/xai-grok-mcp/src/tool_name.rs:9`、`refs/grok-build/crates/codegen/xai-grok-mcp/src/tool_name.rs:12`），`server__tool` 用重叠感知的分隔符解析以避免歧义（`refs/grok-build/crates/codegen/xai-grok-mcp/src/tool_name.rs:51`）。HTTP 客户端包装 rmcp 的零退避重连循环，改成指数退避（`refs/grok-build/crates/codegen/xai-grok-mcp/src/mcp_http_client.rs:1`）；凭据路径修复到 `0600`（`refs/grok-build/crates/codegen/xai-grok-mcp/src/credentials.rs:17`）。可借鉴其命名硬约束与退避 wrapper。
- **pi**：`mcp__<server>__<tool>` 经 sanitize 且超长时加 sha256 后缀（`refs/pi/packages/mcp/src/naming.ts:13`），`a-b` 与 `a_b` 冲突时按 hash 区分（`refs/pi/packages/mcp/src/naming.ts:15`）；namespace 为 `mcp__<server>`，要求配置不能同时含仅 `-`/`_` 之差的两个 server（`refs/pi/packages/mcp/src/naming.ts:30`）。stdio 用 NDJSON 分帧且有字节上限（`refs/pi/packages/mcp/src/transports/lines.ts:16`、`refs/pi/packages/mcp/src/transports/lines.ts:55`）；Streamable HTTP 重连默认 1s 起、30s 封顶、5 次上限（`refs/pi/packages/mcp/src/transports/streamable-http.ts:28`）。
- **deepseek-harness**：MCP 是外部能力 seam 而非热路径插件（`refs/deepseek-harness/packages/sandbox/README.md:12` 的「same-world only、容器/microVM 替换整体能力」划分可类比）；其开发者预览式可替换性正是我们要避免的。

小结：Claude 给出命名空间与描述截断，grok 给出名字长度/退避的硬约束，pi 给出冲突消解与具体退避常数。我们合并成「命名空间 + 可逆编码 + 整形 + 退避」四件套，并让每一步可测。

## 3. wonderful 的 SOTA 设计

`McpClient` 是内核 interface；内置 `mcp-stdio` 与 `mcp-http` 两个实现，共享注入器与命名器。

1. **传输与握手**：stdio 启动子进程并以 NDJSON 分帧（有 maxMessageBytes，超过即 `WF6603`）；http 用 Streamable HTTP。连接后发 `initialize`，协商 protocolVersion / capabilities / serverInfo；`tools/list` 前必须握手完成，否则 `WF6601`。
2. **工具注入与命名空间**：工具名编码为 `mcp__<server>__<tool>`，只保留 `[A-Za-z0-9_]`，超 64 字符用 sha256 前 8 位后缀（照 pi `naming.ts:23`）；冲突不可解码时追加 hash 而非覆盖。server 名仅 `-`/`_` 之差时启动报错（`WF6602`），避免 pi 指出的 namespace 冲突（`naming.ts:15`）。
3. **标识符编码**：pin 使用 `mcp_<encoded>`，编码规则可逆（非字母数字按 UTF-8 字节写 `-hh`，空名 `-00`），哈希形态不可解码但可比对；与本机 pi-go 的 toolhome 标识符方法论一致（`~/Code/pi-go/docs/16-sota-acceptance.md:70`，本地先验）。
4. **断线重连**：指数退避 1s→30s、最多 5 次（参数照 pi `streamable-http.ts:28`），加 jitter；仅在 `Ready` 态且传输关闭时触发，之后重新 `initialize`；认证失败走 token 刷新一次，避免雪崩。
5. **24 KB shaping**：工具结果在注入模型前做 head/tail 24 KB 截断 + spill，附 `recall` token（与 D3.3 / #0308 一致）；描述长度 2048 封顶（照 cca `04d:138`），从源头减少上下文占用。
6. **每 server 并发**：默认 3（本地 stdio）/ 20（远端 http），可配置；单次工具调用按 server 限流，避免一个 server 拖垮全局。
7. **错误码**：`WF6600` 配置非法、`WF6601` 握手/能力协商失败、`WF6602` 命名空间冲突、`WF6603` 分帧超限、`WF6604` 重连耗尽。

相对参考更强/更严：cca 只给了 2048 描述截断、grok 只给了退避 wrapper；我们把 shaping、命名、退避、并发都做成 conformance 契约，并把输出 shaping 与整条 #0308 管线合并，避免 MCP 成为绕过脱敏/整形的后门（#0504 的 choke point 覆盖 MCP 工具结果）。

## 4. 接口与契约

```go
// wf-core/mcp (sketch)
type ServerRef struct {
	Name      string
	Transport TransportKind
}

type TransportKind struct {
	Kind    TransportKindName // Stdio | Http
	Command string            // set when Kind == Stdio
	Args    []string          // set when Kind == Stdio
	URL     string            // set when Kind == Http
}

type Handshake struct {
	ProtocolVersion string
	Capabilities    Capabilities
}

type McpClient interface {
	Plugin
	Connect(ctx context.Context, s *ServerRef) (*Handshake, error)
	ListTools(ctx context.Context) ([]ToolSchema, error) // namespaced + shaped
	Call(ctx context.Context, id *ToolID, args json.RawMessage) (*ExecResult, error)
	Namespace(server string) (string, error)
}
```

```toml
[plugins]
enable = ["mcp.client", "redact.default"]

[[mcp.servers]]
name = "filesystem"
command = "npx"
args = ["-y", "@modelcontextprotocol/server-filesystem", "/workspace"]

[[mcp.servers]]
name = "remote-docs"
url = "https://mcp.example.com/mcp"

[mcp]
reconnect_initial_ms = 1000
reconnect_max_ms = 30000
reconnect_max_retries = 5
stdio_concurrency = 3
http_concurrency = 20
output_shaping_bytes = 24576       # 24 KB head/tail + recall
description_max_chars = 2048
```

不变量：
1. 工具名满足 `^mcp__[A-Za-z0-9_]+__[A-Za-z0-9_]+$`；同名 server+tool 必得同名，不同对必得不同名（`refs/grok-build/crates/codegen/xai-grok-mcp/src/tool_name.rs:9` 的 64 字符约束）。
2. `list_tools()` 前必须 `connect()` 完成握手（`WF6601`）。
3. 重连只在 `Ready` + transport closed 时发，退避上限 30s、5 次后 `WF6604`（`refs/pi/packages/mcp/src/transports/streamable-http.ts:28`）。
4. MCP 工具结果与错误串必须走 #0504 的 `RedactingExecutor`，spill 文本已脱敏；24 KB shaping 在脱敏后执行。
5. 每个 server 独立并发计数；不同 server 互不阻塞。

## 5. 验证方法

证明：（1）命名可逆/冲突不覆盖；（2）握手未完成不发工具调用；（3）断线按退避重连且上限生效；（4）超长输出经 24 KB shaping 并可 recall；（5）每 server 并发上限生效、跨 server 并行。用 L2 命名 conformance + 假 server 集成（L3）驱动 stdio 与 http 两套实现，L4 真二进制接一个本地假 MCP server，L6 注入 kill server、截断 NDJSON、返回 15–60 KB 描述、401，L7 随机 server/tool 名验证无碰撞。

## 6. 测试方案

- **L1 单测**：`TestMcpName64CharHashSuffix`、`TestIdentifierEncodeDecodeRoundtrip`、`TestNamespaceCollisionRejected`、`TestDescriptionCap`。
- **L2 一致性**（`McpClient` conformance）：`TestConformanceStdioHttpSameToolSchema`、`TestConformanceHandshakeBeforeList`、`TestProptestNoToolNameCollision`。
- **L3 注册表集成**：`TestScripted24kbSpillAndRecall`（脱敏 + 24 KB shaping + spill）、`TestScriptedPerServerConcurrency`。
- **L4 真进程 e2e**：`TestE2EStdioServerToolCall`、`TestE2EHttpServerToolCall`。
- **L5 确定性**：工具目录按名字排序；`wf plugins graph --json` 不因 MCP 结果变化。
- **L6 故障注入**：`TestServerKillBackoffWF6604`、`TestTruncatedNDJSONWF6603`、`TestAuth401RefreshOnce`。
- **L7 property**：`TestProptestNoToolNameCollision`、`TestProptestIdentifierRoundtrip`。
- **L8 benchmark**：`BenchmarkToolInjection`（100 个工具 68.6 µs，目标 < 20 ms）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 同名 server+tool 稳定同名、不同名不碰撞；超过 64 字符用 hash 后缀；仅 `-`/`_` 之差的 server 名报 `WF6602`；pin 标识符可逆 | `TestMcpName64CharHashSuffix`、`TestProptestNoToolNameCollision`、`TestNamespaceCollisionRejected`、`TestIdentifierEncodeDecodeRoundtrip`、`TestProptestIdentifierRoundtrip` | ✅ |
| AC-02 | 握手失败时 `tools/list` 不被发送且报 `WF6601`；stdio 与 http 对同一 server 产出等价 schema；两者都能真实调用工具 | `TestConformanceHandshakeBeforeList`、`TestConformanceStdioHttpSameToolSchema`、`TestE2EStdioServerToolCall`、`TestE2EHttpServerToolCall` | ✅ |
| AC-03 | server 被 kill 后按退避重连并重新握手，预算耗尽报 `WF6604`；NDJSON 超限报 `WF6603` 且不重试；401 只刷新一次 token | `TestServerKillBackoffWF6604`、`TestTruncatedNDJSONWF6603`、`TestAuth401RefreshOnce` | ✅ |
| AC-04 | 输出 >24 KB 走 head/tail spill + `recall`；描述 ≤2048 字符；MCP 结果先脱敏再整形，spill 不含明文；每 server 并发上限生效 | `TestScripted24kbSpillAndRecall`、`TestDescriptionCap`、`TestScriptedPerServerConcurrency` | ✅ |
| AC-05 | 注入 100 个工具 < 20 ms | `BenchmarkToolInjection`（68.6 µs） | ✅ |

## 8. 为什么这是 SOTA

| 轴 | claude-code-analysis | grok-build | pi | wonderful（本 issue） |
|---|---|---|---|---|
| 命名空间 | `mcp__server__tool`（`04d:25`） | 64/256 字符硬限制（`tool_name.rs:9`） | 冲突 hash 后缀（`naming.ts:13`） | 三者合并 + 可逆 pin 编码 |
| 重连 | 认证缓存（`04d` §7） | 指数退避 wrapper（`mcp_http_client.rs:1`） | 1s/30s/5 次（`streamable-http.ts:28`） | 明确上限 + conformance |
| 上下文 | 描述 2048 截断（`04d:138`） | — | NDJSON 字节上限（`lines.ts:55`） | 描述截断 + 24 KB shaping + 脱敏 |

对应 `docs/006-sota-scorecard.md:107` 的 D8.3：目标「parity + reconnect + tool injection」由 AC-01/02/03/04 机械验证。与 #0504/#0308 联动后，MCP 不是绕过上下文与脱敏契约的旁路。

## 9. 溯源

- `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:25` — `mcp__${serverName}__${toolName}` 命名。
- `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:63` — http / streamable-http 传输选择。
- `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:67` — 默认 stdio 传输。
- `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:136` — OpenAPI server 倾倒 15–60 KB 描述。
- `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:138` — 描述上限 2048 字符。
- `refs/claude-code-analysis/analysis/04d-mcp-implementation.md:160` — 每批连接并发控制。
- `refs/grok-build/crates/codegen/xai-grok-mcp/src/tool_name.rs:9` — provider 函数名上限 64。
- `refs/grok-build/crates/codegen/xai-grok-mcp/src/tool_name.rs:12` — 目录键上限 256。
- `refs/grok-build/crates/codegen/xai-grok-mcp/src/mcp_http_client.rs:1` — SSE 重连指数退避 wrapper。
- `refs/pi/packages/mcp/src/naming.ts:13` — sanitize + sha256 后缀命名。
- `refs/pi/packages/mcp/src/naming.ts:15` — `a-b`/`a_b` 冲突场景。
- `refs/pi/packages/mcp/src/transports/lines.ts:16` — NDJSON 分帧与 bounded 读取。
- `refs/pi/packages/mcp/src/transports/streamable-http.ts:28` — 重连延迟与重试上限。
- `~/Code/pi-go/docs/16-sota-acceptance.md:70` — 本地先验：AC-C7 可逆标识符编码方法论。
- `docs/006-sota-scorecard.md:107` — D8.3 目标与基线。
- [unverified] Claude Code 是否在 `tools/list` 前强制 `initialize` 握手：分析文档给出 `client.connect(transport)` 调用（`04d:76`），但未逐条证明所有调用路径；本文把它设为我们的契约，不归于参考。

## 10. 风险与回滚

- **server 名冲突**：仅 `-`/`_` 差异导致 namespace 合并；缓解：启动报 `WF6602` 而非静默覆盖（照 pi `naming.ts:15` 的问题）。
- **hash 后缀不可读**：超长名字被 hash 化后用户难辨认；缓解：保留前缀 + 8 位 hash，并在 `wf plugins graph --json` 中显示原 server/tool。
- **重连风暴**：多 server 同时掉线；缓解：jitter + 每 server 独立退避状态 + 全局并发上限。
- **回滚**：配置移除 `[[mcp.servers]]` 即禁用所有注入工具；`mcp.client` 插件禁用时工具注册表不再看到 MCP 工具，session 仍可重放（工具列表来自 config）。遗留项：WebSocket / SSE 传输不在本 issue 范围（只做 stdio + http，与 D8.3 目标一致）。

## 11. 实现差异与遗留

1. **只做两套传输**：stdio（NDJSON）与 Streamable HTTP（POST + SSE `data:` 帧）。WebSocket / 旧 SSE 传输不在本 issue 范围，与 issue 的 scope 一致。
2. **工具 id 与原始名分开存**：`McpToolID` 是 `mcp_<转义后的 model-facing 名>`（可逆，用于 pin）；从 id 反解原始工具名的做法不可靠——sanitize 后仍可能出现 `__`，所以 `Server` 在 `tools/list` 后保存 `id -> McpTool` 映射，`tools/call` 用映射里的 `OriginalName`。这比"解析字符串"更严格。
3. **一个坏 server 不终止 run**：连接/握手/列表失败时发 `McpServerFailed` 并跳过该 server，其余工具照常注入。理由：MCP 是外部能力 seam，启动期网络抖动不应让一次 headless run 失败；原因仍然可观察。
4. **描述截断不带省略号**：`desc[:description_max_chars]`，长度可精确断言；省略号会多出 3 字节并让"≤ N"变成"N+3"。
5. **`IsReadOnly` 恒为 false**：MCP 工具的 `readOnlyHint` 注解尚未解析，因此按"可能有副作用"处理（保守）。登记 `BF-0603-READONLY`。
6. **没有 `wf mcp list`**：原始 server/tool 名与协议版本目前只在 `McpServerReady` 事件里。登记 `BF-0603-INSPECT`。
7. **插件 opt-in**：`mcp.client` 不在 `headless` preset 里——它会 spawn 进程并访问网络，默认开启不符合最小惊讶原则。显式 `enable = ["mcp.client"]`。
8. **不可重连的错误**：`WF6601`（协商失败）、`WF6603`（分帧超限）、刷新后仍 401、以及 ctx 取消，都直接返回而不走退避，避免"重试风暴掩盖确定性错误"。
9. **握手不可绕过**：`ensure()` 在任何 RPC 之前完成 `initialize`；AC-02 因此用"握手失败时 `tools/list` 计数为 0"来证明，而不是用运行期状态。

## 12. Dogfooding 修正（真实图初始化顺序）

`mcp.client` 的 `Meta` 漏了 `Requires: ["tool.registry"]`，在 `wf run` 里可能先于注册表初始化并以 `WF6600 mcp_registry_missing` 让整次运行失败；包级单测没有覆盖插件初始化顺序。已补依赖边，并新增 `TestMcpPluginInitializesAfterRegistry`（真实 headless 图 + testdata server，断言 `mcp__fake__echo` 被注入）。修好后真实模型可调用 MCP 工具。

## 11. 对比补强（2026-12-25）：注解、请求头、进度

- **readOnlyHint**：`tools/list` 的 `annotations.readOnlyHint`（且未标 `destructiveHint`）现在映射到 `wfcore.McpTool.ReadOnly`；`mcpTool.IsReadOnly` 返回它，`ParallelSafety` 对未注解的远程工具改为 `ParallelUnsafe`（此前所有 MCP 调用都自称 `ParallelSafe`，两个写操作可能并发跑在同一 server 上）。测试 `TestReadOnlyHintClassification` 用真实 HTTP server 覆盖四种组合。
- **请求头**：`Spec.Headers`（静态非密）+ `Spec.HeaderEnv`（按请求读环境变量，轮换 token 不必改配置）；缺变量是 `WF6600` 并指出变量名。
- **OAuth 2.1**：作为独立 issue `0604` 跟踪（发现/DCR/PKCE/刷新），当前只有静态 bearer 与请求头。
