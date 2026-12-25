# 0205 — context.prompt: 系统提示装配与前缀稳定

| 字段 | 值 |
|---|---|
| ID | 0205 |
| 插件 id | `context.prompt` |
| 插件类型 (PluginKind) | `ContextEngine` / `PromptAssembler` |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | #0103 |
| blocks | #0206 |
| labels | `area:context`, `type:plugin`, `D1.3`, `D5.3` |
| SOTA level | SOTA-design (AC-205-08 reference baseline: BF-0205-REF) |

## 1. 背景与目标

同一会话在压缩、compact、resume 之后，如果 `messages[0]` 的字节发生任何变化，provider 的 prompt-prefix 缓存就会整段失效，表现为 TTFT 抖动和 token 成本上升；更糟的是，规则文件、工具 schema 与模板覆盖分散在不同路径，无法回答"这一轮到底发了什么前缀"。本 issue 把系统提示变成可审计的分段装配器：冻结前缀在压缩/resume 前后逐字节一致，并把指令文件发现、`@path` 导入、schema 注入与模板覆盖纳入同一份配置与同一份 digest。这是 `docs/002-architecture.md` 中 `system: SystemPrompt // frozen prefix, cache-stable` 的实现，也是 `docs/006-sota-scorecard.md` 的 D1.3 与 D5.3 的落点。

## 2. 参考实现剖析

- **claude-code-analysis**：prompt 不是单字符串，而是 6 层体系（默认主提示、有效组装器、运行时上下文、启动期入口、缓存与失效、专项 prompt），见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:34`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:40`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:50`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:64`。`getSystemPrompt()` 返回 `Promise<string[]>`， section 可独立缓存/统计，见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:137`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:148`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:150`。静态主干与动态段之间专门插入 `SYSTEM_PROMPT_DYNAMIC_BOUNDARY`，见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:164`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:168`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:539`。section 结果按 name 缓存而非缓存整串，且 `/clear`、`/compact`、worktree 切换会清缓存，见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:514`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:520`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:550`。覆盖优先级是 override → coordinator → agent → custom → default，append 永远挂末尾，见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:250`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:259`。`CLAUDE.md` 不是模板常量，而是运行时扫描拼接后作为 user context 注入，见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:359`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:377`；git status / cache breaker 则走 system context，见 `refs/claude-code-analysis/analysis/04g-prompt-management.md:386`、`refs/claude-code-analysis/analysis/04g-prompt-management.md:396`。
- **pi**：`PromptTemplate` 由 frontmatter 的 `name`/`description`/`argument-hint` 与正文构成，见 `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:12`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:152`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:158`。参数替换支持 `$1`、`$@`、`${@:N:L}` 且不递归替换实参，见 `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:80`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:90`。目录扫描是**非递归**的，见 `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:176`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:179`；模板来源是全局 `prompts/`、项目 `prompts/` 与显式路径，见 `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:257`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:289`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:300`，全局目录配置见 `refs/pi/packages/coding-agent/src/config.ts:684`、`refs/pi/packages/coding-agent/src/config.ts:686`。`/name args` 展开为模板正文，见 `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:328`、`refs/pi/packages/coding-agent/src/core/prompt-templates.ts:337`。
- **deepseek-harness**：`ToolProviderResult` 同时给出本轮 `schemas` 与限制前的 `knownNames`，用于区分拼错名字与"已知但被隐藏"，见 `refs/deepseek-harness/docs/subsystems/system-prompt.md:32`、`refs/deepseek-harness/docs/subsystems/system-prompt.md:41`。section 按 `order` 升序、同名同序按名字排序，最近 scope 与最新注册胜出；`complete: true` 可把某段当作完整提示，见 `refs/deepseek-harness/docs/subsystems/system-prompt.md:46`、`refs/deepseek-harness/docs/subsystems/system-prompt.md:59`、`refs/deepseek-harness/docs/subsystems/system-prompt.md:70`。`PromptContext` 被定义为 cache-safe 的动态上下文，且 `required: true` 在抑制可选上下文时保留，见 `refs/deepseek-harness/docs/subsystems/system-prompt.md:90`、`refs/deepseek-harness/docs/subsystems/system-prompt.md:110`。`assemble()` 明确说明压缩后会从捕获源做一次 full reset，见 `refs/deepseek-harness/docs/subsystems/system-prompt.md:46`、`refs/deepseek-harness/docs/subsystems/system-prompt.md:210`。
- **grok-build**：指令文件发现从 cwd 走到 repo root 并附加 `~/.grok/`，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:1`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:168`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:239`；注入时包装成 `<system-reminder>`，并对不可信内容转义前导 `<` 以防伪造框架标签，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:364`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:382`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:409`。

小结：Claude Code 有缓存纪律但会在 compact 清缓存；pi 有模板与覆盖但没有逐字节前缀契约；dsh 有漂亮的注册模型却在压缩后 full reset；grok 有稳健的指令文件发现。wonderful 取四者之长，但把"前缀字节不变"提升为可测不变量，而不是约定。

## 3. wonderful 的 SOTA 设计

- `PromptAssembler` 产出 `PromptAssembly { frozen_prefix []byte, dynamic_segments, digest }`。`frozen_prefix` 一旦生成就只读；压缩器只允许在首个保留 user turn 之后插入 `Summary`，resume 只重放事件，二者都不得重写 `messages[0]`。
- 段类型固定为 `Identity`、`Policy`、`InstructionFile`、`Import`、`ToolSchema`、`Dynamic`，按 `order uint16` 升序装配；`Dynamic` 段位于 boundary 之后，可随会话变化，前缀段随二进制与配置变化。
- 指令文件发现：从 config root（managed → user → project）到 git root 逐层向上，遇到 git root 停止；按 canonical path 去重；注入前转义 harness 风格标签。缺文件时产出 `WF4103`，不静默跳过。
- `@path` 导入：深度上限 4，循环检测，记录每个文件的 SHA-256；超限为 `WF4102`。覆盖模板必须保留占位符 `{{WF_SESSION_HINT}}` 与 `{{WF_TOOL_SCHEMAS}}`，否则 `WF4101`。
- 工具 schema 由 #0301 的注册表提供，规范化为稳定 JSON；未知工具 typo 建议复用 #0301 的 `knownNames` 契约。schema 段属于冻结前缀：启用工具集变化必须生成新 prefix digest，而不是就地改动旧前缀。
- provider 缓存键为 `(provider, model, schema_version, prefix_digest)`；telemetry 记录 `cache_hit`，但缓存命中率不作为正确性判据，正确性是字节相等。
- **更强点**：dsh 在压缩后 full reset、Claude Code 在 compact 清 section cache；wonderful 把 `messages[0]` 逐字节一致作为 D1.3 的硬 AC，用类型与 replay 双重约束。

## 4. 接口与契约

```go
// wfcontext/prompt.go (sketch)
type PromptSegmentKind string

