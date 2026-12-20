# 0001 — core.registry: plugin registry & package-init registry lifecycle

| 字段 | 值 |
|---|---|
| ID | 0001 |
| 插件 id | `core.registry` |
| 插件类型 (PluginKind) | Kernel（不属于任何能力 trait；承载 inventory、依赖解算与生命周期调度） |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | — |
| blocks | 0002, 0003, 0101, 0102, 0104 |
| labels | `area:kernel`, `type:plugin`, `priority:P0`, `status:proposed` |

## 1. 背景与目标 (Problem)

wonderful 的前提是"一切都是 plugin，但一切 plugin 都是内置的"（`docs/001-design-philosophy.md`）。
要把这句口号变成可核对的事实，启动路径上必须先有一个**唯一**的插件注册表：

- 可观察问题 1：如果启用的插件集合由配置文件/目录扫描自由决定，那么同一个 config + binary
  可能在不同机器上跑出不同的组件图，`wf plugins graph --json` 也就无从"在第一个 token 之前"
  完全确定这次运行（D7.2）。DeepSeek Harness 的 profile/bundle/patch 叠加正是这种图：
  一个运行中的 dsh 由 boot 时从有序层组合出的插件树构成，层"在一个空 entry list 上以固定顺序应用"
  （`refs/deepseek-harness/docs/architecture.md:25`），用户还需要自己装 out-of-tree 插件
  （`refs/deepseek-harness/docs/architecture.md:17`）。
- 可观察问题 2：一个配置里写了但二进制里不存在的插件 id、或依赖了一个没有启用的插件，
  不能"跳过继续跑"。DSH 的 Cordis 对缺失的 required service 是**等待**（fiber 进入 `PENDING`，
  见 `refs/deepseek-harness/vendor/cordis/src/fiber.ts:172`），在 profile 能装任意包的模型里，
  这等于把"这个插件到底装没装"失败推迟成了运行期静默挂起。我们要求启动期硬错误（`WF1xxx`）。
- 可观察问题 3：参考实现里"可扩展"与"可替换"大多止步于闭源/声明式扩展（hooks、skills、MCP）：
  Grok Build 只接受内部开发的代码，公开树"不接受外部 pull request"（`refs/grok-build/CONTRIBUTING.md:3`），
  其 "plugins" 是包含 skills/agents/hooks/MCP 配置的目录
  （`refs/grok-build/crates/codegen/xai-grok-pager/docs/hooks-and-plugins.md:49`），
  并不能替换 agent loop 或 tool registry。wonderful 要让**编排层本身**（turn engine、
  session store、tool registry、compactor）也是 `Plugin` 实现，同时不把第三方热路径代码放进二进制。

目标：`core.registry` 定义 `PluginMeta` / `PluginKind` / 能力 interface 集合，通过 package-level registry (init())
收集所有 `Plugin` 实现，启动时 收集→解析 enabled 集→校验依赖/能力冲突→按序 `init`；
任何未知 id、缺失依赖、能力冲突都是 `WF1xxx` 硬错误并带修复建议；提供
`wf plugins list|graph --json|diff`；每类能力 interface 附一致性测试套件。

## 2. 参考实现剖析 (How the references do it)

- **deepseek-harness**：Cordis "duck typing" 的插件对象实现 `Service`，或者带 `inject`/`apply(ctx)` 的函数
  （`refs/deepseek-harness/docs/cordis-primer.md:9`）；上下文是服务仓库，插件按 `ctx.<key>` 找服务，
  依赖用 `inject` 声明，"命名了所需服务的插件会等到这些服务存在"，所以加载顺序由服务需求表达
  （`refs/deepseek-harness/docs/cordis-primer.md:11`）。fiber 有 `PENDING` 状态表示在等 required services
  （`refs/deepseek-harness/vendor/cordis/src/fiber.ts:172`），"required injections must be available
  when a hook uses them"（`refs/deepseek-harness/vendor/cordis/src/fiber.ts:693`），注册以可逆 effect 形式
  安装，reload/teardown 时按序回滚（`refs/deepseek-harness/docs/cordis-primer.md:13`）。
  官方定位是"没有可打补丁的特权核心"——每个部分包括 model adapter、tool registry、session log、
  agent loop 都是插件（`refs/deepseek-harness/docs/architecture.md:9`、`:11`）。
  组合层是 profile→bundle→patch 的有序叠加与 boot 时组树（`refs/deepseek-harness/docs/architecture.md:17`、`:21`、`:25`），
  还有 `--dump-config` 之类的工具。坑：一，可替换性是"任意包"，所以供应链责任被下放给用户；
  二，依赖缺失退化为等待而不是失败；三，`inject` 是字符串 key + TS interface 擦除后的 duck typing，
  没有编译期检查；四，`cordis-plugin-include` 还会把 `!!js` 解析成表达式节点（`refs/deepseek-harness/docs/cordis-primer.md:39`），
  即配置本身带执行语义。
