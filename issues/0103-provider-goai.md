# 0103 — provider.goai: 统一 Provider 适配（goai 之上的全部 wire family）

| 字段 | 值 |
|---|---|
| ID | 0103 |
| 插件 id | `provider.goai` |
| 插件类型 (PluginKind) | Provider |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| SOTA level | SOTA-design (AC-01..06 ✅; verification backfill: BF-0103-LIVE13; D5.3/5.4/5.5) |
| depends-on | #0101 |
| blocks | #0102 |
| labels | `area:provider`, `type:plugin`, `d5` |

> **Reuse-first (2026-12-20 重定范围)**：模型层早已统一为 `wfcore.Provider` 接口（0001），消息层也已统一为 canonical `message.Message` + `Codec`（0101）。本 issue 实现 **一个** 统一 Provider 插件 `provider.goai`，底层复用 `github.com/zendev-sh/goai`（ADR 0004）覆盖 25+ 家厂商、13 个 wire family；不重写 wire/SSE/retry/usage，不为每家 provider 各开插件。`provider.openai-chat` 降级为旧配置名/兼容别名。

## 1. 背景与目标 (Problem)

之前的标题 `provider.openai-chat` 太窄：OpenAI-compatible 只是 wire 的一种，DeepSeek/Groq/xAI/OpenRouter/vLLM 等数百家都走同一个 `openai-completions` family；Anthropic/Google/Bedrock/Mistral/Cohere/Ollama 也只是不同的 wire_format + provider 配置。模型层统一接口 `wfcore.Provider` 早已存在（0001 的 seam），所以下一项不该是「再做 OpenAI 专用插件」，而是 **用一个 `provider.goai` 插件实现统一接口**：

- 对下：goai `provider.LanguageModel` 承担全部 wire/SSE/retry/usage；我们只做 canonical ↔ goai 字段映射与策略（catalog、错误码、配置、脱敏）。
- 对上：`wfcore.Provider`（0001 已定义）与 0101 的 canonical `message.Message` 是所有下游唯一认识的接口。
- 当前 live 目标：用户提供的 `qiniu/conatus-free`（OpenAI-compatible），只用它做真机验证。

## 2. 参考实现剖析 (How the references do it)

- **goai（轮子本体，ADR 0004）**：`provider.LanguageModel{DoGenerate, DoStream}` 一个接口覆盖 25+ provider（OpenAI/Anthropic/Google/Bedrock/Azure/Vertex/Mistral/xAI/Groq/Cohere/DeepSeek/Ollama/vLLM…）；统一 `provider.Message{Role, Content []Part}`（text/reasoning/image/file/tool-call/tool-result + `ProviderOptions` 透传），自带 SSE、retry/backoff、usage、capability 探测。我们只做字段映射（`internal/wfcore/message/goai_bridge.go` 已具备 `ToGoAIMessages`）。
- **pi**：`provider-composer` 把多 provider 收敛到统一 `Model<Api>`，目录可 CLI/ENV/config/remote/default 解析（`refs/pi/packages/coding-agent/src/core/provider-composer.ts:133`）；`types.ts:68`–`:78` 的 `KnownApi` 正是 13 个 wire family 的权威枚举。坑：runtime 刷新且来源可歧义。
- **grok-build**：模型目录是编译期 `include_str!` 快照（`refs/grok-build/crates/codegen/xai-grok-models/src/lib.rs:12`），按 CLI→ENV→config→remote→default 解析（`:4`–`:10`），缺字段回落 default（`:47`–`:68`）。我们取「静态快照 + 显式退役位」，不取 runtime 刷新歧义。
- **deepseek-harness**：provider 层把 wire/重试/usage 全部委托给 Anthropic/OpenAI SDK，自己只做类型归一（`refs/deepseek-harness/packages/llm/llm/README.md:9`）。这是「不造轮子」的正确形态，我们照搬到 goai。

## 3. wonderful 的 SOTA 设计 (Design)

**一个插件 `provider.goai`（kind=Provider）**，不是多家 provider 插件：

```go
// 插件注册（init 中）
wfcore.Register(wfcore.PluginRegistration{
    Meta: func() PluginMeta { return PluginMeta{
        ID: "provider.goai", Version: "0.0.0", Kind: KindProvider, ABI: wfcore.PluginABI,
    }},
    New: func() Plugin { return &goaiProvider{} },
})
```