const (
	SegmentIdentity        PromptSegmentKind = "identity"
	SegmentPolicy          PromptSegmentKind = "policy"
	SegmentInstructionFile PromptSegmentKind = "instruction_file"
	SegmentImport          PromptSegmentKind = "import"
	SegmentToolSchema      PromptSegmentKind = "tool_schema"
	SegmentDynamic         PromptSegmentKind = "dynamic"
)

type PromptSegment struct {
	Name   string
	Order  uint16
	Kind   PromptSegmentKind
	Text   string
	Digest [32]byte
}

type PromptAssembly struct {
	FrozenPrefix    []byte
	DynamicSegments []PromptSegment
	Digest          [32]byte
}

// PromptAssembler is goroutine-safe.
type PromptAssembler interface {
	Assemble(ctx context.Context, cx *PromptContext) (PromptAssembly, error) // WF4101/WF4102/WF4103
	DiscoverInstructions(ctx context.Context, from, gitRoot string) ([]InstructionFile, error)
}

type ImportSpec struct {
	Path   string
	Depth  uint8
	Sha256 [32]byte
}
```

```toml
[plugins.context.prompt]
enable = true
boundary_order = 1000
instruction_files = ["AGENTS.md", "Claude.md", "CLAUDE.md"]
search_from = "config-root"
search_until = "git-root"
max_import_depth = 4

[plugins.context.prompt.segments.identity]
template = "builtin://identity/v1"