- **grok-build**：没有动态插件系统。Cordis 式可替换性不存在：crates 是 synced-from-monorepo 的内部代码，
  贡献被关闭（`refs/grok-build/CONTRIBUTING.md:3`、`:6`、`:19`），"plugins" 是配置化扩展面
  （skills/agents/hooks/MCP，`refs/grok-build/crates/codegen/xai-grok-pager/docs/hooks-and-plugins.md:49`），
  由 `[plugins]` 配置从 `paths` 发现并可按 `disabled`/`enabled` 关闭（`refs/grok-build/crates/codegen/xai-grok-workspace/src/plugins.rs:15`、`:19`、`:21`），
  且有 `$GROK_HOME/trusted-plugins` 信任列表（`refs/grok-build/crates/codegen/xai-grok-config/src/loader.rs:110`）。
  值得借鉴：闭源内部集 + 配置"启用/禁用" + 信任清单——但没有声明式依赖与能力冲突校验，
  rewrite 不了 turn engine/tool registry；且它的插件加载是运行期从磁盘目录发现（`paths`/`cli_plugin_dirs`），
  不满足我们"二进制即上限"的确定性。
- **pi**：未在本次核实的参考文件中找到通用插件注册表原型（`refs/pi/packages/coding-agent/src/core/config.ts`
  并不存在，见 §9 `[unverified]`）；其命名相近的 `extensions/` 是用户脚本目录
  （`refs/pi/packages/coding-agent/src/core/settings-manager.ts:195` 的 agentDir 同级），
  不是能力 interface 注册表。结论：pi 的 `TelemetryContext` 之类对象是显式传参而不是全局服务定位，
  这对我们"能力通过 `PluginCtx` 显式注入"的设计是正面佐证（见 0003）。
- **claude-code-analysis**：Claude Code 闭源，只有 hooks/MCP/skills/subagents 等声明式扩展面，
  没有可替换 agent loop 的注册表（`docs/007-references.md` 的定位），不在本 issue 的证据范围内。

小结：DSH 证明了"所有能力都能是插件"在工程上可行、且依赖顺序可以由服务需求表达；但它用运行期字符串
key 与"任意第三方包"换来可替换性，代价是依赖缺失变成等待、配置带执行语义、供应链不受控。
Grok Build 证明了"闭源内部插件 + 信任清单"能治理扩展面，但代价是不可替换、加载来自磁盘目录。
我们取 DSH 的"服务/interface 即 seam"，取其 `inject` 语义但改为编译期可见的 `PluginMeta.Requires`，
并把"缺失"从等待改成 `WF1xxx` 硬错误；把 Grok 的"可关/信任"升级为"enabled/disabled + 能力掩码"。

## 3. wonderful 的 SOTA 设计 (Design)

**模型（`wfcore/plugin`）。** 三个描述符 + 两个 interface：

- `PluginID`：`kind.name` 形式，如 `core.config`、`engine.default`、`tool.shell`（Go `type PluginID string`）。
- `PluginKind` 枚举（固定、带版本）：`TurnEngine | Provider | SessionStore | Tool | ContextEngine | MemoryStore |
  Hook | Sandbox | ApprovalPolicy | McpClient | TelemetrySink | SecretRedactor | SkillSource | RewindStore |
  SubagentRuntime | WorkflowEngine | Scheduler | Interop | Kernel`。每个 kind 对应一个 Go 能力 interface
  （`TurnEngine`、`Provider`…），`Kernel` 只给 `core.*` 用。
