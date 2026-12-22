# 0602 — core.policy: 托管策略 / 项目信任 / 企业管控

| 字段 | 值 |
|---|---|
| ID | 0602 |
| 插件 id | `core.policy` |
| 插件类型 (PluginKind) | Pre-graph kernel stage（不是图节点：合并结果决定图里有哪些插件） |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | #0002 |
| blocks | — |
| labels | `area:governance`, `type:plugin`, `sota:D7.3` |

## 1. 背景与目标

配置有四个来源：env → user → project → managed。若项目级 `config.toml` 能覆盖系统级 `requirements.toml`，一次 `git clone` 就能关掉审批、沙箱、脱敏——「下次运行生效」的安全策略将形同虚设。企业用户还要求 MDM / golden image 友好：管理员下发的值必须赢过任何用户态覆盖，且远程设置的风险要有明确标注。

本 issue 交付 `core.policy`：系统级 `requirements.toml` 不可覆盖；项目首次运行需 trust 才加载项目资源；MDM/golden image 友好（OS 保护层 + fail-closed 校验）；远程 settings 标注来源与风险。注意记分卡的 issue 列有一处错位：`docs/006-sota-scorecard.md:95`（D7.3 config layering）写 `0601`，`docs/006-sota-scorecard.md:96`（D7.4 hooks）写 `0601/0602`；按本仓库分配，config layering 归本 issue 0602，hooks 归 #0601，本文据实说明而不改 scorecard。

## 2. 参考实现剖析

- **grok-build**：配置分层把 macOS MDM 作为独立源——`xai-grok-config/src/macos_managed.rs:1` 明写「macOS MDM managed-preferences layer」，合成源 label 是 `ai.x.grok:requirements_toml_base64`（`refs/grok-build/crates/codegen/xai-grok-config/src/macos_managed.rs:14`）；`xai-grok-config/src/lib.rs:10` 把它列为第 6 层「admin-forced, macOS only」。校验顺序里 MDM 被最后推入 deep-merge 并标 `is_system`，「安全决策像 root-owned 层一样信任它」（`refs/grok-build/crates/codegen/xai-grok-config/src/validation.rs:84`）；启动时统一校验 user/system/MDM 三层并 `exit on Err`（`refs/grok-build/crates/codegen/xai-grok-config/src/validation.rs:208`）。防篡改的真实边界是签名策略 + OS 保护层（root-owned `/etc/grok`、MDM），见 `refs/grok-build/crates/codegen/xai-grok-config/src/managed_cache.rs:5`。可借鉴：分层顺序、fail-closed、来源标注。
- **claude-code-analysis**：企业可通过远程 Statsig 开关或本地 `disableBypassPermissionsMode === 'disable'` 强制关闭 `bypassPermissions`，即使用户传 `--dangerously-skip-permissions` 也被忽略（`refs/claude-code-analysis/analysis/02-security-analysis.md:427`、`refs/claude-code-analysis/analysis/02-security-analysis.md:441`）。这说明「托管层必须能压过命令行」是真实需求。
- **pi**：项目信任在加载项目 settings/extensions 之前确认，文案明确「允许加载项目设置与资源、安装缺失包、执行项目扩展」（`refs/pi/packages/coding-agent/src/core/project-trust.ts:26`）；本机 pi-go 也把 project-trust 列为 TODO（`~/Code/pi-go/docs/16-sota-acceptance.md:185`，本地先验）。
- **deepseek-harness**：配置只含凭据引用名（`refs/deepseek-harness/packages/credentials/README.md:12`），说明「配置文本本身是低信任数据」——正好支持我们反对项目级覆盖安全键的立场。

小结：grok 给了 MDM 层与 fail-closed 校验的完整结构，cca 给了「托管压过 CLI」的强约束，pi 给了首次信任交互。我们合并为四层确定合流，并把每一层的来源写进 session 头供 replay 审计。

## 3. wonderful 的 SOTA 设计

`core.policy` 不是可随便替换的业务插件，而是注册表的约束插件：它在 `init()` 阶段（首次 token 之前）完成合流并冻结（`docs/003-plugin-abi.md:44`）。