[plugins.context.prompt.segments.tool_schema]
template = "{{WF_TOOL_SCHEMAS}}"
```

不变量：同一 `(binary, config, plugin graph)` 下 `assemble(cx).frozen_prefix` 恒定；压缩与 resume 后 `messages[0] == frozen_prefix` 逐字节成立；`digest == SHA256(frozen_prefix)`；任何导入文件 digest 变化都会产生新的 `prefix_digest`。

## 5. 验证方法

用 #0901 的 fake provider 记录**实际收到的请求字节**，而不是只断言本地构造对象：在压缩前、压缩后、kill 后 resume 三次请求中断言 `requests[i].messages[0]` 完全相同。L5 golden 固定 `testdata/replays/prompt-prefix/` 下的前缀与 digest；L7 对随机历史与随机压缩触发点做前缀稳定性 property；telemetry 断言缓存键只随 prefix digest 变化。模板覆盖测试同时断言必需占位符存在、导入深度与记录 digest。

## 6. 测试方案

- L1：`test_assemble_segments_in_canonical_order`、`test_template_override_preserves_required_placeholders`、`test_at_path_import_depth_limit_and_digest`、`test_instruction_files_config_root_to_git_root`。
- L2（PromptAssembler conformance）：`test_prompt_assembler_conformance_prefix_stability`。
- L3：`test_fake_provider_cache_prefix_hit`、`test_tool_schema_segment_injected_as_json`、`test_unknown_template_placeholder_fails_wf4101`。
- L4：`wf run --prompt ... --output-format stream-json` 两次（含 resume），断言 `messages[0]` 哈希一致：`test_binary_resume_prefix_stable`。
- L5：`test_golden_prompt_prefix_digest`。
- L6：`test_instruction_file_unreadable_wf4103`、`test_import_cycle_wf4102`。
- L7：`proptest_prefix_stability_random_history`。
- L8：`bench_prompt_overhead_vs_reference`（system prompt + schema token 数）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-205-01 | 压缩与 resume 后 `messages[0]` 与压缩前 `frozen_prefix` 逐字节相同 | `TestRunCompactsAndKeepsPrefix` | ✅ |
| AC-205-02 | resume 新进程重建的前缀字节与旧进程一致 | `TestPromptPrefixStableAcrossRuns` | ✅ |
| AC-205-03 | 指令文件按 config root → git root 顺序发现，git root 之外不读 | `TestInstructionDiscoveryRootToCwd` | ✅ |
| AC-205-04 | `@path` 导入深度 ≤ 4，循环与超限返回 `WF4402`，每个文件记录 SHA-256 | `TestImportDepthCycleAndDigest` | ✅ |
| AC-205-05 | 工具 schema 作为规范化 JSON 注入冻结前缀，启用集变化产生新 digest | `TestToolSchemaSegment` | ✅ |
| AC-205-06 | 段模板可覆盖，但缺失必需占位符返回 `WF4401` | `TestTemplateOverride` | ✅ |
| AC-205-07 | 随机历史 + 压缩触发下前缀稳定 | `TestPrefixStableAcrossDynamicChanges` | ✅ |
| AC-205-08 | 前缀 token 开销 ≤ 参考基线（记录在 `benchmarks/results/`） | `BenchmarkPromptAssembly` + `benchmarks/results/2026-12-21-prompt.json`（无参考基线：BF-0205-REF） | ⬜ |

### 实现差异（deltas from spec）

1. **工厂模型**：`wfprompt.Factory` 是唯一扩展点，任何插件或调用点用 `RegisterFactory`（进程级）或 `Assembler.Add`（运行期）插入段落；同名工厂按名字替换内置段落。内置工厂：identity、policy、instruction_file、tool_schema、runtime_context（dynamic）。
2. **新增插件类型 `prompt-assembler`**：注册表对非工具插件强制“一种一个”，而 `context.compact` 已占用 `context-engine`；提示装配是独立能力，因此单独成一种 kind。
3. **动态段落不进 system**：`Assembly.Dynamic` 由 `wf run` 作为**第二条 user 消息**注入，`messages[0]` 永远是冻结前缀；这样 `runtime-context`（日期、memory）每轮变化也不会破坏前缀缓存。
4. **指令文件缺失不算错误**：只有存在但读不了才是 `WF4403`；否则每个没有 AGENTS.md 的仓库都会启动失败。
5. **错误码改用 WF4401–WF4403**：issue 原文的 WF4101–4103 已被事件总线占用。
6. **`@path` 导入必须在 workspace 内**：绝对路径与逃逸都返回 `WF4402`；导入文件逐个记录 SHA-256。
7. **缓存键**由 `Assembly.CacheKey(provider, model, schemaVersion)` 生成，只有前缀 digest 与工具 schema 参与；动态内容不参与。

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D1.3 前缀稳定 | Claude Code 在 compact 清 section cache（`refs/claude-code-analysis/analysis/04g-prompt-management.md:550`）；dsh 压缩后 full reset（`refs/deepseek-harness/docs/subsystems/system-prompt.md:46`） | 冻结前缀逐字节不变，enforced by AC-205-01/02/07 |
| D5.3 token 开销 | 各参考均按实现测量，无统一公开契约 | 固定 segment 顺序 + digest 化缓存键，开销可复现并公开 benchmark |

正因为参考把前缀当"优化"，而我们把它当"契约"，D1.3 与 D5.3 才能同时为绿。

## 9. 溯源

- `refs/claude-code-analysis/analysis/04g-prompt-management.md:34` — 六层 prompt 管理模型。
- `refs/claude-code-analysis/analysis/04g-prompt-management.md:137` — `getSystemPrompt()` 返回数组，支持分段缓存。
- `refs/claude-code-analysis/analysis/04g-prompt-management.md:250` — 覆盖优先级。
- `refs/claude-code-analysis/analysis/04g-prompt-management.md:377` — CLAUDE.md 作为运行时上下文注入。
- `refs/claude-code-analysis/analysis/04g-prompt-management.md:539` — dynamic boundary 与缓存失效。
- `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:12` — PromptTemplate 结构。
- `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:176` — 模板目录非递归扫描。
- `refs/pi/packages/coding-agent/src/core/prompt-templates.ts:289` — 全局/项目/显式模板来源。
- `refs/deepseek-harness/docs/subsystems/system-prompt.md:32` — schema 与 knownNames 分离。
- `refs/deepseek-harness/docs/subsystems/system-prompt.md:52` — section 排序与 scope 覆盖。
- `refs/deepseek-harness/docs/subsystems/system-prompt.md:210` — assemble 与压缩后 full reset。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:168` — cwd → repo root 指令发现。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/agents_md.rs:382` — 不可信指令转义。

## 10. 风险与回滚

冻结前缀会牺牲"每轮动态重排提示"的灵活性：动态信息必须放到 boundary 之后，否则会破坏 AC-205-01。导入文件 digest 变化会导致缓存 miss 一次，这是预期成本。回滚方式：在配置中禁用 `context.prompt` 并显式启用内置的无缓存装配实现（同一 `PromptAssembler` interface 的另一实现）；不得静默退化到"随便拼一段系统提示"。后续项：把 #0206 的技能摘要段接入 boundary 后的动态区，避免技能目录变化影响冻结前缀。

## 11. 实现修正（review 后修复）

1. **TOML 默认值丢失**：`LoadConfig` 原先直接解码到 `Config` 值类型，只要存在 TOML 文件，`include_memory` 与 `include_tool_schemas` 就会因 bool 零值变成 `false`，导致 `MEMORY.md` 实际未注入。改为指针字段覆盖 `DefaultConfig()`，未设置的键保留默认值，显式 `false` 仍生效。
2. **工具 schema 文本块默认关闭**：引擎已通过 `Request.Tools` 原生下发工具声明，文本 `## Tools` 块改为默认关闭（`include_tool_schemas = false`），仅供无原生工具支持的目标显式开启，避免重复下发两份。
3. **`runtime-context` 去重**：durable 日志不可变，仍保留每次运行追加的 `<runtime-context>` 条目用于审计；`Session.Context()` 投影只保留最新一份（`ID == "runtime-context"`），`RecordCompaction` 的 `firstKeptSeq` 复用同一扁平化函数，保证压缩边界索引与发送视图一致。保留的首条 user `head` 跳过 `runtime-context`。

新增回归测试：`TestLoadConfigPreservesDefaultsOverTOML`、`TestAssembleFromTOMLInjectsMemoryWithoutToolDuplication`、`TestRuntimeContextDeduplicatedAcrossRuns`、`TestRunInjectsMemoryAndDeduplicatesDynamicContext`（前三个已做变异测试验证能抓到回退）。
4. **真实 MITM 网关验证与 grok 对照**：本地 Node 网关转发真实 qiniu 请求并抓包发现 canonical 1:1 映射把 assistant 文本与每个 tool call 拆成多条相邻 assistant 消息（goai 只在 Anthropic/Bedrock 做合并）。`ToGoAIMessages` 现在合并同 turn 的 assistant 文本/工具调用、分组 tool results 并丢弃空/纯思考 assistant 气泡；`<runtime-context>` 在 `Context()` 投影里固定为 system 之后第一条（最新一份），最后一条 user 始终是真实 prompt。借鉴 grok `neutralize_reminder_tags` 增加 `neutralizeHarnessTags` 防止 AGENTS.md 内联闭合标签注入。详见 `docs/015-prompt-wire-and-grok-comparison.md`。
