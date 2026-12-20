# 0001 — core.registry: plugin registry & link-time lifecycle

| 字段 | 值 |
|---|---|
| ID | 0001 |
| 插件 id | `core.registry` |
| 插件类型 (PluginKind) | Kernel（不属于任何能力 trait；承载 inventory、依赖解算与生命周期调度） |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | proposed |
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
  session store、tool registry、compactor）也是 `impl Plugin`，同时不把第三方热路径代码放进二进制。

目标：`core.registry` 定义 `PluginMeta` / `PluginKind` / 能力 trait 集合，通过 link-time inventory
收集所有 `impl Plugin`，启动时 收集→解析 enabled 集→校验依赖/能力冲突→按序 `init`；
任何未知 id、缺失依赖、能力冲突都是 `WF1xxx` 硬错误并带修复建议；提供
`wf plugins list|graph --json|diff`；每类能力 trait 附一致性测试套件。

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
  不是能力 trait 注册表。结论：pi 的 `TelemetryContext` 之类对象是显式传参而不是全局服务定位，
  这对我们"能力通过 `PluginCtx` 显式注入"的设计是正面佐证（见 0003）。
- **claude-code-analysis**：Claude Code 闭源，只有 hooks/MCP/skills/subagents 等声明式扩展面，
  没有可替换 agent loop 的注册表（`docs/007-references.md` 的定位），不在本 issue 的证据范围内。

小结：DSH 证明了"所有能力都能是插件"在工程上可行、且依赖顺序可以由服务需求表达；但它用运行期字符串
key 与"任意第三方包"换来可替换性，代价是依赖缺失变成等待、配置带执行语义、供应链不受控。
Grok Build 证明了"闭源内部插件 + 信任清单"能治理扩展面，但代价是不可替换、加载来自磁盘目录。
我们取 DSH 的"服务/trait 即 seam"，取其 `inject` 语义但改为编译期可见的 `PluginMeta.requires`，
并把"缺失"从等待改成 `WF1xxx` 硬错误；把 Grok 的"可关/信任"升级为"enabled/disabled + 能力掩码"。

## 3. wonderful 的 SOTA 设计 (Design)

**模型（`wf-core::plugin`）。** 三个描述符 + 两个 trait：

- `PluginId(&'static str)`：`kind.name` 形式，如 `core.config`、`engine.default`、`tool.shell`。
- `PluginKind` 枚举（固定、带版本）：`TurnEngine | Provider | SessionStore | Tool | ContextEngine | MemoryStore |
  Hook | Sandbox | ApprovalPolicy | McpClient | TelemetrySink | SecretRedactor | SkillSource | RewindStore |
  SubagentRuntime | WorkflowEngine | Scheduler | Interop | Kernel`。每个 kind 对应一个对象安全的能力 trait
  （`dyn TurnEngine`、`dyn Provider`…），`Kernel` 只给 `core.*` 用。
- `PluginMeta { id, version: semver::Version, kind, requires: &'static [PluginId], features: CapabilityMask,
  abi: u32 }`。`features` 是 `bitflags`：`FS_READ | FS_WRITE | NET_EGRESS | PROC_SPAWN | SECRETS | REMOTE_MODEL`；
  `abi` 必须等于 `PLUGIN_ABI = 1`（`docs/003-plugin-abi.md`），不等即 `WF1005`。
- `trait Plugin: Send + Sync + 'static { fn meta(&self) -> &PluginMeta; fn init(&mut self, cx: &PluginCtx) -> Result<()>; fn shutdown(&mut self) {} }`
  以及各能力 trait；能力插件是"一个 `impl Plugin` + 一个 `impl <Capability>`"，通过
  `cx.provide::<dyn Capability>(value)` 把实现挂到本次运行上下文上。插件之间不互相 `use`，只通过
  `PluginCtx` 拿到 `requires` 声明的那些能力——这是 `docs/002-architecture.md` "能力插件不 import engine"的编码化。

**注册：唯一 link-time inventory。**

```rust
inventory::collect!(PluginRegistration);
pub struct PluginRegistration { pub meta: fn() -> PluginMeta, pub new: fn() -> Box<dyn Plugin> }
// 每个插件模块 return 一次：
inventory::submit! {
    PluginRegistration::new("tool.shell", shell_meta, || Box::new(ShellTool::default()))
}
```

