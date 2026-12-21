# 0206 — skills.md: 技能：SKILL.md 发现与渐进披露

| 字段 | 值 |
|---|---|
| ID | 0206 |
| 插件 id | `skills.md` |
| 插件类型 (PluginKind) | `SkillSource` |
| 里程碑 | M2 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | #0205 |
| blocks | — |
| labels | `area:context`, `type:plugin`, `D3`, `D5.3` |
| SOTA level | SOTA-design (AC-206-08 reference baseline: BF-0206-REF) |

## 1. 背景与目标

如果我们把每个技能的完整 `SKILL.md` 正文都塞进系统提示，技能越多，前缀越臃肿，直接伤害 #0205 的 token 预算与缓存效率；如果只留名字而没有任何触发信息，模型又永远不知道何时使用技能。本 issue 定义 `skills.md`：统一发现 `~/.wf/skills`、项目 `.wf/skills`（到 git root）与内置技能，要求 frontmatter 提供 `name`/`description`/`when`，先注入**摘要**再按需加载正文，使用户/项目覆盖内置技能但不破坏 #0205 必需的占位符。它对应 `docs/006-sota-scorecard.md` 的 D3（工具与上下文管理），并受 D5.3 约束。

## 2. 参考实现剖析

- **claude-code-analysis**：技能来源分成 file-based、bundled、MCP 三类，`loadedFrom` 区分来源，见 `refs/claude-code-analysis/analysis/04c-skills-implementation.md:20`、`refs/claude-code-analysis/analysis/04c-skills-implementation.md:24`。发现逻辑按用户目录、策略目录、项目目录向上爬取并行加载，再按 `realpath` 去重，见 `refs/claude-code-analysis/analysis/04c-skills-implementation.md:36`、`refs/claude-code-analysis/analysis/04c-skills-implementation.md:60`、`refs/claude-code-analysis/analysis/04c-skills-implementation.md:72`。frontmatter 解析出 `name`、`description`、`when_to_use`、`paths`、`user_invocable` 等字段，见 `refs/claude-code-analysis/analysis/04c-skills-implementation.md:82`、`refs/claude-code-analysis/analysis/04c-skills-implementation.md:98`。正文在调用时才展开参数与内置变量，见 `refs/claude-code-analysis/analysis/04c-skills-implementation.md:119`、`refs/claude-code-analysis/analysis/04c-skills-implementation.md:139`。内嵌 Shell 执行前统一走权限检查，且 MCP 来源直接跳过，见 `refs/claude-code-analysis/analysis/04c-skills-implementation.md:219`、`refs/claude-code-analysis/analysis/04c-skills-implementation.md:220`。
- **pi**：技能布局是 `<dir>/<skill-name>/SKILL.md`；发现规则是"目录含 SKILL.md 则不再向下递归，否则扫描子目录"，见 `refs/pi/packages/coding-agent/src/core/skills.ts:161`、`refs/pi/packages/coding-agent/src/core/skills.ts:168`、`refs/pi/packages/coding-agent/src/core/skills.ts:195`。frontmatter 的 `description` 必填且上限 1024 字符，见 `refs/pi/packages/coding-agent/src/core/skills.ts:13`、`refs/pi/packages/coding-agent/src/core/skills.ts:120`；名称校验只允许小写字母、数字、连字符，见 `refs/pi/packages/coding-agent/src/core/skills.ts:89`、`refs/pi/packages/coding-agent/src/core/skills.ts:96`。最关键的是渐进披露：启动时只把 name、description、path 加入系统提示，**不加入正文**，任务匹配时才读 `SKILL.md`，见 `refs/pi/packages/coding-agent/docs/skills.md:43`、`refs/pi/packages/coding-agent/docs/skills.md:45`；description 同时承担路由职责，见 `refs/pi/packages/coding-agent/docs/skills.md:37`。
- **grok-build**：技能发现优先级为 local、intermediate、repo、user、extra paths、server、bundled，同名高优先级覆盖低优先级，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:1`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:66`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:69`。配置含 `paths`、`ignore`、`disabled`、`server_skill_dirs`、`bundled_skill_dirs`，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:20`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:45`。不可信项目会跳过项目根与 workspace-user 覆盖层，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:81`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:93`。禁用技能仍留在清单但退出提示与调用，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:120`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:121`。正文注入只对已填充 body 的技能生效，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:612`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:632`；description 缺失时可从正文回退，见 `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:973`、`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:931`。grok 是否对摘要注入设显式 token 预算未在所读文件核实到 [unverified]（已读上述注入函数，只见正文拼装）。
- **deepseek-harness**：技能通过 `skill` 工具注入，且文档转换工具在成功加载 Office 技能后才向模型声明，见 `refs/deepseek-harness/docs/tool-catalog.md:28`、`refs/deepseek-harness/docs/tool-catalog.md:43`。这说明技能可以驱动工具集变化；在 wonderful 中这类变化必须走 #0205 的 prefix digest，而不是就地改前缀。

小结：pi 的"摘要先行、正文后读"是最省 token 的披露模型；cca 提供来源标注、权限与去重；grok 提供覆盖优先级与不可信项目门控。我们要复用这些机制，但禁止把技能正文塞进冻结前缀，并把覆盖规则写成可测契约。

## 3. wonderful 的 SOTA 设计

- `SkillSource` 发现三个根：用户 `~/.wf/skills`、项目 `.wf/skills`（从 cwd 向上到 git root）、内置 `builtin://skills`。优先级 builtin < user < project；同名覆盖时保留 `source` 与原始 digest。
- frontmatter 必需 `name`（`[a-z0-9-]+`）、`description`（≤1024 字符）、`when`（触发条件文本）；缺 `description` 允许从正文首段回退一次并记录 warning，缺 `when` 返回 `WF4104`。
- 摘要结构 `SkillSummary { name, description, when, path, sha256 }` 注入 #0205 的 **Dynamic** 段；预算 `max_skill_summaries`（默认 16）与 `max_summary_tokens`（默认 2048）超限返回 `WF4105`，绝不截断到一半产生不可路由文本。
- 正文仅在模型显式调用 `skill:<name>` 或用户 `/skill:<name>` 时加载；加载后通过 #0301 的统一出口 shaping，再作为 user 消息注入。技能正文不进入冻结前缀。
- 覆盖限制：用户/项目模板可以覆盖摘要渲染模板，但必须保留 `{{WF_SESSION_HINT}}` 与 `{{WF_TOOL_SCHEMAS}}` 占位符（#0205），否则 `WF4106`；不能删除技能摘要段本身。
- v1 不支持 cca 风格的 `!`command`` 内嵌 Shell：技能是数据，不是脚本；如需执行必须升级为显式工具调用并经过 #0501/#0502。
- **更强点**：pi 依赖模型自觉读取正文；wonderful 把"摘要预算 + 正文按需 + 覆盖不破坏占位符"做成 L1/L7 可测不变量，且用 sha256 让 replay 能验证加载的是同一版技能。