- `Stream(ctx, req *ProviderReq) (*ProviderStream, error)`：内部用 goai `provider.LanguageModel`；`req` 携带 `WireFormat`（来自 0101 的 `message.AllWireFormats()`）、model、max_retries、reasoning effort 等策略。
- 入站：`message.ToGoAIMessages(proj.Messages())`（已存在）→ goai；出站：`goai.ResponseMessages → FromGoAIMessages` → canonical。
- 错误映射：`WF2001` 配额/quota fail-fast、`WF2002` 重试耗尽、`WF2003` 参数（库已处理，映射透传）、`WF2004` 坏 SSE 帧超限（goai 计数）、`WF2005` 已退役模型、`WF2006` 未知 wire_format/provider。不手写重试阶梯（goai 已有 retry/backoff）。
- 模型目录：`ModelCatalogSnapshot{Date, Models}` 静态快照（日期 + `RetiredAt` + 替代建议），随 goai 的 provider/model 清单生成；`wf models --json` 导出。退役模型 `WF2005`。

数据流：canonical `Project` → `ToGoAIMessages` → goai（wire/SSE/retry/usage 在库内）→ goai `ResponseMessages` → `FromGoAIMessages` → canonical（含 reasoning/tool）。所有下游只看到 0101 的 `message.Message`，看不到任何 wire 结构。

## 4. 接口与契约

```toml
[plugins.options.provider.goai]
default_wire = "openai-completions"   # 来自 message.AllWireFormats()
default_model = "qiniu/conatus-free"
max_retries = 5
base_delay_ms = 500
max_delay_ms = 60000
jitter = true

[plugins.options.provider.goai.providers.qiniu]
base_url = "https://api.qnaigc.com/v1"
api_key_env = "WF_LIVE_API_KEY"       # 绝不落配置；0002 提供凭据层
wire = "openai-completions"
model = "qiniu/conatus-free"
```

契约：
1. `wfcore.Provider` 是唯一模型层接口；0101 canonical message 是唯一消息接口。
2. 未知 wire_format/provider → `WF2006`（不猜、不静默降级）。
3. 429 + quota/billing 关键字 ⇒ 零重试；5xx/timeout ⇒ goai 退避（≤ max_retries）；我们不重写重试。
4. usage 对 13 个 family 归一为同一 `Usage`（goai 的 `provider.Usage` 已是统一结构）。
5. 密钥只从 env/凭据层取，`wf config dump` 脱敏（0002/0505）。

## 5. 验证方法 (Verification)

- L1 单测：`ToGoAIMessages` / `FromGoAIMessages` 在 13 个 family 上的往返（含 reasoning/tool/image）。
- L2 一致性：`provider.goai` 通过 `wfcore` 的 Provider conformance（0001/0004 套件）。
- L3 fake provider：用 `net/http/httptest` 假 SSE 服务器，让 goai 打到它；断言 canonical 请求 == `Project` 输出；注入 429+quota、5xx、timeout、截断、坏 UTF-8，断言 WF 码与重试次数。
- L4 live：仅 `qiniu/conatus-free`（env-gated），`OnRequest` 断言 provider 实际收到 == `Project`；stream 断言 chunk 正常。
- L5 golden：usage 解析与 model catalog 快照 JSON。
- L6 故障注入：坏帧超限 `WF2004`、重试耗尽 `WF2002`、退役模型 `WF2005`。
- L8 benchmark：与 1002 共享（provider 请求开销）。

## 6. 测试方案 (Test plan)