`inventory`（crates.io `inventory 0.3.x`，见 §9）用链接器保留的构造器区间收集项，**不加载磁盘、不解析配置、
无运行时 eval**。货架本身在 build 时按 `feature = "plugin-<kind>-<name>"` 裁剪：未编入的插件不在 inventory 里，
启动时被要求启用则命中 `WF1005`（不可用）而非 `WF1001`（与"存在但 disabled"区分，后者是合法状态）。

**启动状态机**（`Registry::resolve(enabled_config) -> Result<ResolvedGraph, RegistryError>`）：

```
collect() ──► sort by id（确定性）──► for each enabled id: 存在? abi? ──► has(dep)?
  ──► capability_conflict?（如两个 Provider 同时 enabled 且无 default 声明）
  ──► topo_sort（Kahn，同层按 id 排序）──► for id in order: init(cx)?
  ──► freeze graph ──► 写入 session header（id+version+abi 列表）
```

- 未知 id：`WF1001 unknown_plugin(id)`，附 `did you mean …` 与 `wf plugins list` 提示。
- 缺依赖：`WF1002 missing_dependency(id, requires, hint)`；可选依赖必须显式写 `requires_optional` 且为空时降级，不静默。
- 能力冲突：`WF1003 capability_conflict(id_a, id_b, feature)`（例：两个 `Sandbox` 且都声明 `PROC_SPAWN` 却没设 `default`）。
- 环：`WF1004 dependency_cycle(cycle_ids)`。
- 未编入/abi 不符：`WF1005 unavailable_plugin(id, reason)` / `WF1005 plugin_abi_mismatch`。
- `init` 失败：`WF1006 plugin_init_failed(id, cause)`，回滚已 `init` 的插件（逆序 `shutdown`）。
全部 `WF1xxx`（config/kernel 类别，`docs/002-architecture.md:100`），并且每条错误是 "typed + actionable + docs anchor"。

**能力 gating。** `PluginCtx` 只在外面暴露 `sandbox` / `approval` 两个 handle 给工具用；插件不能"顺手"取得
它未在 `features` 里声明的东西：`cx.fs_write()`、`cx.net()` 等都在 `CapabilityHandle` 边界检查 `meta.features`，
未声明即 `WF1007 capability_denied(id, feature)`。这样 `approval.policy`/`sandbox`（0501/0502）做策略时读的是
声明而不是约定。

**"无特权核心"为什么不幻觉。** 核心只有"契约 + 保证"：`wf-core` 定义 trait、事件、消息不变量、配置 schema、
错误码、取消令牌、能力 handle（`docs/002-architecture.md`），它不做任何能力。全局不变量不依赖"某个固定实现"：
1）每类 trait 带 conformance 套件（`docs/003-plugin-abi.md` 的 §Conformance 一节），任何 `impl` 不通过就不算插件；
2）`ResolvedGraph` 冻结后不可变，插件只能在 `init` 时注册，之后没有"改图"路径；
3）关键顺序（`requires` 拓扑序、能力注册表、事件订阅）都由 `wf-core` 计算，插件只声明、不调度。
所以"可替换"是"同一个 trait 的另一个通过 conformance 的实现"，"可审计"是"一个编译期内集合 + 启动时冻结的图"，
二者不矛盾。

**CLI。**
- `wf plugins list [--json]`：编译进 inventory 的全集：`id, version, kind, requires, features, state ∈ {available, not-built}`。
- `wf plugins graph --json`：给定 config 解析出的冻结图：`{nodes:[{id,version,kind,requires,features}], edges:[{from,to}], presets:[…], schema:"wf.plugins.v1"}`；
  无 config 时读当前目录的发现结果。**这是 D7.2 "第一个 token 之前完全确定运行"的载体**：同一 binary + 同一 config ⇒ 字节相同的 graph。
- `wf plugins diff <config-a> <config-b>`：对比两张 enabled 图（新增/移除/版本/order 变化），不启动 runtime。
- `wf plugins check <config>`：只做 resolve，不 `init`；退出码 0/1，错误以 `WF1xxx` 打印。