## 4. 接口与契约

```go
// wfcontext/skills.go (sketch)
type SkillFrontmatter struct {
	Name         string
	Description  string
	When         string
	AllowedTools []string
}

type SkillSummary struct {
	Name        string
	Description string
	When        string
	Path        string
	Sha256      [32]byte
}

type SkillBody struct {
	Summary  SkillSummary
	Markdown string
}

// SkillSource is goroutine-safe.
type SkillSource interface {
	Discover(ctx context.Context, cwd, gitRoot string) ([]SkillSummary, error) // WF4104
	Load(ctx context.Context, name string) (SkillBody, error)                   // WF4105
	RenderSummaries(ctx context.Context, skills []SkillSummary) (string, error) // WF4106
}
```

```toml
[plugins.skills.md]
enable = true
roots = ["~/.wf/skills", ".wf/skills", "builtin://skills"]
stop_at_git_root = true
max_skill_summaries = 16
max_summary_tokens = 2048
required_placeholders = ["{{WF_SESSION_HINT}}", "{{WF_TOOL_SCHEMAS}}"]

[plugins.skills.md.overrides]
"project:review" = "project:.wf/skills/review/SKILL.md"
```

不变量：同一 skill set 的摘要字节稳定且计入 Dynamic 段；正文只通过 `load()` 进入上下文；覆盖后的模板仍包含全部 `required_placeholders`；`SkillSummary.sha256` 等于 `SKILL.md` 原始字节的 SHA-256。

## 5. 验证方法

L1 检查 frontmatter 解析、名称校验、摘要预算与占位符保留；L2 用 `SkillSource` conformance 覆盖三来源优先级与缺字段行为；L3 在 fake provider 脚本中验证"第一轮只有摘要、调用后出现正文"；L5 golden 固定摘要渲染字节；L7 对随机 frontmatter 组合断言摘要永不超预算；L8 统计技能目录 token 开销并与 pi 的布局对比。所有错误断言稳定码 `WF4104`/`WF4105`/`WF4106`，不得静默丢弃技能。

## 6. 测试方案

