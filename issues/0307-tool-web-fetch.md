# 0307 — tool.web_fetch: web fetch

| 字段 | 值 |
|---|---|
| ID | 0307 |
| 插件 id | `tool.web` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P2 |
| 状态 | in-progress |
| depends-on | #0301, #0502 |
| blocks | — |
| labels | `area:tools`, `type:plugin`, `D6` |

## 1. 背景与目标

`web_fetch` 让模型访问外部文档，但这是 harness 里最直接的**数据外带与 SSRF 面**：一个 `http://169.254.169.254/latest/meta-data/…` 或重定向到 `127.0.0.1:6379` 的 URL 可以读云元数据或打内网 Redis；一个 HTML 页面可带几十 MB 脚本把上下文冲爆；重复抓同一 URL 浪费 round-trip；`http://` 明文与无限重定向是经典挂死点。参考里：grok 做了完整 SSRF 防护 + 缓存 + 3% 上下文上限 + 产物落盘；pi 包**没有**内置 web 工具；dsh 的 HTTP provider 明确**不限制目标地址**（可打 loopback/私网/云元数据）——这是反面。本 issue 定义 `tool.web` 插件的 `web_fetch`：HTML→markdown 去噪、SSRF 默认阻断、大小/重定向/超时上限、缓存。目标维度：D6。

`web_search` 拆到 #0309，做成通用、配置驱动的 provider，不在本 issue 耦合。

## 2. 参考实现剖析

- **pi**：`pi` 的 `coding-agent` 核心工具清单里没有 `web_fetch`（`refs/pi/packages/coding-agent/src/core/tools/index.ts:95` 的 `ToolName` 只含 read/bash/edit/write/grep/find/ls 等），即 pi 把 web 留给 provider-side 工具或扩展，自身不提供可审计的 fetch 实现。
- **grok-build**：`web_fetch` 的设计最完整：`config.rs` 固定安全常量 `MAX_URL_LENGTH = 2000`、`MAX_REDIRECTS = 10`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:10`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:11`），可配 `cache_ttl_secs` 默认 15 分钟（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:51`）、`max_content_length` 默认 10MB（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:63`）、`max_markdown_length` 默认 100,000（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:67`）、`allowed_domains` 默认白名单、`proxy_endpoint`、`allow_local` 默认 `false`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:34`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:43`）。SSRF 策略：默认阻断非公网地址（loopback/RFC1918/link-local/CGNAT/TEST-NET/multicast 等），`allow_local` 仅放行**显式** loopback 主机（`localhost`、`127.0.0.0/8`、`::1`），公网域名解析到 loopback 仍阻断（堵 DNS rebinding）（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:3`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:112`）；`check_ssrf` 解析 DNS 并验证所有解析地址（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:125`）；`is_non_public_ip` 覆盖 IPv4/IPv6 特殊段（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:43`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:50`）。上下文上限按上下文窗口 3% 计算（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:9`），超出后截断并给恢复提示（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:10`）；产物落盘有总字节预算 1GB（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/artifact.rs:10`）。`web_fetch` 用 `htmd` 做 HTML→markdown 并剥 `<script>/<style>`，优先 `Accept: text/markdown`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/mod.rs:4`）。缺口：`web_fetch` 默认是 `Disabled`，需显式启用（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/mod.rs:32` 附近）。
- **claude-code-analysis**：`WebFetchTool` 有 `url`+`prompt`，自带 15 分钟 URL 缓存、`http→https` 升级、`MAX_HTTP_CONTENT_LENGTH = 10MB`、`MAX_REDIRECTS = 10`、`FETCH_TIMEOUT_MS = 60s`、`MAX_MARKDOWN_LENGTH = 100,000`（`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:112`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:116`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:125`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:128`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:268`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:277`），跨 host 重定向会告知模型并可二次请求（`refs/claude-code-analysis/src/tools/WebFetchTool/prompt.ts:19` 附近）。但其“私有 URL 会失败”是提示而非明确地址阻断（`refs/claude-code-analysis/src/tools/WebFetchTool/WebFetchTool.ts:188` 附近为 UI 文案），未见像 grok 的逐 IP 段阻断。
- **deepseek-harness**：web 是一个 seam（`ctx.web`），`web_fetch` 的 HTTP provider **明确不限制目标地址**——“`web_fetch` reaches loopback, private-network, and cloud metadata hosts like any other host”（`refs/deepseek-harness/docs/subsystems/web.md:142`），要隔离必须靠网络 sandbox 或 `tools/pre-execute` 策略。这是明确的反例：把 SSRF 防护推给部署方。

小结：grok 的 SSRF 策略（双门 + 显式 loopback + DNS 解析校验）、3% 上下文上限、缓存与产物预算是完整的“教科书实现”；cca 的缓存/重定向/host 告知可借鉴；dsh 明确不做地址限制是必须避免的坑；pi 没有内置实现。wonderful 取 grok 的 SSRF 模型 + cca 的跨 host 重定向告知，要求**默认 fail-closed 阻断私网**并把逐 IP 检查与缓存上限做成 AC。搜索不在此 issue，见 #0309。