**并发。** `ResolvedGraph` 是 `Arc` 不可变；每个能力 trait 对象是 `Arc<dyn Capability>` 存在 `PluginCtx` 的
`HashMap<(PluginKind, &'static str), Arc<dyn Any + Send + Sync>>`，读取无锁。`init` 串行（按拓扑序），
`shutdown` 串行逆序。这与 DSH "注册是可逆 effect 并需 teardown unwind"（`refs/deepseek-harness/docs/cordis-primer.md:13`）
对应，但我们的 disposer 是静态 `shutdown()`、无 HMR（DSH 的 HMR 会改变运行中图，与我们的确定性目标冲突）。

## 4. 接口与契约 (Interface & contracts)

```rust
// wf-core::plugin
pub struct PluginId(pub &'static str);
pub const PLUGIN_ABI: u32 = 1;

pub struct CapabilityMask(u16); // bitflags: FS_READ FS_WRITE NET_EGRESS PROC_SPAWN SECRETS

pub trait Plugin: Send + Sync + 'static {
    fn meta(&self) -> &PluginMeta;
    fn init(&mut self, cx: &mut PluginCtx) -> Result<(), PluginError>;
    fn shutdown(&mut self) {}
}

pub trait TurnEngine: Send + Sync { async fn run_turn(&self, cx: &TurnCtx) -> TurnOutcome; }
pub trait Provider: Send + Sync { fn stream(&self, req: Request) -> BoxStream<'static, Result<Delta>>; }
pub trait SessionStore: Send + Sync { fn append(&self, ev: SessionEvent) -> Result<Seq>; fn replay(&self, from: Seq) -> Result<Projection>; }
// … Tool / ContextEngine / MemoryStore / Hook / Sandbox / ApprovalPolicy / McpClient / TelemetrySink / …

pub struct ResolvedGraph { /* frozen: nodes sorted by (topo layer, id) */ }
impl ResolvedGraph {
    pub fn from_config(cfg: &EnabledPlugins) -> Result<Self, RegistryError>;
    pub fn manifest(&self) -> GraphManifest; // for `--json` and the session header
    pub fn instantiate(self) -> Result<Running, RegistryError>; // init in order; rollback on error
}
```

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
1. **确定性**：`ResolvedGraph::manifest()` 对同一 `EnabledPlugins` 的两次解析字节相同（节点按 `(layer,id)` 排序，edge 排序）。
2. **闭集**：enabled 集里每个 id 都必须存在于 inventory 或 `presets` 的已编译表；否则 `WF1001`。
3. **全或无**：`instantiate` 要么全部 `init` 成功，要么逆序回滚所有已 init 者（含 `shutdown()`）并返回 `WF1006`。
4. **依赖闭包**：每个 enabled 节点的 `requires` 全部 enabled；`requires_optional` 可以缺，但记录进 manifest `missing_optional[]`。
5. **能力声明即权限**：未在 `features` 声明的 `cx.fs_write()/cx.net()/cx.secret()` 调用返回 `WF1007`。
6. **abi 版本**：`meta.abi != PLUGIN_ABI` 时 `WF1005`；`GraphManifest` 写明 `abi`。
7. **session header 记录**：每条 session 的 header 存 `GraphManifest`（id+version+abi）；replay 时若二进制不能复现同一 graph，`WF7xxx`（0105）。

## 5. 验证方法 (Verification)

要证明的：G1 inventory 覆盖完整、G2 依赖/冲突/环/未知 id 全部硬失败、G3 图确定性、G4 未声明能力不能获得、
G5 init 失败有回滚、G6 每类能力 trait 的 conformance 可跑。全部用 `cargo test`（L1/L2）+ 二进制 e2e（L4）：

- 用测试专用的 inventory 注册假插件（`#[cfg(test)]` 内 `inventory::submit!`），构造 `A→B→C` 依赖链、
  缺依赖、未知 id、两 Provider 冲突、环、abi 不符、特征越权等夹具，断言错误码与提示。
- `ResolvedGraph::manifest()` 序列化两次、以及打乱 `enable` 数组顺序后比较字节相等。
- `instantiate` 失败路径用 `Drop` 探针插件断言已 init 的插件都收到 `shutdown`。
- conformance suite 的低阶入口 `conformance::turn_engine(&impl TurnEngine)` 等作为泛型函数提供给后续 issue。

