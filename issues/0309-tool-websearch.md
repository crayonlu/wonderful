# 0309 — tool.web_search: generic, config-driven search provider

| 字段 | 值 |
|---|---|
| ID | 0309 |
| 插件 id | `tool.web` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P2 |
| 状态 | done |
| depends-on | #0301, #0307 |
| blocks | — |
| labels | `area:tools`, `type:plugin`, `D6` |

## 1. 背景与目标

`web_search` 是模型获取外部事实的入口。第一版设计里它把 provider 写死成 `none | brave | tavily | openai` 的枚举——这等于每接一个搜索服务都要改核心代码，违背“配置驱动、不造轮子”的原则，也没法覆盖自建 SearXNG 或企业内网搜索网关。

本 issue 把 `web_search` 做成**通用 provider**：核心只定义 `SearchProvider` 接口和一个 `search.http` 适配器；适配器完全由配置描述——端点、方法、鉴权位置、请求字段名、响应 JSON 里结果数组与字段的路径。接 Tavily、Brave、Exa、SerpAPI、Bing、SearXNG 或任意兼容 HTTP JSON 的网关都只是写一段配置，**没有任何厂商专属代码**。目标维度：D6。

## 2. 参考实现剖析（主流搜索平台返回格式）

各平台的检索响应结构差异只在“结果数组在哪、三个字段叫什么”；统一成 `{title, url, snippet}` 是可行且完整的映射。

| 平台 | 方法 / 端点 | 鉴权 | 结果数组路径 | title | url | snippet | 其他可用字段 |
|---|---|---|---|---|---|---|---|
| Tavily | `POST /search` | body `api_key` 或 `Authorization: Bearer` | `results` | `title` | `url` | `content` | `score`, `raw_content`, `published_date`, `answer` |
| Brave | `GET /res/v1/web/search?q=` | header `X-Subscription-Token` | `web.results` | `title` | `url` | `description` | `age`, `page_age`, `profile` |
| Exa | `POST /search` | header `x-api-key` | `results` | `title` | `url` | `text`（需 `contents.text=true`） | `score`, `publishedDate`, `author` |
| SerpAPI | `GET /search.json?engine=google&q=` | query `api_key` | `organic_results` | `title` | `link` | `snippet` | `position`, `date`, `source` |
| Bing Web Search | `GET /v7.0/search?q=` | header `Ocp-Apim-Subscription-Key` | `webPages.value` | `name` | `url` | `snippet` | `dateLastCrawled`, `deepLinks` |
| SearXNG | `GET /search?q=&format=json` | 无（自建） | `results` | `title` | `url` | `content` | `engine`, `score`, `publishedDate` |

结论：用一个“路径映射 + 字段映射”的适配器即可覆盖全部六家；差异收敛为 3 个 JSON 路径、1 个数组路径、鉴权 3 种位置（header / bearer / query / body）、请求 2 种方法（GET query / POST JSON）。任何新平台只要返回 JSON 数组就能接。

- 来源：Tavily 官方 OpenAPI（`docs.tavily.com/documentation/api-reference/endpoint/search`，`results[].{title,url,content,score,raw_content}`）；Brave Web Search API 响应文档（`web.results[]`）；Exa Search API（`results[].{title,url,text}`，`contents.text` 开启才返回正文）；SerpAPI Google 结果（`organic_results[].{title,link,snippet}`）；Bing Web Search v7（`webPages.value[].{name,url,snippet}`）；SearXNG Search API（`results[].{title,url,content}`，JSON 需实例开启 `format=json`）。

## 3. wonderful 的 SOTA 设计

- 核心接口（`internal/wfcore/search.go`）：

```go
type SearchHit struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

type SearchQuery struct {
	Query          string
	MaxResults     int
	AllowedDomains []string
}

type SearchProvider interface {
	Name() string
	Search(ctx context.Context, q SearchQuery) ([]SearchHit, error)
}
```

- `search.http` 适配器（`internal/wfweb/search.go`）：纯配置驱动。
  - `request.mode = "query" | "json" | "form"`：GET 拼 query / POST JSON body / POST form。
  - 字段名可覆盖：`query_field`、`limit_field`、`domains_field`；`static` 表追加固定参数（如 SerpAPI 的 `engine=google`）。
  - 鉴权 `auth.in = "header" | "bearer" | "query" | "body"`，`name`、`prefix`，值来自 `CredentialRef`（复用 #0505 的 `SecretHandle`，配置里永不出现明文；沿用 `api_key` 字面量即报 `WF6303` 的规则）。
  - 响应映射：`results_path`、`title_path`、`url_path`、`snippet_path`（支持数组回退，如 Exa 的 `["text","summary"]`），用 `tidwall/gjson` 读取；可选 `answer_path`。
  - 多 provider：`[plugins.options.tool.web.search.providers.<name>]` + `default = "<name>"`；工具参数 `provider?` 仅在配置了多个时出现。
  - 未配置任何 provider 时 `web_search` **不注册**（schema 里不出现），而不是注册后返回错误。
- 输出：`{provider, results:[SearchHit], truncated}`；`max_results` 默认 10、上限 25；`allowed_domains` 在客户端按 host 后缀过滤（provider 支持则同时下推）。
- 错误码：`WF3807 ProviderNotConfigured`、`WF3808 ProviderResponseInvalid`（JSON 解析/路径缺失）、`WF3809 ProviderHTTPError{status}`、`WF3812 InvalidRequest`。
- 安全：provider endpoint 与 #0307 共用地址策略（默认阻断私网、逐跳校验），自建 SearXNG 需显式 `allow_local`；日志与 telemetry 不记录凭据。
- **为什么 SOTA**：grok 把 `web_search` 绑在预构造的 `WebSearchClient` 上，cca 的 `WebSearchTool` 也内建固定后端；两者增加 provider 都要改代码。wonderful 用“配置即适配器”，新增平台零代码，且默认不暴露工具（无配置即无攻击面），同时复用统一凭据与 SSRF 策略。