## 3. wonderful 的 SOTA 设计

- 插件 `tool.web`（PluginKind=Tool，`tool.web.fetch`）。`web_fetch` 入参 `url`（绝对 http(s)，长度 ≤2000，可选 `max_chars`/`format`）。出参：`{final_url, status, content_type, markdown, truncated, bytes, from_cache, redirect_notice?}`。流程：URL 校验 → SSRF 检查（解析 DNS 全部地址）→ 请求（`Accept: text/markdown, text/html;q=0.9`，`http` 自动升级 `https`）→ 若 `text/html` 转 markdown 并剥 `<script>/<style>/<noscript>` 与 HTML 注释（保留链接为 `text (url)`）→ `max_markdown_length`（默认 100,000）截断 → 超过上下文 3% 时走 #0308 shaping 并附恢复路径。
- **SSRF（默认 fail-closed）**：`ssrf_policy = "block_non_public"`（默认）——`loopback / RFC1918 / link-local / CGNAT / TEST-NET / 0.0.0.0/8 / 240.0.0.0/4 / multicast / IPv6 ULA/link-local` 全阻断；每次请求前对 DNS 解析出的**所有**地址做校验（防 DNS rebinding）；重定向每一跳都重新校验（不给“公网→内网”留后门）。`allow_local=true` 仅放行显式 loopback 字面量主机（`localhost`/`127.0.0.0/8`/`::1`），公网主机名解析到 loopback 仍阻断。`allowed_domains` 可选白名单（命中则先拦截非白名单）；`proxy_endpoint` 可选出口代理。这是对 dsh 反例的直接修正：**不把 SSRF 推给部署方**。
- **重定向**：最多 10 跳；跨 host 重定向不自动跟随，而是返回 `redirect_notice{to}` 与提示模型重新发起（对齐 cca 的“跨 host 重定向告知”），同 host 重定向自动跟随上限内。
- **大小/超时**：`max_content_length = 10MB`（超过直接报 `WF3803 ResponseTooLarge`，不读取全部）、`timeout_ms = 60_000`、`max_markdown_length = 100_000`、`context_pct = 0.03`；`cache_ttl_secs = 900`、`max_cache_entries = 128`（LRU + TTL）；只缓存 2xx 的完整 fetch。
- 错误码：`WF3801 InvalidUrl`、`WF3802 BlockedAddress{ip, reason}`、`WF3803 ResponseTooLarge`、`WF3804 TooManyRedirects`、`WF3805 FetchTimeout`、`WF3806 UnsupportedScheme`、`WF3810 FetchFailed`、`WF3811 UnsupportedContentType`。
- **外部库**：HTML→markdown 用 `github.com/JohannesKaufmann/html-to-markdown/v2`（复用，不造轮子）；缓存用 `hashicorp/golang-lru/v2/expirable`；SSRF 用 stdlib `net`/`netip`。`web_search` 不在本 issue。
- **更强点**：dsh 不限制目标地址；grok 默认 `Disabled` 需手动开、allow_local 语义与白名单耦合；cca 以提示代替阻断。wonderful 默认启用但 fail-closed（阻断私网）+ 逐跳 DNS 校验 + 跨 host 不自动跟随 + 缓存与大小上限，全部是 AC。

## 4. 接口与契约

```go
// wfweb (sketch)
type FetchReq struct {
	URL     string
	MaxChars *int
}

type FetchOut struct {
	FinalURL       string
	Status         uint16
	ContentType    string
	Markdown       string
	Truncated      bool
	Bytes          int
	FromCache      bool
	RedirectNotice *string
}

type Fetcher interface {
	Fetch(ctx context.Context, req FetchReq) (FetchOut, error)
}
```

```toml
[plugins.options.tool.web]
ssrf_policy = "block_non_public"   # block_non_public | allow_local_only
allow_local = false
allowed_domains = []               # empty = no allowlist restriction
max_url_length = 2000
max_redirects = 10
timeout_ms = 60000
max_content_length = 10485760      # 10 MB
max_markdown_length = 100000
context_pct = 0.03
cache_ttl_secs = 900
max_cache_entries = 128
```

不变量：SSRF 检查发生在任何网络 I/O 之前且在每一跳重定向后重做；`web_fetch` 返回内容 ≤ `max_markdown_length` 且大输出经 #0308 shaping；enabled 时请求 #0502 网络 capability，被沙箱拒绝返回 `WF6xxx`。

## 5. 验证方法

L1 URL/地址分类（IPv4/IPv6 各特殊段）；L2 conformance 断言 `block_non_public` 下 loopback/RFC1918/CGNAT/link-local 全部 `WF3802`，`allow_local` 只放行显式 loopback；L3 fake provider + 本地 HTTP 悬挂服务器注入 302 到内网、DNS rebinding、超大响应、超时；L4 真实二进制抓本地 fixture；L6 故障注入重定向循环、内容长度超限、连接中断；L7 随机 URL 分类 proptest；L8 缓存命中率。