1. **四层合流**：`env → user → project → managed`，后者胜。`requirements.toml` 只能来自系统/MDM 层；项目层出现同名键 → 启动失败 `WF6501`，不是 warning。MDM 源用合成 label，不拼文件路径（照 grok `validation.rs:84` 的 is_system 语义）。
2. **项目信任**：首次在含项目资源（`.wonderful/` hooks、settings、extensions）的目录运行时，必须 trust；未 trust 时这些资源不加载，且只开放只读工具。trust 决策按 canonical cwd 持久化，可用 `--trust-project` 覆盖但受托管层约束。
3. **MDM / golden image**：读取 OS 提供的强制值（macOS managed preferences；Linux 约定 root-owned `/etc/wonderful/requirements.toml`）；fail-closed 校验所有层，错误即退出（`WF6502`）。签名策略 + OS 保护层是防篡改边界，而非缓存文件。
4. **远程 settings 风险标注**：任何来自远端的键带 `source="remote"` + `risk=high` 标记并计入 `ConfigSource` 事件；审批/沙箱/脱敏相关键不允许 remote 源覆盖（对齐 cca 的 killswitch 思路，`02-security-analysis.md:441`）。
5. **可审计**：session 头记录四层来源与最终 graph（`docs/003-plugin-abi.md:92`）；`wf plugins diff <config>` 显示变更（`docs/003-plugin-abi.md:50`）。
6. **错误码**：`WF6500` schema 非法、`WF6501` 项目越权覆盖系统键、`WF6502` MDM 校验失败、`WF6503` 未 trust 即请求项目资源。

相对参考更强/更严：cca 的 killswitch 是「两个布尔开关」；grok 的 MDM 只在 macOS；我们把「托管不可覆盖」推广到所有平台与所有安全键，并在 replay 中固化来源。

## 4. 接口与契约

```go
// wf-core/policy (sketch)
type ConfigSource struct {
	Kind  ConfigSourceKind // Env | User | Project | Managed | Remote
	Label string           // set when Kind == Managed
	Risk  Risk             // set when Kind == Remote
}

type ConfigLayer struct {
	Source ConfigSource
	Value  TomlValue
}

type LayeredConfig struct {
	Merged     Config
	Provenance map[ConfigKey]ConfigSource
}

type Policy interface {
	Plugin
	Merge(ctx context.Context, layers []ConfigLayer) (*LayeredConfig, error)
	AssertTrusted(ctx context.Context, cwd string, resources []ProjectResource) error
	IsLocked(key ConfigKey, source ConfigSource) bool // pure predicate
}
```

```toml
# requirements.toml（系统/MDM 层，项目层不得覆盖）
[requirements]
plugin_abi = 1
lock = [
  "policy.approval_mode",
  "plugins.options.approval.mode",
  "plugins.options.sandbox.profile",
  "plugins.options.redact.enabled",
  "plugins.options.credentials.file.strict_mode",
]

# 被 lock 的键必须在这里给出托管值：键就是配置里的点路径，
# 加引号是为了让 TOML 把它当成一个字面键而不是嵌套表。
[requirements.values]
"policy.approval_mode" = "ask"
"plugins.options.approval.mode" = "ask"
"plugins.options.sandbox.profile" = "workspace"
"plugins.options.redact.enabled" = true
"plugins.options.credentials.file.strict_mode" = true
```

不变量：
1. `merged` 中任何 `lock` 键的来源必须是 `Managed`（或 `system`），否则 `WF6501`。
2. `assert_trusted` 失败时项目资源列表必须为空；只读工具仍可用。
3. `Remote` 源不能写 `lock` 键；写入即 `WF6501` 且记录 `ConfigSource` 事件。
4. 同一 config + 同一二进制 ⇒ `wf plugins graph --json` 输出固定（`docs/001-design-philosophy.md:92`）。

## 5. 验证方法

证明：（1）四层合流对任意键都遵循后者胜且 lock 键仅来自 managed；（2）未 trust 目录不加载项目 hooks；（3）MDM 校验失败时进程以稳定退出码退出且无 token 发出；（4）session 头中的来源可在 replay 中重现。L1 穷举合流，L4 用两种目录（已 trust/未 trust）跑真二进制，L6 注入恶意项目 config 覆盖 `approval.mode`、远程 settings 写 lock 键、MDM 值非法，L7 随机层组合验证单调性。

## 6. 测试方案