- `PluginMeta`：`ID PluginID`、`Version semver.Version`、`Kind PluginKind`、`Requires []PluginID`、
  `RequiresOptional []PluginID`、`Features CapabilityMask`、`ABI uint32`、`Default bool`（同 kind 多选时的默认真值）。`Features` 是位掩码：`FS_READ | FS_WRITE | NET_EGRESS | PROC_SPAWN | SECRETS | REMOTE_MODEL`；
  `ABI` 必须等于 `PLUGIN_ABI = 1`（`docs/003-plugin-abi.md`），不等即 `WF1005`。
- `type Plugin interface { Meta() PluginMeta; Init(cx *PluginCtx) error; Shutdown() }`
  以及各能力 interface；能力插件是"一个 `Plugin` 实现 + 一个 `<Capability>` 实现"，通过
  `cx.Provide(value)`（或 `wfcore.Provide[Capability](cx, value)`）把实现挂到本次运行上下文上。
  插件之间不互相 import，只通过 `PluginCtx` 拿到 `Requires` 声明的那些能力——这是
  `docs/002-architecture.md` "能力插件不 import engine"的编码化。

**注册：唯一 package-level registry (init())。**

```go
// sketch — wfcore/plugin.go
type PluginRegistration struct {
    Meta func() PluginMeta
    New  func() Plugin
}

// each plugin package registers itself once from init():
func init() {
    wfcore.Register(PluginRegistration{
        Meta: shellMeta,
        New:  func() Plugin { return &ShellTool{} },
    })
}
```

包级 registry（各插件包在 `init()` 调用 `wfcore.Register`，见 §9）只收集编译进二进制的注册项，**不加载磁盘、不解析配置、
无运行时 eval**。货架本身在构建时按 Go build tag（如 `plugin_tool_shell`）裁剪：未编入的插件不在 registry 里，
启动时被要求启用则命中 `WF1005`（不可用）而非 `WF1001`（与"存在但 disabled"区分，后者是合法状态）。

**启动状态机**（`Registry.Resolve(enabledConfig) (*ResolvedGraph, error)`）：

```
collect() ──► sort by id（确定性）──► for each enabled id: 存在? abi? ──► has(dep)?
  ──► capability_conflict?（如两个 Provider 同时 enabled 且无 default 声明）
  ──► topo_sort（Kahn，同层按 id 排序）──► for id in order: init(cx) → err?
  ──► freeze graph ──► 写入 session header（id+version+abi 列表）
```

- 未知 id：`WF1001 unknown_plugin(id)`，附 `did you mean …` 与 `wf plugins list` 提示。
- 缺依赖：`WF1002 missing_dependency(id, requires, hint)`；可选依赖必须显式写 `requires_optional` 且为空时降级，不静默。
- 能力冲突：`WF1003 capability_conflict(id_a, id_b, feature)`（例：两个 `Sandbox` 且都声明 `PROC_SPAWN` 却没设 `default`）。
- 环：`WF1004 dependency_cycle(cycle_ids)`。
- 未编入/abi 不符：`WF1005 unavailable_plugin(id, reason)` / `WF1005 plugin_abi_mismatch`。
- `init` 失败：`WF1006 plugin_init_failed(id, cause)`，回滚已 `init` 的插件（逆序 `Shutdown()`）。
全部 `WF1xxx`（config/kernel 类别，`docs/002-architecture.md:100`），并且每条错误是 "typed + actionable + docs anchor"。

**能力 gating。** `PluginCtx` 只在外面暴露 `sandbox` / `approval` 两个 handle 给工具用；插件不能"顺手"取得
它未在 `Features` 里声明的东西：`cx.FSWrite()`、`cx.Net()` 等都在 `CapabilityHandle` 边界检查 `Meta.Features`，
未声明即 `WF1007 capability_denied(id, feature)`。这样 `approval.policy`/`sandbox`（0501/0502）做策略时读的是
声明而不是约定。

**"无特权核心"为什么不幻觉。** 核心只有"契约 + 保证"：`wf-core` 定义 interface、事件、消息不变量、配置 schema、
错误码、取消令牌、能力 handle（`docs/002-architecture.md`），它不做任何能力。全局不变量不依赖"某个固定实现"：
1）每类 interface 带 conformance 套件（`docs/003-plugin-abi.md` 的 §Conformance 一节），任何实现不通过就不算插件；
2）`ResolvedGraph` 冻结后不可变，插件只能在 `init` 时注册，之后没有"改图"路径；
3）关键顺序（`requires` 拓扑序、能力注册表、事件订阅）都由 `wf-core` 计算，插件只声明、不调度。
所以"可替换"是"同一个 interface 的另一个通过 conformance 的实现"，"可审计"是"一个编译期内集合 + 启动时冻结的图"，
二者不矛盾。