## 6. 测试方案 (Test plan)

按层列（`crates/wf-core/tests/registry_*.rs`、`crates/wf-testkit`）：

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
- `registry::tests::graph_freezes_before_first_token`（启动后首个事件前 manifest 已固定）

**L4 二进制 e2e**（`assert_cmd`，对 `wf` stub）
- `plugins_cli::tests::list_json_lists_all_builtins`
- `plugins_cli::tests::graph_json_matches_fixture`（golden `testdata/plugins/graph-coding.json`）
- `plugins_cli::tests::unknown_enabled_is_exit_1_with_wf1001`
- `plugins_cli::tests::missing_dependency_is_wf1002_and_suggests`
- `plugins_cli::tests::diff_reports_added_and_removed`

**L6 故障注入**
- `registry::tests::init_failure_rolls_back_in_reverse_order`
- `registry::tests::plugin_panic_in_init_is_caught_as_wf1006`（`catch_unwind` 边界）

**L7 属性测试**（proptest）
- `registry::prop::every_resolved_graph_is_topo_valid`
- `registry::prop::manifest_is_order_independent`

**L8 基准**（后续 1002 复用）
- `registry::bench::cold_start_collect_and_resolve`（目标 < 5 ms，计入 D5.1 的 100 ms 预算）

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 任意未在 inventory/已编译 preset 表中的 enabled id，`ResolvedGraph::from_config` 返回 `RegistryError::UnknownPlugin(..)` 且 `wf plugins check` 退出码 1、stderr 含 `WF1001` | `plugins_cli::tests::unknown_enabled_is_exit_1_with_wf1001` | ⬜ |
| AC-2 | 任一 enabled 插件的 `requires` 未全部 enabled 时返回 `WF1002` 且消息列出缺失 id 与 `wf plugins list` 提示；`requires_optional` 缺失不报错并出现在 manifest `missing_optional` | `registry::tests::missing_dependency_is_wf1002_and_suggests` | ⬜ |
| AC-3 | `ResolvedGraph::manifest()` 与 `wf plugins graph --json` 对同一 config 字节相等（与 golden 文件比较），与 `enable` 数组顺序无关 | `plugins_cli::tests::graph_json_matches_fixture` + `registry::prop::manifest_is_order_independent` | ⬜ |
| AC-4 | 启动 `instantiate` 前 `manifest` 已冻结且 session header 写入 `GraphManifest`；replay 时 graph 不可复现返回 `WF7xxx` | `registry::tests::graph_freezes_before_first_token` + `session::tests::replay_refuses_unreproducible_graph` | ⬜ |
| AC-5 | `features` 未声明 `FS_WRITE` 的插件调用 `cx.fs_write()` 返回 `WF1007`，不产生任何文件系统写；`PROC_SPAWN` 同理 | `registry::tests::capability_mask_denies_undeclared_feature` | ⬜ |
| AC-6 | 第 k 个插件 `init` 失败时，前 k−1 个插件的 `shutdown` 按逆序各被调用一次，其余无调用，最终错误为 `WF1006` | `registry::tests::init_failure_rolls_back_in_reverse_order` | ⬜ |
| AC-7 | 依赖环返回 `WF1004` 且 `cycle` 列出环上 id；`abi != PLUGIN_ABI` 返回 `WF1005` | `registry::tests::dependency_cycle_is_wf1004` + `registry::tests::conformance_requires_abi_match` | ⬜ |
| AC-8 | `wf plugins list --json` 列出 inventory 中每个 builtin 的 `id/version/kind/requires/features`，隐藏的 `#[cfg(test)]` 假插件不出现在 release 构建 | `plugins_cli::tests::list_json_lists_all_builtins` | ⬜ |
| AC-9 | 每类能力 trait 的 conformance 套件在本仓库至少被一个 mock 实现跑通（`cargo test -p wf-core conformance` 全绿） | `registry::tests::conformance_requires_abi_match`（跑全部 suite） | ⬜ |
| AC-10 | `wf plugins diff a.toml b.toml` 输出 added/removed/changed 三类且退出码 0；当两图相等时输出为空 | `plugins_cli::tests::diff_reports_added_and_removed` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对照 `docs/006-sota-scorecard.md` 的 D6.5、D7.1、D7.2：