- **L1 单测**：`TestMergePrecedenceEnvUserProjectManaged`、`TestProjectCannotOverrideLockedKey`、`TestAuditableManagedHasNoPath`、`TestLockWithoutValueIsWF6500`、`TestMalformedRequirementsIsWF6500`。
- **L2 一致性**（`Policy` conformance）：`TestConformanceMergeIsDeterministic`（两次合并字节一致、临时文件 0600）、`TestConformanceUntrustedLoadsNoResources`、`TestConformanceRemoteCannotWriteLock`。
- **L3 假 provider 集成**：`TestPolicyWriteGuardBlocksWriters`（只读放行、写入 WF6503、trust 后无 guard）、`TestTrustingProjectLoadsResources`、`TestTrustedForceOverridesUntrusted`。
- **L4 二进制 e2e**：`TestE2EProjectOverrideExitsWF6501`（exit≠0、stderr 含 WF6501、provider 请求数为 0）、`TestE2EUntrustedProjectIsReadOnly`、`TestE2EMdmForcedValueWins`、`TestCLIFlagCannotDefeatManaged`。
- **L5 golden/replay**：`TestReplayConfigProvenanceInSessionHeader`（`wf.policy` 文档记录 locked 键与 managed provenance）。
- **L6 故障注入**：`TestMalformedRequirementsIsWF6500`（9 种坏形状）、`TestCLIFlagCannotDefeatManaged`、`TestPolicyCLIRejectsProjectOverride`。
- **L7 property**：`TestProptestLockedKeysOnlyManaged`（200 组随机层组合：要么 WF6501，要么 locked 键值来自 managed）。
- **L8 benchmark**：`BenchmarkMerge` 60.7 µs（目标 < 5 ms）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 四层合流对任意键满足后者胜；`lock` 键来源非 managed 即 `WF6501` 且无请求发出 | `TestMergePrecedenceEnvUserProjectManaged`、`TestProjectCannotOverrideLockedKey`、`TestE2EProjectOverrideExitsWF6501`、`TestProptestLockedKeysOnlyManaged` | ✅ |
| AC-02 | 未 trust 的项目目录不加载 hooks/extensions/settings，仅只读工具可用；首次 trust 后加载 | `TestConformanceUntrustedLoadsNoResources`、`TestE2EUntrustedProjectIsReadOnly`、`TestPolicyWriteGuardBlocksWriters`、`TestTrustingProjectLoadsResources` | ✅ |
| AC-03 | MDM/系统强制值压过 env、CLI 与 project；校验失败以稳定退出码退出，无 token | `TestE2EMdmForcedValueWins`、`TestCLIFlagCannotDefeatManaged`、`TestTrustedForceOverridesUntrusted`、`TestMalformedRequirementsIsWF6500` | ✅ |
| AC-04 | 远程 settings 的键带 source/risk 标注，不能覆盖安全键；来源写入 session 头且 replay 一致 | `TestConformanceRemoteCannotWriteLock`、`TestReplayConfigProvenanceInSessionHeader`、`TestPolicyShowJSON` | ✅ |
| AC-05 | 启动合流 < 5 ms，临时生效文件为 0600，相同输入两次字节一致 | `BenchmarkMerge`（60.7 µs）、`TestConformanceMergeIsDeterministic` | ✅ |
| AC-06 | 合并结果真正到达插件图：未在 `WF_CONFIG` 里设置的选项经 user/managed 层生效 | `TestE2EMdmForcedValueWins`（模型只由 managed 提供）、`TestPolicyShowJSON` | ✅ |

## 8. 为什么这是 SOTA

| 轴 | grok-build | claude-code-analysis | wonderful（本 issue） |
|---|---|---|---|
| 强制层 | MDM 为第 6 层、is_system（`lib.rs:10`、`validation.rs:84`） | 远程/本地 killswitch（`02-security-analysis.md:441`） | 跨平台 managed 层 + lock 键集合 |
| 校验 | 启动校验三层、exit on Err（`validation.rs:208`） | 未给出统一合流 | fail-closed，先于首个 token |
| 审计 | 来源 label 仅诊断用（`macos_managed.rs:14`） | 无 | 来源进 session 头，replay 可验 |