**CLI。**
- `wf plugins list [--json]`：编译进 registry 的全集：`id, version, kind, requires, features, state ∈ {available, not-built}`。
- `wf plugins graph --json`：给定 config 解析出的冻结图：`{nodes:[{id,version,kind,requires,features}], edges:[{from,to}], presets:[…], schema:"wf.plugins.v1"}`；
  无 config 时读当前目录的发现结果。**这是 D7.2 "第一个 token 之前完全确定运行"的载体**：同一 binary + 同一 config ⇒ 字节相同的 graph。
- `wf plugins diff <config-a> <config-b>`：对比两张 enabled 图（新增/移除/版本/order 变化），不启动 runtime。
- `wf plugins check <config>`：只做 resolve，不 `init`；退出码 0/1，错误以 `WF1xxx` 打印。

**并发。** `ResolvedGraph` 构造后不可变（goroutine-safe，可被任意 goroutine 并发读）；每个能力 interface 实现是
goroutine-safe 的，按 `(PluginKind, name)` 存在 `PluginCtx` 的 `map[capKey]any` 里（启动期写、冻结后只读），
读取无锁。`init` 串行（按拓扑序），`shutdown` 串行逆序。这与 DSH "注册是可逆 effect 并需 teardown unwind"（`refs/deepseek-harness/docs/cordis-primer.md:13`）
对应，但我们的 disposer 是静态 `Shutdown()`、无 HMR（DSH 的 HMR 会改变运行中图，与我们的确定性目标冲突）。

## 4. 接口与契约 (Interface & contracts)

```go
// wfcore/plugin
type PluginID string

const PluginABI uint32 = 1

type CapabilityMask uint16 // bitmask: FS_READ FS_WRITE NET_EGRESS PROC_SPAWN SECRETS REMOTE_MODEL

type Plugin interface {
    Meta() PluginMeta
    Init(cx *PluginCtx) error
    Shutdown()
}

type TurnEngine interface {
    RunTurn(ctx context.Context, cx *TurnCtx) (*TurnOutcome, error)
}
type Provider interface {
    Stream(ctx context.Context, req *Request) (Stream, error) // Stream yields Delta / error
}
type SessionStore interface {
    Append(ev message.SessionEvent) (Seq, error)   // 0101 canonical types
    Replay(from Seq) (message.Projection, error)
}

// … Tool / ContextEngine / MemoryStore / Hook / Sandbox / ApprovalPolicy / McpClient / TelemetrySink / …

type ResolvedGraph struct{ /* frozen: nodes sorted by (topo layer, id) */ }

func NewResolvedGraph(cfg *EnabledPlugins) (*ResolvedGraph, error)
func (g *ResolvedGraph) Manifest() GraphManifest          // for `--json` and the session header
func (g *ResolvedGraph) Instantiate() (*Running, error)   // init in order; rollback on error
```

> 2026-12-20 0101 对齐：`SessionEvent` / `Projection` 已改用 0101 的 canonical message 类型（`internal/wfcore/message.SessionEvent` / `message.Projection`）。0001 原先的占位 `SessionEvent{Type string}` / `Projection struct{}` 已删除，不要再定义同名的平行类型；`TurnCtx`/`TurnOutcome`/`ToolResult` 等仍是 0001 的占位，待 0102/0103 落地时换成 canonical。

```toml
# config schema（本 issue 只定义 [plugins] 段；其它段归 0002/0602）
[plugins]
preset  = "coding"            # 可选：minimal | coding | ci | sdk（0002 定义其展开）
enable  = ["engine.default", "provider.openai-chat", "tool.shell", "tool.fs",
           "context.four-layer", "session.jsonl", "approval.ask", "sandbox.seatbelt"]
disable = ["tool.web"]        # 显式 off，即使 preset 会开
# 可选依赖：缺省必须 enabled，否则 WF1002；requires_optional 允许缺省
[plugins.options.tool.shell]
background   = true
# 插件自己的 config 由 PluginMeta 中的 schema 留给 0002 的 catalog 校验
```