## 4. 接口与契约

```toml
[plugins.options.tool.web.search]
default = "tavily"          # 可选；单 provider 时可省略

[plugins.options.tool.web.search.providers.tavily]
endpoint = "https://api.tavily.com/search"
method = "POST"
request.mode = "json"
request.query_field = "query"
request.limit_field = "max_results"
request.domains_field = "include_domains"
auth.in = "bearer"
auth.name = "Authorization"
auth.credential = "search/tavily"
results_path = "results"
title_path = "title"
url_path = "url"
snippet_path = "content"
answer_path = "answer"

[plugins.options.tool.web.search.providers.brave]
endpoint = "https://api.search.brave.com/res/v1/web/search"
method = "GET"
request.mode = "query"
request.query_field = "q"
request.limit_field = "count"
auth.in = "header"
auth.name = "X-Subscription-Token"
auth.credential = "search/brave"
results_path = "web.results"
title_path = "title"
url_path = "url"
snippet_path = "description"

[plugins.options.tool.web.search.providers.searxng]
endpoint = "http://127.0.0.1:8080/search"
method = "GET"
request.mode = "query"
request.query_field = "q"
request.static = { format = "json" }
allow_local = true
results_path = "results"
title_path = "title"
url_path = "url"
snippet_path = "content"
```

不变量：配置中不出现明文密钥（只允许 `credential`/`api_key_env`）；`results_path` 解析不到数组时报 `WF3808` 而不是静默返回空；`endpoint` 走 #0307 的地址校验；无 provider 时工具不注册。

## 5. 验证方法

L1 配置解析（缺字段、非法 mode、字面量密钥拒绝）；L2 conformance 用六家真实响应样本断言同一 `[]SearchHit`；L3 `httptest` 假 provider 验证 GET/POST、header/bearer/query/body 四种鉴权位置、字段名覆盖、路径回退；L4 真实二进制 + 本地 SearXNG fixture；L6 provider 500/超时/畸形 JSON 的故障注入；L7 域名过滤；L8 每 provider 一次调用延迟。

## 6. 测试方案

- L1：`TestSearchConfigValidation`、`TestSearchErrors`。
- L2：`TestSearchProviderShapes`（tavily/brave/exa/serpapi/bing/searxng 子用例）。
- L3：`TestSearchAuthLocations`、`TestSearchDomainFilter`。
- L4：`TestSearchProviderShapes`（`httptest` fixture；真实 provider live 待 0901）。
- L6：`TestSearchErrors`。
- L7：`TestWebSearchToolRegistration`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-309-01 | 未配置任何 provider 时 `web_search` 不出现在工具 schema | `TestWebSearchToolRegistration` | ✅ |
| AC-309-02 | 同一适配器从六家真实响应样本解析出等价 `[]SearchHit` | `TestSearchProviderShapes`（6 个子用例） | ✅ |
| AC-309-03 | 支持 GET query / POST JSON / POST form 与 header/bearer/query/body 四种鉴权位置 | `TestSearchAuthLocations` | ✅ |
| AC-309-04 | 配置拒绝字面量密钥，凭据经 `CredentialStore` 解析且不出现在 dump/日志 | `TestSearchErrors`（literal_secret_rejected）、`TestSearchCredentialStore` | ✅ |
| AC-309-05 | 响应路径缺失/畸形 JSON 报 `WF3808`，provider 非 2xx 报 `WF3809` | `TestSearchErrors` | ✅ |
| AC-309-06 | `allowed_domains` 客户端过滤生效，`max_results` 生效 | `TestSearchDomainFilter`、`TestSearchMaxResults` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| 扩展性 | grok `web_search` 绑定预构造 `WebSearchClient`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_search/mod.rs:6`）；cca 内建固定后端 | 配置即适配器，新增平台零代码 |
| 攻击面 | 无配置仍注册工具（返回错误） | 无配置不注册，schema 中不存在 |
| 凭据 | 各工具各自处理 | 复用 #0505 `CredentialStore`，dump 天然脱敏 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_search/mod.rs:6` — search 后端为预构造 client。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_search/mod.rs:17`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_search/mod.rs:21` — search schema 仅 `query` + `allowed_domains`。
- `refs/claude-code-analysis/src/tools/WebSearchTool/WebSearchTool.ts:82` — `query`、`allowed_domains`/`blocked_domains`、`max_uses=8`，后端固定。
- Tavily OpenAPI：`docs.tavily.com/documentation/api-reference/endpoint/search` — `results[].{title,url,content}`。
- Brave Web Search：`api-dashboard.search.brave.com/app/documentation/web-search/responses` — `web.results[].{title,url,description}`。
- Exa Search API — `results[].{title,url,text}`（`contents.text`）。
- SerpAPI — `organic_results[].{title,link,snippet}`。
- Bing Web Search v7 — `webPages.value[].{name,url,snippet}`。
- SearXNG — `results[].{title,url,content}`，需 `format=json`。

## 10. 风险与回滚

风险：各平台分页/配额/限流差异无法用字段映射表达（如 `max_uses`、分页游标）；首版只做单页 top-N，分页留作扩展（`page_field`/`offset_field`）。`allowed_domains` 客户端过滤依赖 provider 返回真实 host，需在解析后按 URL host 过滤。回滚：删除 provider 配置即令 `web_search` 从 schema 消失，fetch 能力不受影响。