对应 `docs/006-sota-scorecard.md:95` 的 D7.3（scorecard 的 issue 列误写 0601，本 issue 实现）。与 #0601 组合后构成完整 D7 治理能力：hooks 只消费事件，策略在 init 阶段冻结，插件无法在运行期改配置。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-config/src/macos_managed.rs:1` — macOS MDM managed-preferences 层。
- `refs/grok-build/crates/codegen/xai-grok-config/src/macos_managed.rs:14` — 合成 MDM 源 label `ai.x.grok:requirements_toml_base64`。
- `refs/grok-build/crates/codegen/xai-grok-config/src/lib.rs:10` — 配置第 6 层为 MDM，admin-forced、仅 macOS。
- `refs/grok-build/crates/codegen/xai-grok-config/src/validation.rs:84` — MDM 最后入 deep-merge 并标 is_system。
- `refs/grok-build/crates/codegen/xai-grok-config/src/validation.rs:208` — 启动校验 user/system/MDM，出错退出。
- `refs/grok-build/crates/codegen/xai-grok-config/src/managed_cache.rs:5` — 防篡改边界是签名策略 + OS 保护层。
- `refs/claude-code-analysis/analysis/02-security-analysis.md:427` — `bypassPermissions` 双重保护。
- `refs/claude-code-analysis/analysis/02-security-analysis.md:441` — 企业远程策略可压过 CLI 参数。
- `refs/pi/packages/coding-agent/src/core/project-trust.ts:26` — 首次项目信任提示文案。
- `~/Code/pi-go/docs/16-sota-acceptance.md:185` — 本地先验：project-trust 列为 TODO-32。
- `refs/deepseek-harness/packages/credentials/README.md:12` — 配置只含引用名，配置文本为低信任数据。
- `docs/006-sota-scorecard.md:95` — D7.3 目标与 issue 列错位说明。
- [unverified] grok 的 MDM 层在非 macOS 的等价实现：快照只声明 `macos only`（`lib.rs:10`）；本文的 Linux root-owned 路径是我们自己的设计，不归于 grok。

## 10. 风险与回滚

- **首次运行摩擦**：未 trust 目录会限制工具，可能被误认为 bug；缓解：`WF6503` 事件明确提示如何 trust，headless 可用 `--trust-project`（受 managed 约束）。
- **托管误配**：`lock` 集合过大会让用户无法调参；缓解：lock 只含安全键，变更需版本化 requirements 文件与 review。
- **远程标注缺失**：新配置源未带 risk 会绕过标注；缓解：`MergeRemote` 对缺失或非法的 risk 返回 `WF6500`，且 `Risk` 只有 low/high 两个值。
- **回滚**：删除项目层覆盖即可恢复；禁用插件会使注册表无法跑安全预设，属于破坏性回滚，需同时切换 preset。遗留项：Windows 托管层、签名策略具体实现留给后续 issue；当前以 OS 保护目录为边界。

## 11. 实现差异与遗留

1. **不是图节点，而是图之前的阶段**：合并结果决定图里有哪些插件，所以策略不可能是同一个图里的节点。`wfrun` 在 `NewResolvedGraph` 之前调用 `wfpolicy.Load`，`wf policy` 复用同一入口；这比依赖 `init()` 顺序更可证。
2. **合并结果真正到达插件**（关闭 `BF-0002-PLUGINCFG`）：`Policy.WriteEffective` 把合并表写成 0600 临时文件并把 `WF_CONFIG` 指向它，退出时恢复并删除。所有插件因此看到同一份四层结果，插件代码无需改动。
3. **requirements schema 用点路径**：`[requirements.values]` 的键是加引号的配置点路径（`"plugins.options.approval.mode"`），不做下划线到点的猜测；`plugin_abi` 只接受 1。
4. **lock 是严格语义**：任一非 managed 层写 locked 键即 `WF6501`，即使值相同。locked 键同时从 0002 的 pin 检查中排除，避免同一个失败出现两个错误码（`WF1011` 仍用于非 lock 的 `policy.*` 钉死值）。
5. **顺带修掉 0002 的一个缺陷**：managed 文件此前按「必须存在」读取，`/etc/wf/managed.toml` 缺失会让 `wf run` 直接 WF1009；现在缺失视为没有该层，存在但不可读/格式错仍 fail-closed。
6. **托管文件集合可覆盖**：`WF_MANAGED`（路径列表）替换默认集合，默认包含 `/etc/wf/managed.toml`、`/etc/wonderful/requirements.toml`、`<WF_HOME>/managed.toml`、`<WF_HOME>/requirements.toml`。
7. **trust 的范围**：`.wf/config.toml`、`.wf/hooks`、`.wf/skills`。指令文件（AGENTS.md 等）是数据不是可执行资源，未 trust 时仍可读——否则连“告诉我这个仓库在做什么”都做不到。
8. **`--trust-project` 同时做两件事**：读项目层、解除只读门。门用 `AddWriteGuard` 追加，因此与 `0305` 的 plan gate 共存；`SetWriteGuard` 会替换，runner 不再用它。
9. **远程源只是接缝**：`MergeRemote` 拒绝写 locked 键、记录 label+risk、发 `ConfigSource` 事件；目前没有远程拉取器。`ConfigSource.Kind` 是字符串字段而非枚举，实际约束在 `Risk` 只有 low/high 两个值。
10. **未做**：Windows 托管层与签名策略；这些在风险节里已标注为后续 issue。