| 维度 | DSH/Cordis | Grok Build | pi | wonderful |
|---|---|---|---|---|
| D6.5 热路径无第三方代码 | 第三方包即插件（`architecture.md:17`） | 不可替换但闭源同步（`CONTRIBUTING.md:3`） | 无注册表 | 全部 `impl Plugin` 编译进二进制、无动态加载（`docs/003-plugin-abi.md` Anti-goals） |
| D7.1 每个能力可关、未知即硬错 | 缺依赖进入 `PENDING` 等待（`fiber.ts:172`） | `[plugins] disabled/enabled` 但无依赖校验 | — | `WF1001/WF1002/WF1003/WF1004` 启动硬失败 |
| D7.2 首个 token 前完全确定运行 | `--dump-config` 打印的是组合树；HMR 可随时改图（`architecture.md:25`） | 运行期从磁盘 `paths` 发现插件 | — | 冻结 `GraphManifest`，随 config 字节确定，并写入 session header |

更强之处在于：DSH 的 `inject` 依赖用字符串+运行期查找，我们的 `requires` 是 `'static` 声明且校验在图解算期完成，
因此"可替换"不再削弱确定性；同时因为注册是 link-time inventory 而不是文件扫描，`wf plugins graph --json`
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
- https://crates.io/api/v1/crates/inventory — `inventory 0.3.27` "Typed distributed plugin registration"
- `docs/003-plugin-abi.md`、`docs/002-architecture.md`、`docs/001-design-philosophy.md`（本仓）
- `[unverified]` — `issues/index.md` 指向 "pi `core/config.ts`"；实际路径 `refs/pi/packages/coding-agent/src/core/config.ts` 不存在（已 `test -f` 失败），`refs/pi/packages/coding-agent/src/config.ts` 存在但内容是安装方式/路径工具，不是通用插件注册表。因此本 issue 未在 pi 中找到可对标的注册表实现。
- `[unverified]` — `issues/index.md` 与 0002 的 "dsh `docs/module-graph.md`"：`refs/deepseek-harness/docs/module-graph.md` 不存在；本次未核实到该文件，相关"模块图"证据改用 `refs/deepseek-harness/docs/capability-seams.md:1` 的生成图（生成器 `scripts/gen-doc-graphs.ts`，见同文件 `:1`–`:2`）（见 0002）。

## 10. 风险与回滚 (Risks & rollback)

- **linker 未保留 inventory 区间**：`inventory` 依赖链接器的 section 保留（ELF/Mach-O 的 `.init_array` 语义）。
  若 release 的 `lto = "thin"` + `strip` 导致项被丢，`inventory_collects_without_io` 会在 CI 的 release 构建（L4）
  先失败。缓解：crate 级 `use inventory::collect` 强制被引用；`build.rs` 不需要；在 1001 的 release job 加
  `wf plugins list --json | jq 'length == N'` 断言。
- **`inventory` 与 `#[cfg(test)]` 假插件污染**：测试中的 `inventory::submit!` 会进入测试二进制而非 `wf`；
  用 `#[cfg(test)] mod fixtures` 约束，且 e2e 对 `wf` 二进制断言 `list` 只含真实 builtin。
- **回滚**：`core.registry` 是 kernel，用户不能 disable（不可 disable 的 `Kernel` kind）；但其失败只发生在启动
  且无任何副作用（不写 session）。若需要临时绕过某插件：在 config 里 `disable = ["…"]`；若某插件 `init` 总失败，
  删掉其 `enable` 或换 preset。没有运行期降级路径，因此不存在"回滚到一半运行"的状态。
- **遗留/后续**：插件配置 schema 与 `config catalog` 归 0002；`[plugins]` 的 preset 展开由 0002 在本段 schema 之上实现；
  能力 traits 的完整列表与 conformance 套件随各能力 issue 扩充（`docs/003-plugin-abi.md` 的 §Conformance 是入口）；
  HMR 明确不做（Anti-goal）。
