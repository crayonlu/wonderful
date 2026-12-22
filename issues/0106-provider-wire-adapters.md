# 0106 — provider.wire-adapters: 13 个 wire family 的构造器与 fixture 矩阵

| 字段 | 值 |
|---|---|
| ID | 0106 |
| 插件 id | `provider.goai`（扩展） |
| 插件类型 (PluginKind) | Provider |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0103, 0901 |
| blocks | — |
| labels | `area:provider`, `type:plugin`, `sota:D1.1`, `sota:D8.1` |

## 1. 背景与目标

`provider.goai` 的配置路径目前只接受 `kind = "openai"` 与 `kind = "anthropic"`；其余 11 个 wire
family（OpenAI Responses、Azure Responses、Codex Responses、Bedrock Converse、Google GenerativeAI、
Google Vertex、Google Interactions、Mistral Conversations、pi Messages、Ollama Chat、Cohere V2）没有
构造器接线，也没有 fake fixture。`BF-0103-LIVE13` 因此只能覆盖两家。

本 issue 的目标：让 `AllWireFormats()` 的 13 个 family 都有明确的 provider 路径（构造成功并发出该 family
的请求），并用 fake SSE/JSON/NDJSON/eventstream fixture 各覆盖一条 canonical 请求与 usage 归一断言。

## 2. 参考实现剖析

- **grok-build**：手写 3 个 `ApiBackend`（ChatCompletions/Responses/Messages），每个 backend 独立序列化与
  流解析（`refs/grok-build/crates/codegen/xai-grok-sampler/src/client.rs`）；只覆盖三家，说明按 family 手写
  是可行但昂贵的路径。
- **pi**：每个 API family 一个 adapter 文件（`refs/pi/packages/ai/src/api/*.ts`），共 37 个文件；provider
  模块数量 44。它用官方 SDK 或 SDK 风格类型，wire 差异集中在 adapter 内。
- **deepseek-harness**：`dsh-llm` 只定义规范类型，adapter 包（`llm-deepseek`、`llm-pi-ai`）各自翻译；
  usage 归一在 `packages/llm/llm/src/types.ts` 明确“billed input = input + cache read + cache write”。
- **goai**（我们的依赖）：`provider/` 下已有 google、vertex、bedrock、mistral、ollama、cohere 等包，
  但 `wfprovider.Configure` 尚未接它们；本 issue 是把 goai 的既有适配接到配置路径并补 fixture。

## 3. wonderful 的 SOTA 设计

**一个 kind 表，一份 wire 映射。** `Configure` 用 `map[string]func(ProviderSpec, string) provider.LanguageModel`
选择构造器；每个构造器声明自己支持的 wire：

| kind | wire | goai 包 |
|---|---|---|
| `openai` | openai-completions / openai-responses | `provider/openai` |
| `azure` | azure-openai-responses | `provider/azure` |
| `bedrock` | bedrock-converse-stream | `provider/bedrock` |
| `google` | google-generative-ai / google-interactions | `provider/google` |
| `vertex` | google-vertex | `provider/vertex` |
| `mistral` | mistral-conversations | `provider/mistral` |
| `ollama` | ollama-chat | `provider/ollama` |
| `cohere` | cohere-v2 | `provider/cohere` |
| `anthropic` | anthropic-messages | `provider/anthropic` |
| `openai-compat` | pi-messages / codex-responses | `provider/compat`（基址 + 头） |

不变量：
1. 每个 `WireFormat` 要么能构造，要么 `Configure` 返回 `WF2006 unsupported_wire`，不允许静默落到 OpenAI。
2. 构造器不做网络 I/O；fixture 由 0901 的 fake server 提供。
3. fixture 测试同时断言 canonical 请求（模型、消息、tool schema）与 usage 归一（prompt 含 cache 子集）。
4. 构造器参数只来自 `ProviderSpec` 与 credential store，不读环境变量。

## 4. 接口与契约