- L1：`test_skill_frontmatter_name_description_when_required`、`test_skill_description_fallback_from_body`、`test_skill_override_keeps_required_placeholders`。
- L2：`test_skill_source_conformance_discovery_precedence`。
- L3：`test_skill_summary_in_dynamic_segment_only`、`test_skill_body_injected_on_demand`、`test_skill_budget_overflow_wf4105`。
- L4：`test_binary_skill_invocation_roundtrip`。
- L5：`test_golden_skill_summary_rendering`。
- L6：`test_skill_missing_when_wf4104`、`test_skill_unreadable_file_wf4104`。
- L7：`proptest_skill_summary_never_exceeds_budget`。
- L8：`bench_skill_catalog_token_overhead`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-206-01 | 三个根均能发现 SKILL.md，项目扫描止于 git root，同名按 builtin < user < project 覆盖 | `TestDiscoveryPrecedenceAndGitRoot` | ✅ |
| AC-206-02 | frontmatter 缺 `name`/`description`/`when` 时按规则回退或返回 `WF4104` | `TestFrontmatterRules` | ✅ |
| AC-206-03 | 首轮请求只包含 name/description/when/path 摘要，无技能正文 | `TestSummaryOnlyInDynamicSegment`、`TestSkillSummaryThenBodyOnDemand` | ✅ |
| AC-206-04 | 显式调用后正文进入 user 消息，且字节与 `sha256` 对应的 SKILL.md 一致 | `TestBodyOnDemandMatchesDigest`、`TestSkillSummaryThenBodyOnDemand` | ✅ |
| AC-206-05 | 摘要数量/token 超预算返回 `WF4105`，不产生半截摘要 | `TestBudgetOverflow` | ✅ |
| AC-206-06 | 用户/项目覆盖保留 #0205 必需占位符，否则 `WF4106` | `TestOverrideKeepsRequiredPlaceholders` | ✅ |
| AC-206-07 | 随机 frontmatter 组合下摘要预算不超限 | `TestRandomCatalogsNeverExceedBudget` | ✅ |
| AC-206-08 | 技能摘要 token 开销 ≤ 参考基线并落盘 benchmark | `BenchmarkSkillCatalog` + `benchmarks/results/2026-12-21-skills.json`（无参考基线：BF-0206-REF） | ⬜ |

### 实现差异（deltas from spec）

1. **摘要段是 #0205 的 Dynamic 段**（order 1020）：技能集合变化只改动态上下文，`messages[0]` 不变。
2. **内置技能是编译期 Go 常量**（`builtin://<name>`），与“插件内建”的哲学一致；用户/项目目录按 builtin < user < project 覆盖。
3. **`load_skill` 返回正文作为工具结果**：模型在下一轮请求里看到它，`messages[0]` 仍是冻结前缀；issue 里说的“user 消息”由工具结果消息承担。
4. **`stop_at_git_root` 改为 `project_root_scope = "git-root" | "filesystem"`**：TOML 的 bool 无法区分“未设置”和“false”。
5. **description 缺失/过长只记 warning**：从正文首段回退、按 1024 字符截断；只有缺 `when` 或名字非法才是 `WF4104`。
6. **摘要模板整体渲染一次**；`{{WF_SESSION_HINT}}`/`{{WF_TOOL_SCHEMAS}}` 只校验存在（由各自的段展开），`WF_SKILLS` 才是技能清单。
7. 错误码用 WF4104/4105/4106（与事件总线的 WF4101–4103 不冲突）。

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D3 上下文管理 | pi 的渐进披露靠文档约定，无预算断言（`refs/pi/packages/coding-agent/docs/skills.md:43`）；cca 的 `paths` 条件触发依赖运行时 hook（`refs/claude-code-analysis/analysis/04c-skills-implementation.md:98`） | 摘要预算、正文按需、占位符保留均为可测 AC |
| D5.3 token 开销 | grok 注入已加载 body（`refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:612`） | 默认只注入摘要，正文按需；开销公开测量 |

技能是"上下文预算"的典型压力源；把它的披露策略写成契约，D3 才能不靠人工节制而保持绿。

## 9. 溯源

- `refs/claude-code-analysis/analysis/04c-skills-implementation.md:20` — 三种技能来源。
- `refs/claude-code-analysis/analysis/04c-skills-implementation.md:60` — 并行发现与 realpath 去重。
- `refs/claude-code-analysis/analysis/04c-skills-implementation.md:82` — frontmatter 字段集合。
- `refs/claude-code-analysis/analysis/04c-skills-implementation.md:219` — 内嵌 Shell 的权限与来源门槛。
- `refs/pi/packages/coding-agent/src/core/skills.ts:161` — SKILL.md 发现规则。
- `refs/pi/packages/coding-agent/src/core/skills.ts:120` — description 必填与长度上限。
- `refs/pi/packages/coding-agent/docs/skills.md:43` — 启动只注入 name/description/path。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:66` — 覆盖优先级与不可信项目门控。
- `refs/grok-build/crates/codegen/xai-grok-agent/src/prompt/skills.rs:612` — 正文注入函数。
- `refs/deepseek-harness/docs/tool-catalog.md:28` — 技能驱动工具声明变化。
- [unverified] — grok 是否设显式摘要 token 预算：已读注入函数未见预算字段，未作断言。

## 10. 风险与回滚

最大风险是摘要过短导致模型不调用技能：要求 `when` 显式描述触发场景，并在 L3 用脚本化任务测召回。第二风险是覆盖后模板缺占位符破坏 #0205 前缀：由 `WF4106` 在启动时拦下。回滚：禁用 `skills.md` 插件，系统退化为无技能摘要的 #0205 装配，技能目录文件保留不动。后续项：若引入 `paths` 条件触发（cca 风格），必须把触发结果放到 Dynamic 段并重新跑 AC-205-01。