## 6. 测试方案

- L1：`TestFetchURLTooLong`、`TestFetchUnsupportedScheme`、`TestBlockReasonSpecialRanges`。
- L2：`TestFetchBlocksPrivateByDefault`、`TestValidateHostLoopbackPolicy`。
- L3：`TestFetchCrossHostRedirectIsNotFollowed`、`TestFetchResponseTooLarge`、`TestFetchTimeout`。
- L4：`TestFetchHTMLToMarkdown`（`httptest` fixture；真实二进制 e2e 待 0901）。
- L6：`TestFetchRedirectLoop`、`TestFetchSameHostRedirectFollowed`。
- L7：`TestBlockReasonSpecialRanges` 表驱动覆盖；随机 proptest 待补。
- L8：`TestFetchCacheHit`、`TestFetchCacheTTL`、`TestFetchCacheLRUBound`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-307-01 | 默认 `block_non_public`：loopback/RFC1918/link-local/CGNAT/TEST-NET 全部 `WF3802` | `TestBlockReasonSpecialRanges`、`TestFetchBlocksPrivateByDefault` | ✅ |
| AC-307-02 | `allow_local=true` 只放行显式 loopback，RFC1918 仍阻断 | `TestValidateHostLoopbackPolicy` | ✅ |
| AC-307-03 | 重定向每一跳重做 SSRF 校验，跨 host 不自动跟随而是返回 `redirect_notice` | `TestFetchCrossHostRedirectIsNotFollowed`、`TestFetchSameHostRedirectFollowed` | ✅ |
| AC-307-04 | 响应 > `max_content_length` 报 `WF3803`，超时 `WF3805`，重定向 > 10 跳 `WF3804` | `TestFetchResponseTooLarge`、`TestFetchTimeout`、`TestFetchRedirectLoop` | ✅ |
| AC-307-05 | HTML 转 markdown 剥脚本/样式并保留链接文本 | `TestFetchHTMLToMarkdown` | ✅ |
| AC-307-06 | 缓存命中 `from_cache=true` 且遵守 TTL/LRU 上限 | `TestFetchCacheHit`、`TestFetchCacheTTL`、`TestFetchCacheLRUBound` | ✅ |
| AC-307-07 | 大输出经 #0308 shaping/落盘 | `test_web_truncated_markdown_shaped_and_spilled`（0308 依赖） | ⬜ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D6 安全（SSRF/私网） | dsh HTTP provider 明确不限制目标地址（`refs/deepseek-harness/docs/subsystems/web.md:142`）；cca 以提示代替地址阻断（`refs/claude-code-analysis/src/tools/WebFetchTool/WebFetchTool.ts:188`）；grok 有完整 SSRF 但默认 Disabled（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:112`） | 默认启用 + fail-closed + 每跳 DNS 校验 + 跨 host 不自动跟随 |
| D6 上下文/缓存 | grok 3% 上下文上限 + 15 分钟缓存（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:9`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:51`）；cca 10MB/10 跳/60s（`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:112`） | 上限、缓存、重定向全部 AC |

## 9. 溯源

- `refs/pi/packages/coding-agent/src/core/tools/index.ts:95` — pi 核心 ToolName 无 web 工具。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:10`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:11`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:34`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:43`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:52`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:64`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/config.rs:68` — 安全常量、白名单、allow_local、缓存/大小上限。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:3`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:43`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:50`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:112`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/ssrf.rs:125` — SSRF 策略、IP 段、DNS 校验。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:9`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:10` — 3% 上下文上限与恢复提示。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/artifact.rs:10` — 产物 1GB 预算。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/mod.rs:4` — htmd 转换与 Accept 优选。
- `refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:112`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:116`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:125`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:128`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:268`、`refs/claude-code-analysis/src/tools/WebFetchTool/utils.ts:277` — 10MB、重定向 10、超时 60s、markdown 100k。
- `refs/claude-code-analysis/src/tools/WebFetchTool/prompt.ts:19` — 跨 host 重定向告知。
- `refs/claude-code-analysis/src/tools/WebFetchTool/WebFetchTool.ts:188` — 私有 URL 仅提示。
- `refs/deepseek-harness/docs/subsystems/web.md:142` — 反例：HTTP provider 不限制目标地址。

## 10. 风险与回滚

风险：SSRF 校验与真实连接存在 DNS TOCTOU（校验解析→连接可能二次解析到别的地址）；缓解为连接时使用已校验的 IP 做 pin 或复用同一解析结果。默认阻断私网会影响本地文档站调试：用 `allow_local` 显式开启（并记审计事件）。回滚：禁用 `tool.web` 后 `web_fetch` 从注册表消失，模型不再有外联面；#0502 的网络 confinement 独立生效。搜索能力在 #0309，与 fetch 解耦，可独立推进/回滚。