不变量：
1. **确定性**：`ResolvedGraph.Manifest()` 对同一 `EnabledPlugins` 的两次解析字节相同（节点按 `(layer,id)` 排序，edge 排序）。
2. **闭集**：enabled 集里每个 id 都必须存在于 registry 或 `presets` 的已编译表；否则 `WF1001`。
3. **全或无**：`Instantiate` 要么全部 `init` 成功，要么逆序回滚所有已 init 者（含 `Shutdown()`）并返回 `WF1006`。
4. **依赖闭包**：每个 enabled 节点的 `Requires` 全部 enabled；`requires_optional` 可以缺，但记录进 manifest `missing_optional[]`。
5. **能力声明即权限**：未在 `Features` 声明的 `cx.FSWrite()/cx.Net()/cx.Secret()` 调用返回 `WF1007`。
6. **abi 版本**：`Meta.ABI != PLUGIN_ABI` 时 `WF1005`；`GraphManifest` 写明 `abi`。
7. **session header 记录**：每条 session 的 header 存 `GraphManifest`（id+version+abi）；replay 时若二进制不能复现同一 graph，`WF7xxx`（0105）。

## 5. 验证方法 (Verification)

要证明的：G1 registry 覆盖完整、G2 依赖/冲突/环/未知 id 全部硬失败、G3 图确定性、G4 未声明能力不能获得、
G5 init 失败有回滚、G6 每类能力 interface 的 conformance 可跑。全部用 `go test ./...`（L1/L2）+ 二进制 e2e（L4）：

- 用测试专用的 registry 注册假插件（`tests/` 的 helper 调用 `wfcore.Register`），构造 `A→B→C` 依赖链、
  缺依赖、未知 id、两 Provider 冲突、环、abi 不符、特征越权等夹具，断言错误码与提示。
- `ResolvedGraph.Manifest()` 序列化两次、以及打乱 `enable` 数组顺序后比较字节相等。
- `Instantiate` 失败路径用 `Shutdown` 探针插件断言已 init 的插件都收到 `Shutdown` 调用（Go 无析构器，回滚必须显式调用）。
- conformance suite 的低阶入口 `conformance.TurnEngine(t, impl)` 等作为带 `testing.T` 参数的泛型/接口参数函数提供给后续 issue。

## 6. 测试方案 (Test plan)

按层列（`tests/wfcore/registry_*_test.go`、`tests/wftestkit`）：

**L1 单元**
- `registry::tests::inventory_collects_without_io`
- `registry::tests::topo_sort_is_deterministic_on_ties`（同层按 id 稳定）
- `registry::tests::capability_mask_denies_undeclared_feature`
- `registry::tests::manifest_roundtrip_stable`

**L2 一致性（conformance 套件，后续 issue 的插件都必须跑）**
- `conformance::turn_engine::suite`、`conformance::provider::suite`、`conformance::session_store::suite`、
  `conformance::tool::suite`、`conformance::compactor::suite`（本 issue 落地框架与 `MockTurnEngine` 等参考实现）
- `registry::tests::conformance_requires_abi_match`

**L3 假 provider 集成**（配合 0103 的 fake SSE）
- `registry::tests::graph_freezes_before_first_token`（启动后首个事件前 `Manifest` 已固定）

**L4 二进制 e2e**（`os/exec` / `testscript`，对 `wf` stub）
- `plugins_cli::tests::list_json_lists_all_builtins`
- `plugins_cli::tests::graph_json_matches_fixture`（golden `testdata/plugins/graph-coding.json`）
- `plugins_cli::tests::unknown_enabled_is_exit_1_with_wf1001`
- `plugins_cli::tests::missing_dependency_is_wf1002_and_suggests`
- `plugins_cli::tests::diff_reports_added_and_removed`

**L6 故障注入**
- `registry::tests::init_failure_rolls_back_in_reverse_order`
- `registry::tests::plugin_panic_in_init_is_caught_as_wf1006`（`recover()` 边界：panic 不得逃逸）

**L7 属性测试**（`pgregory.net/rapid`）
- `registry::prop::every_resolved_graph_is_topo_valid`
- `registry::prop::manifest_is_order_independent`