- **L1** `provider::tests::to_goai_roundtrip_all_families`、`provider::tests::from_goai_reasoning_and_tool`。
- **L2** `provider::conformance::provider_contract`（generic over `wfcore.Provider`）。
- **L3** `integration::canonical_request_equals_project`、`integration::retry_after_header_respected`、`integration::bad_frame_below_threshold_skipped`。
- **L4** `live::qiniu_conatus_free_matches_project`、`live::qiniu_conatus_free_stream`。
- **L5** `golden::model_catalog_snapshot_2026_12_21`、`golden::usage_normalized_across_families`。
- **L6** `fault::retry_exhaustion_yields_wf2002`、`fault::retired_model_is_wf2005`、`fault::unknown_wire_is_wf2006`。
- **L8** `bench::provider_request_overhead`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0103-01 | 13 个 wire family 全部经同一 `provider.goai` 实现路由；未知 wire_format 返回 `WF2006` | `TestAllWireFormatsSupported`、`TestUnknownWireAndModel` | ✅ |
| AC-0103-02 | canonical `Project` 输出逐字段 == provider 实际收到（fake + live qiniu/conatus-free） | `TestStreamCanonicalRequestEqualsProject`、`TestLiveProviderQiniuConatusFree` | ✅ |
| AC-0103-03 | 429+quota 零重试；5xx/timeout 退避 ≤ max_retries（provider 的类型化策略承担，映射为 WF 码） | `TestRetryThenSuccess`、`TestRetryExhaustedIsWF2002`、`TestQuotaErrorIsWF2001`、`TestFaultMatrix/429_quota_fails_fast` | ✅ |
| AC-0103-04 | usage 跨 13 个 family 归一为同一 `Usage`（`provider.Usage`）；`InputTokens` 恒为完整 prompt（Anthropic/Bedrock 的 cache 计数在映射时相加） | `TestNormalizeUsage`、`TestUsageMapsAcrossWires`、`TestAnthropicSSECacheReachesCanonicalUsage` | ✅ |
| AC-0103-05 | 模型目录快照含日期/退役位；退役模型 `WF2005` 给替代建议；`wf models --json` 导出 | `TestRetiredModelIsWF2005`、`TestCatalogSnapshot`、`TestModelsJSON` | ✅ |
| AC-0103-06 | 密钥只从 env/凭据层取；`wf config dump` 脱敏；日志无 key | `TestProviderConfigLoadAndDump`、`TestLiteralSecretInConfigIsWF6303`、`TestConfigDumpRedactsCredential`、`TestConfigValidateRejectsLiteralSecret` | ✅ |
| AC-0103-07 | 流中途断连：未产出任何 delta 时重试，已产出时上报错误且不重放；ctx 取消必须显式上报而非当作正常结束 | `TestFaultMatrix/stream_death_retries_then_ok`、`TestFaultMatrix/stream_death_after_output_is_not_replayed`、`TestFaultMatrix/timeout_is_classified` | ✅ |

## 8. 为什么这是 SOTA

对应 D5.2/D5.3 与 D8：pi 的多 provider 收敛到 `Model<Api>`（类型统一但 wire 各自手写），grok 用 Rust 但 provider 与 harness 同仓闭源，dsh 把 wire 委托给官方 SDK 但协议面窄。wonderful 用 goai 一个库覆盖 25+ provider，canonical message 是唯一接口，`qiniu/conatus-free` 只是当前 live 目标；模型层不再有「OpenAI 专用」插件。性能/开销由 1002 的 benchmark 背书。

## 9. 溯源 (Sources & traceability)

- goai README/provider 接口：`https://github.com/zendev-sh/goai`（MIT，252★，25+ providers，`provider.Message/Part`；ADR 0004）。
- pi：`refs/pi/packages/ai/src/types.ts:68`–`:78`（`KnownApi` 13 family）、`refs/pi/packages/coding-agent/src/core/provider-composer.ts:133`（统一 model+来源解析）。
- grok-build：`refs/grok-build/crates/codegen/xai-grok-models/src/lib.rs:4`–`:10`、`:12`、`:47`–`:68`（静态 catalog + 解析顺序）。
- deepseek-harness：`refs/deepseek-harness/packages/llm/llm/README.md:9`（wire/重试/usage 委托官方 SDK，自己做归一）。
- 0101：`issues/0101-core-message.md`（`AllWireFormats()`、`ToGoAIMessages`/`FromGoAIMessages`）。
- 0001：`issues/0001-core-registry.md`（`wfcore.Provider` 接口 seam）。

## 10. 风险与回滚

- 风险：goai 升级或某 provider 行为变化 → 用 ADR 记录版本，catalog 快照日期化；升级前跑 L3/L4。
- 风险：`qiniu/conatus-free` 是 free 模型，有全局限流（429）→ live 测试 env-gated + 重试 8 次；CI 不跑。
- 风险：某 provider 有 goai 覆盖不了的特殊协议 → 另开 `provider.<vendor>` 插件 issue（`depends-on` 0001，`blocks` 视需要），不在本 issue 重写。
- 回滚：`disable=["provider.goai"]` 后引擎无 provider 可跑；`wf doctor` 报缺 provider。`provider.openai-chat` 作为旧配置别名保留一个周期。
- 进度（2026-12-20）：AC-01..06 全部 ✅。Provider config 只接受 credential ref / api_key_env，literal key 直接 WF6303；`wf config dump` 只输出 refs；SecretHandle 所有 fmt 都脱敏。完整 0600 文件凭据库（0505）是独立 backfill（BF-0505-FILE）。