```go
// internal/wfprovider/config.go
type ProviderSpec struct {
    Name string
    Kind string // one of the table above
    BaseURL string
    Wire message.WireFormat
    Model string
    Credential wfcore.CredentialRef
    APIKeyEnv string
    Headers map[string]string
}

func buildModel(spec ProviderSpec, key string) (provider.LanguageModel, error) // WF2006 on mismatch
```

```toml
[plugins.options.provider.goai.providers.gemini]
kind = "google"
base_url = "https://generativelanguage.googleapis.com"
wire = "google-generative-ai"
model = "gemini-3-pro"
api_key_env = "GEMINI_API_KEY"
```

## 5. 验证方法

- L1：`buildModel` 对每个 kind 返回非 nil，且 wire 不匹配时 `WF2006`。
- L3：fake server 按 family 返回最小流，`Stream` 产出 `TextDelta` + `ChunkFinish` usage；断言 canonical 文本与
  usage（prompt/cache/output 与 family 语义一致）。
- L4：`wf models --json` 对每个 configured provider 输出 family 字段。
- L6：未知 kind / 不支持 wire 返回 `WF2006`，不 panic。
- L8：13 个构造 + 首帧解析的 benchmark（cold path < 1ms/个）。

## 6. 测试方案

- `TestBuildModelAllKinds`：13 个 kind 的构造与 wire 校验。
- `TestWireFixtures`：表驱动 13 条 fixture（OpenAI chat/responses、Anthropic、Google、Vertex、Bedrock、
  Mistral、Ollama、Cohere、compat/pi/codex、interactions），每条断言文本与 usage。
- `TestUnsupportedWireIsWF2006`。
- `BenchmarkBuildModel`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 13 个 `WireFormat` 都有构造路径；未知 kind 或不支持 wire 返回 `WF2006` | `TestBuildModelAllKinds`、`TestUnsupportedWireIsWF2006` | ⬜ |
| AC-2 | 每个 family 的 fake fixture 产出 canonical 文本与 usage 归一 | `TestWireFixtures` | ⬜ |
| AC-3 | 构造器不做网络 I/O，只读 `ProviderSpec` 与 credential | 代码审查 + `TestBuildModelAllKinds`（无 server） | ⬜ |
| AC-4 | `docs/012` 登记各 family 的构造方式与 fixture 位置 | 文档 diff | ⬜ |
| AC-5 | `BF-0103-LIVE13` 关闭 | `BACKFILL.md` | ⬜ |

## 8. 为什么这是 SOTA

| 维度 | grok-build | pi | wonderful |
|---|---|---|---|
| family 覆盖 | 3 | 13+（37 adapter） | 13（goai 复用） |
| 构造诚实性 | backend 枚举 | adapter per SDK | kind 表 + wire 校验，缺失即 `WF2006` |
| 测试 | 未逐一 fixture | SDK 单测 | 每 family 一条 fake fixture + canonical 断言 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-sampler/src/client.rs` — 3 个 backend 的手写序列化。
- `refs/pi/packages/ai/src/api/` — 37 个 adapter 文件（按 family）。
- `refs/deepseek-harness/packages/llm/llm/src/types.ts` — usage disjoint 归一。
- `docs/012-library-decisions.md` — goai 作为多 provider 底座。
- `[unverified]` — goai 各 provider 包对 13 个 wire 的构造签名：以当前 `goai@v0.11.0` 的 `provider/<name>` 导出为准，
  落地时逐个核对。

## 10. 风险与回滚

- **fixture 维护成本**：每个 family 的上游流格式会变；fixture 与 goai 版本绑定，升级 goai 时同步更新。
- **Bedrock eventstream**：二进制帧比 SSE 复杂，fixture 生成需要辅助函数；先做 JSON 帧解析路径。
- **回滚**：`disable = ["provider.goai"]` 不可行（引擎必需）；回滚方式是移除新增 kind 的配置，保留 openai/anthropic
  两家，`BF-0103-LIVE13` 保持开放。不得用“静默落到 OpenAI”作为回滚。