**L8 基准**（后续 1002 复用）
- `registry::bench::cold_start_collect_and_resolve`（目标 < 5 ms，计入 D5.1 的 100 ms 预算）

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 任意未在 registry/已编译 preset 表中的 enabled id，`NewResolvedGraph` 返回 `WF1001` 错误（`unknown_plugin`）且 `wf plugins check` 退出码 1、stderr 含 `WF1001` | `plugins_cli::tests::unknown_enabled_is_exit_1_with_wf1001` | ✅ |
| AC-2 | 任一 enabled 插件的 `Requires` 未全部 enabled 时返回 `WF1002` 且消息列出缺失 id 与 `wf plugins list` 提示；`requires_optional` 缺失不报错并出现在 manifest `missing_optional` | `registry::tests::missing_dependency_is_wf1002_and_suggests` | ✅ |
| AC-3 | `ResolvedGraph.Manifest()` 与 `wf plugins graph --json` 对同一 config 字节相等（与 golden 文件比较），与 `enable` 数组顺序无关 | `plugins_cli::tests::graph_json_matches_fixture` + `registry::prop::manifest_is_order_independent` | ✅ |
| AC-4 | 启动 `Instantiate` 前 `Manifest` 已冻结且 session header 写入 `GraphManifest`；replay 时 graph 不可复现返回 `WF7xxx` | `registry::tests::graph_freezes_before_first_token` + `session::tests::replay_refuses_unreproducible_graph` | ✅ |
| AC-5 | `Features` 未声明 `FS_WRITE` 的插件调用 `cx.FSWrite()` 返回 `WF1007`，不产生任何文件系统写；`PROC_SPAWN` 同理 | `registry::tests::capability_mask_denies_undeclared_feature` | ✅ |
| AC-6 | 第 k 个插件 `init` 失败时，前 k−1 个插件的 `Shutdown` 按逆序各被调用一次，其余无调用，最终错误为 `WF1006` | `registry::tests::init_failure_rolls_back_in_reverse_order` | ✅ |
| AC-7 | 依赖环返回 `WF1004` 且 `cycle` 列出环上 id；`ABI != PLUGIN_ABI` 返回 `WF1005` | `registry::tests::dependency_cycle_is_wf1004` + `registry::tests::conformance_requires_abi_match` | ✅ |
| AC-8 | `wf plugins list --json` 列出 registry 中每个 builtin 的 `id/version/kind/requires/features`，隐藏的测试专用（`*_test.go` 的 `init()`）假插件不出现在 release 构建 | `plugins_cli::tests::list_json_lists_all_builtins` | ✅ |
| AC-9 | 每类能力 interface 的 conformance 套件在本仓库至少被一个 mock 实现跑通（`go test ./tests/wfcore -run TestConformance` 全绿） | `registry::tests::conformance_requires_abi_match`（跑全部 suite） | ✅ |
| AC-10 | `wf plugins diff a.toml b.toml` 输出 added/removed/changed 三类且退出码 0；当两图相等时输出为空 | `plugins_cli::tests::diff_reports_added_and_removed` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对照 `docs/006-sota-scorecard.md` 的 D6.5、D7.1、D7.2：

| 维度 | DSH/Cordis | Grok Build | pi | wonderful |
|---|---|---|---|---|
| D6.5 热路径无第三方代码 | 第三方包即插件（`architecture.md:17`） | 不可替换但闭源同步（`CONTRIBUTING.md:3`） | 无注册表 | 全部 `Plugin` 实现编译进二进制、无动态加载（`docs/003-plugin-abi.md` Anti-goals） |
| D7.1 每个能力可关、未知即硬错 | 缺依赖进入 `PENDING` 等待（`fiber.ts:172`） | `[plugins] disabled/enabled` 但无依赖校验 | — | `WF1001/WF1002/WF1003/WF1004` 启动硬失败 |
| D7.2 首个 token 前完全确定运行 | `--dump-config` 打印的是组合树；HMR 可随时改图（`architecture.md:25`） | 运行期从磁盘 `paths` 发现插件 | — | 冻结 `GraphManifest`，随 config 字节确定，并写入 session header |

更强之处在于：DSH 的 `inject` 依赖用字符串+运行期查找，我们的 `Requires` 是编译期静态声明（`PluginMeta.Requires`）且校验在图解算期完成，
因此"可替换"不再削弱确定性；同时因为注册是 package-level registry (init()) 而不是文件扫描，`wf plugins graph --json`
是二进制本身的一个纯函数，不依赖文件系统状态。

## 9. 溯源 (Sources & traceability)

- `refs/deepseek-harness/docs/architecture.md:9`、`:11` — 每个部分是插件、没有特权核心
- `refs/deepseek-harness/docs/architecture.md:17`、`:19`、`:21`、`:25` — profile/bundle/patch，out-of-tree 安装，层应用顺序
- `refs/deepseek-harness/docs/cordis-primer.md:9`、`:11`、`:13`、`:39` — `inject` 声明、服务需求决定顺序、可逆 effect、`!!js` 配置表达式
- `refs/deepseek-harness/vendor/cordis/src/fiber.ts:172`、`:693` — `PENDING` 等待 required services、hooks 使用前 required injections 必须可用
- `refs/deepseek-harness/docs/glossary.md:9` — seam 三角色（Service Definition/Provider/Consumer）与"abstract class 而非 TS interface"
- `refs/grok-build/CONTRIBUTING.md:3`、`:6`、`:19` — 不接受外部 PR；内部开发；无 CLA
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/hooks-and-plugins.md:49` — plugins 是 skills/agents/hooks/MCP 目录
- `refs/grok-build/crates/codegen/xai-grok-workspace/src/plugins.rs:15`、`:19`、`:21` — `[plugins]` 的 `paths/disabled/enabled` 与"disabled 仍被发现但不加载"
- `refs/grok-build/crates/codegen/xai-grok-config/src/loader.rs:110` — `trusted-plugins` 信任列表
- https://crates.io/api/v1/crates/inventory — `inventory 0.3.27` "Typed distributed plugin registration"（Rust 方案；Go 版无对应机制，改用 `wfcore` package-level registry）
- `docs/003-plugin-abi.md`、`docs/002-architecture.md`、`docs/001-design-philosophy.md`（本仓）
- `[unverified]` — `issues/index.md` 指向 "pi `core/config.ts`"；实际路径 `refs/pi/packages/coding-agent/src/core/config.ts` 不存在（已 `test -f` 失败），`refs/pi/packages/coding-agent/src/config.ts` 存在但内容是安装方式/路径工具，不是通用插件注册表。因此本 issue 未在 pi 中找到可对标的注册表实现。
- `[unverified]` — `issues/index.md` 与 0002 的 "dsh `docs/module-graph.md`"：`refs/deepseek-harness/docs/module-graph.md` 不存在；本次未核实到该文件，相关"模块图"证据改用 `refs/deepseek-harness/docs/capability-seams.md:1` 的生成图（生成器 `scripts/gen-doc-graphs.ts`，见同文件 `:1`–`:2`）（见 0002）。

## 10. 风险与回滚 (Risks & rollback)

- **插件包未链接进二进制**：Go 只有被 import 的包才会执行 `init()`。若某内置插件包没有被集中导入，其 `init()` 不会运行，
  registry 里就缺项，`inventory_collects_without_io` 会在 CI（L4）先失败。缓解：`cmd/wf` 通过 `internal/plugins/all`
  集中 blank import 所有内置插件包（见 `docs/003-plugin-abi.md`），并在 1001 的 release job 加
  `wf plugins list --json | jq 'length == N'` 断言；不依赖 linker flags。
- **测试假插件污染**：`tests/` 的 helper（调用 `wfcore.Register`）只进入测试二进制而非 `wf`；
  用 `tests/` 内的 fixture helper 约束，且 e2e 对 `wf` 二进制断言 `list` 只含真实 builtin。
- **回滚**：`core.registry` 是 kernel，用户不能 disable（不可 disable 的 `Kernel` kind）；但其失败只发生在启动
  且无任何副作用（不写 session）。若需要临时绕过某插件：在 config 里 `disable = ["…"]`；若某插件 `init` 总失败，
  删掉其 `enable` 或换 preset。没有运行期降级路径，因此不存在"回滚到一半运行"的状态。
- **遗留/后续**：插件配置 schema 与 `config catalog` 归 0002；`[plugins]` 的 preset 展开由 0002 在本段 schema 之上实现；
  能力 interfaces 的完整列表与 conformance 套件随各能力 issue 扩充（`docs/003-plugin-abi.md` 的 §Conformance 是入口）；
  HMR 明确不做（Anti-goal）。
