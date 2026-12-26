# 0502 — sandbox.default: 沙箱（Seatbelt / Landlock / bwrap）

| 字段 | 值 |
|---|---|
| ID | 0502 |
| 插件 id | `sandbox.default` |
| 插件类型 (PluginKind) | Sandbox |
| 里程碑 | M5 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0303 |
| blocks | — |
| labels | `area:safety`, `type:plugin`, `sota:D6.1` |

## 1. 背景与目标

工具注册表允许 `run_shell` 执行任意命令；没有 OS 级收窄时，一个 prompt injection 或写坏的工具参数就等于把 harness 进程的全部文件系统与网络权限交给子进程。审批（#0501）决定「人是否同意」，沙箱决定「即使同意，子进程最多能做什么」——两者必须分开，否则 headless 下要么全放行、要么全拒绝。

本 issue 交付 `sandbox.default`：macOS 用 Seatbelt（`sandbox-exec` + SBPL），Linux 用 Landlock（fs）+ bwrap（mount/net/proc 视图）；fs 与 net 默认收紧；插件在 `PluginMeta.features` 声明 `fs-write` / `net-egress` / `proc-spawn`，沙箱按该声明生成策略，插件无法越权获取未声明能力（`docs/003-plugin-abi.md:74`）。我们要明确记录并纠正现实：grok 的 v1 后端只有 macOS Seatbelt、profile `off` 直接不启用、非 Linux 的 child-net 限制是 no-op；我们的默认必须更严且 fail-closed。

## 2. 参考实现剖析

- **grok-build**：后端 seam 的注释写得很直白——「唯一的后端是 macOS Seatbelt；其他宿主没有后端，`Enforce` 直接拒绝」（`refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/backend.rs:3`）；`BackendName` 只有 `Seatbelt` 一个变体（`refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/backend.rs:20`）；探测函数明确 `v1 has Seatbelt on macos only`（`refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/detect.rs:54`）。`Off` profile 直接返回 `Ok(None)`（`refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/backend.rs:227`），启动日志为 `Sandbox disabled (profile: off)`（`refs/grok-build/crates/codegen/xai-grok-sandbox/src/lib.rs:194`）。Landlock 只出现在 smoke test 的内核版本提示里（kernel ≥ 5.13，`refs/grok-build/crates/codegen/xai-grok-sandbox/examples/sandbox_smoke_test.rs:40`），且明确「未应用时测试只展示将会发生什么」（`refs/grok-build/crates/codegen/xai-grok-sandbox/examples/sandbox_smoke_test.rs:41`）。子进程网络限制在非 Linux 目标是 no-op（`refs/grok-build/crates/codegen/xai-grok-sandbox/src/child_net.rs:268`）。scorecard 基线记为「Grok Build default off」（`docs/006-sota-scorecard.md:80`）。
- **claude-code-analysis**：是否进沙箱由 `shouldUseSandbox()` 逐命令路由（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:85`）；`excludedCommands` 被源码注释明确为「便利特性，不是安全边界」（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:139`）。设置不是字段映射而是语义翻译：`convertToSandboxRuntimeConfig()` 把 permission / sandbox 规则翻成 fs / net allowlist（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:197`）；`allowManagedDomainsOnly` 把运行时临时放行也封死（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:370`）。`isSandboxingEnabled()` 还隔着平台支持、依赖检查与 enabledPlatforms（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:653`）；`failIfUnavailable` 可把沙箱从增强升级为必须（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:683`）。
- **deepseek-harness**：`packages/sandbox` 把 confinement 建成独立能力 seam，三种文件效果模式 `read-only` / `workspace-write` / `danger-full-access`，被拒调用可走一次性用户升级（`refs/deepseek-harness/packages/sandbox/README.md:12`）；后端包明确「Linux bwrap then Landlock, macOS Seatbelt」（`refs/deepseek-harness/packages/sandbox/README.md:30`）。可借鉴其模式词表与 seam 边界，不借鉴其 developer-preview 的可替换性。
- **pi**：项目信任与凭据隔离说明「先建立信任面再执行项目资源」（`refs/pi/packages/coding-agent/src/core/project-trust.ts:26`），与本 issue 的「执行前先收窄」同向。

小结：grok 的强项是 fail-closed 的后端 seam 与逃逸防护，弱项是单平台与 off 默认；cca 的强项是权限语义翻译与逃逸清理，弱项是兼容豁免入口；dsh 的强项是模式词表。我们取三者结构，去掉「默认不拦」。

## 3. wonderful 的 SOTA 设计

`Sandbox` 是内核 interface，实现内置；配置只做 enable/disable 与策略档位，不能注入任意代码。核心规则：

1. **默认更严**：`profile = "workspace"`（等价于 fs 只读 + 当前工作目录/会话临时目录可写、net 默认拒绝）。`off` 只能由显式配置选择，且要求同时把 `approval.mode` 设为 `yolo` 才允许——否则启动报 `WF6101`，防止「沙箱关了但审批还以为有兜底」。
2. **能力驱动**：策略输入来自插件声明（`docs/003-plugin-abi.md:74`）：`fs-write` 决定可写根集合，`net-egress` 决定 allowlist，`proc-spawn` 决定是否允许 fork/exec 链。插件不能在运行期扩展自己的集合。
3. **平台后端**：macOS 通过 `/usr/bin/sandbox-exec -p <SBPL>`；Linux 先 Landlock 限制 fs，再用 bwrap 收窄 mount/net/proc。后端不可用时 `Enforce` 拒绝执行（不是退化成 shell），对应 `WF6102`。
4. **与审批正交**：沙箱只管 OS 级边界；`ask` 仍由 #0501 决定。沙箱自动放行不覆盖显式 deny（沿用 cca 的决策顺序，`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:560`）。
5. **事件化**：`SandboxApplied{backend, profile, roots}` / `SandboxDenied{reason}` 作为 `CapabilityEvent`；spill 与 hook 载荷不写 secret（#0504）。
6. **错误码**：`WF6100` 策略非法、`WF6101` off/yolo 约束、`WF6102` 后端不可用、`WF6103` 越界访问被拒。

相对参考更强/更严：grok 在非 Linux 无后端且 child-net no-op（`detect.rs:54`、`child_net.rs:268`）；cca 有 `excludedCommands` 便利豁免（`04e:139`）。我们不提供免审豁免入口，缺省即 Enforce；唯一放宽途径是经审批事件记录的显式策略变更，可回放。

## 4. 接口与契约

```go
// wf-core/sandbox (sketch)
type Profile string // ReadOnly | Workspace | DangerFullAccess | Off

type SandboxPolicy struct {
	WritableRoots  []string
	ReadableDenies []string
	NetAllow       []NetworkHostPattern
	AllowProcSpawn bool
}

type Sandbox interface {
	Plugin
	Backend() BackendName // Seatbelt | LandlockBwrap | None
	PolicyFor(ctx context.Context, caps CapabilityMask, action *Action) (*SandboxPolicy, error)
	Confine(ctx context.Context, cmd *exec.Cmd, p *SandboxPolicy) (*Confined, error)
}

type Confined struct {
	Receipt WrapReceipt // records backend/profile/roots
}
```

```toml
[plugins]
enable = ["sandbox.default", "approval.ask"]

[sandbox]
profile = "workspace"        # read-only | workspace | danger-full-access | off
fail_if_unavailable = true   # 默认 true；沙箱不可用即拒绝执行
[sandbox.net]
allow = ["api.openai.com:443"]
deny_all_else = true
```

不变量：
1. `confine` 永不自行 spawn；出错即 `WF6102`，调用方不得重试为 unsandboxed。
2. `profile=off` 且 `approval.mode!=yolo` 时注册表拒绝启动（错误码 `WF6101`）。
3. 任何 `fs-write` 未声明的插件调用写工具 → `WF6103`，事件记录被拒路径。
4. macOS 与 Linux 的 `SandboxPolicy` 经 conformance 验证语义一致（同一 policy 在两后端拒绝同一组探针路径）。

## 5. 验证方法

证明：（1）同一策略在两后端对同一路径/主机探针给出一致 allow/deny；（2）沙箱内命令无法写工作区外、无法访问非 allowlist 主机；（3）后端缺失时不会 unsandboxed 执行；（4）插件声明外能力不可获得。用 L2 后端 conformance 跑探针矩阵，L4 在 macOS/Linux CI 各跑真二进制，L6 注入 `sandbox-exec` 缺失、bwrap 失败、Landlock 内核不支持，断言 `WF6102` 且子命令未启动。macOS 网络限制无法做 OS 级强制时，必须由 net allowlist 前置拒绝 + 事件披露，测试断言「没有 silent no-op」。

## 6. 测试方案

- **L1 单测**：`TestPolicyFromCapabilityMask`、`TestOffRequiresYolo`、`TestNetDenyAllDefault`。
- **L2 conformance 探针**：`TestConformanceBackendProbeMatrix`（工作区内可写、区外拒绝）、`TestConformanceReadOnlyDeniesInsideWrites`、`TestConformanceFsRootsMatch`、`TestConformanceNetDenyBlocksOutbound`（真实本地监听器 + confined dialer）。
- **L3 shell 集成**：`TestShellRunConfinedBySandbox`。
- **L4 真二进制 e2e**：`TestE2ERunShellSandboxed`（在 macOS 与 Linux 上均跑通）。
- **L5 确定性**：同 policy 同探针结果一致（`TestConformanceBackendProbeMatrix` 重复可重放）。
- **L6 故障注入**：`TestBackendFailureNeverRunsUnsandboxed`（注入 WF6102，断言命令未启动、发出 SandboxDenied）、`TestLoadConfigRejectsUnknownProfile`。
- **Linux 第二层（`//go:build linux`）**：`TestLandlockWrapperConfinesWrites`、`TestLandlockWrapperSecondRoot`、`TestBwrapArgsStackLandlockWrapper`、`TestConformanceNetAllowlistPerHost`、`TestConformanceNetAllowlistResolvesHostname`、`TestNetAllowlistPolicyAcceptedOnLinux`。
- **L7 property**：`TestProptestPolicyIsMonotoneInCaps`（200 组随机 mask 组合）。
- **L8 benchmark**：`BenchmarkConfine` —— macOS 17.7 µs/op，Linux 159 µs/op（目标 < 5 ms）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | macOS Seatbelt 与 Linux bwrap 对同一组探针路径给出一致的 allow/deny（工作区内可写、区外拒绝）；`wf run` 的 `run_shell` 端到端逃逸失败 | `TestConformanceBackendProbeMatrix`、`TestConformanceFsRootsMatch`、`TestConformanceReadOnlyDeniesInsideWrites`、`TestShellRunConfinedBySandbox`、`TestE2ERunShellSandboxed`（本机 macOS + R9000P Linux 实测通过） | ✅ |
| AC-02 | 网络默认全拒，由真实连接验证；`net.allow` 之外的连接不可用；无法强制 per-host allowlist 的后端拒绝执行而不是静默放行 | `TestConformanceNetDenyBlocksOutbound`、`TestNetDenyAllDefault`、`TestConformanceNetAllowlistPerHost`、`TestConformanceNetAllowlistResolvesHostname`、`TestNetAllowlistPolicyAcceptedOnLinux` | ✅ |
| AC-03 | 后端不可用 / confine 失败时返回 `WF6102` 且目标子进程启动数为 0，并发出 `SandboxDenied` | `TestBackendFailureNeverRunsUnsandboxed` | ✅ |
| AC-04 | 未声明 `fs-write` 就没有可写根；`off` 且非 yolo 启动失败 `WF6101`；策略对能力掩码单调 | `TestPolicyFromCapabilityMask`、`TestOffRequiresYolo`、`TestProptestPolicyIsMonotoneInCaps` | ✅ |
| AC-05 | 每次 confine 开销 < 5 ms，CI 在 macOS 与 Linux 双平台跑沙箱矩阵 | `BenchmarkConfine`（macOS 17.7 µs、Linux 159 µs）、`.github/workflows/ci.yml` 的 `sandbox` 矩阵 job | ✅ |
| AC-06 | Linux 后端在 bwrap 内叠加 Landlock 第二层：wrapper 单独运行时写可写根之外被拒、读仍开放，bwrap 参数走 wrapper + `--landlock` | `TestLandlockWrapperConfinesWrites`、`TestLandlockWrapperSecondRoot`、`TestBwrapArgsStackLandlockWrapper` | ✅ |

## 8. 为什么这是 SOTA

| 轴 | grok-build | claude-code-analysis | deepseek-harness | wonderful（本 issue） |
|---|---|---|---|---|
| 默认 | off profile 不启用（`backend.rs:227`） | 需 `sandbox.enabled` + 依赖检查（`04e:653`） | 三模式，缺省未声明（`README.md:12`） | workspace 默认 Enforce，off 需 yolo |
| 平台 | 仅 macOS Seatbelt（`detect.rs:54`）、Linux 仅内核提示（`smoke:40`） | bwrap / macOS runtime（`04e:49`） | bwrap→Landlock / Seatbelt（`README.md:30`） | macOS Seatbelt + Linux Landlock+bwrap |
| 网络 | 非 Linux child-net no-op（`child_net.rs:268`） | managed-only 钳制（`04e:370`） | 按策略 | allowlist 默认拒，no-op 必披露 |

对应 `docs/006-sota-scorecard.md:80` 的 D6.1：目标「enforced」由 AC-01/02/03 的跨后端探针与故障注入证明，不是文档承诺。与 #0501 组合后，审批与沙箱两道闸相互独立且都默认从严。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/backend.rs:3` — 唯一后端 Seatbelt，其他宿主 `Enforce` 拒绝。
- `refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/backend.rs:227` — `Off` 返回 `Ok(None)`，不启用。
- `refs/grok-build/crates/codegen/xai-grok-sandbox/src/command/detect.rs:54` — v1 仅 macOS 有后端。
- `refs/grok-build/crates/codegen/xai-grok-sandbox/examples/sandbox_smoke_test.rs:40` — Landlock 内核要求 ≥5.13。
- `refs/grok-build/crates/codegen/xai-grok-sandbox/src/child_net.rs:268` — 非 Linux child network 限制为 no-op。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:85` — `shouldUseSandbox()` 逐命令路由。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:139` — `excludedCommands` 不是安全边界。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:197` — settings 翻译为 runtime fs/net 配置。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:370` — `allowManagedDomainsOnly` 钳制临时放行。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:653` — 启用前隔着平台/依赖检查。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:683` — `failIfUnavailable` 严格模式。
- `refs/deepseek-harness/packages/sandbox/README.md:12` — 三种文件效果模式与一次性升级。
- `refs/deepseek-harness/packages/sandbox/README.md:30` — Linux bwrap→Landlock、macOS Seatbelt 后端包。
- `docs/006-sota-scorecard.md:80` — D6.1 基线「Grok Build default off」。

## 10. 风险与回滚

- **平台差异**：SBPL 与 Landlock/bwrap 语义不可能逐字节相同；用 conformance 探针矩阵而非实现细节对齐，未覆盖的能力标为 `[unverified]` 并禁用对应插件组合。
- **开发体验回退**：默认 workspace 写限制会打断需要写 `/tmp` 之外路径的工具；缓解：`[sandbox.net]` / writable roots 显式配置并事件披露，禁止隐式放宽。
- **macOS 网络**：若 OS 层无法强制 net deny，必须在请求发出前由前置检查拒绝并写 `SandboxDenied` 事件；否则视为 AC-02 失败。
- **回滚**：`profile = "off"` + `approval.mode = "yolo"` 可完整关闭沙箱（CI 配置 lint 会告警）；更细粒度回滚可只关闭 `net` 限制。遗留项：Windows 后端不在本 issue 范围；容器/microVM 属于替换能力，不是本 seam（`refs/deepseek-harness/packages/sandbox/README.md:12`）。
- **seccomp user-notif 的 TOCTOU**：`SECCOMP_USER_NOTIF_FLAG_CONTINUE` 按内核文档本身不是安全边界——多线程 tracee 可在 supervisor 检查 sockaddr 之后、内核继续 `connect` 之前改写内存。本实现对 per-host 放行仍是"尽力而为的 unprivileged 强制"：被拒目的地稳定 `EPERM`，绕过需要主动的竞态攻击；`io_uring_setup` 被过滤器拒绝、32 位 compat syscall 被 `KILL_PROCESS`，堵住两条不经过过滤器的旁路。需要强保证时用 `deny_all_else = true`（netns 隔离）。

## 11. 实现差异与遗留

1. **Linux 叠加 Landlock 第二层（bwrap → wrapper → 命令）**：bwrap 没有 pre-exec 钩子，所以 `confine` 把当前二进制只读绑定到 bwrap 内的 `/tmp/.__wf_sandbox_exec` 并以 `__wf_sandbox_exec` 模式 re-exec：wrapper 锁 OS 线程后 `landlock_create_ruleset` + `landlock_add_rule`（`/`、`/proc`、`/sys`、`/run` 只读，`/dev`、`/tmp` 与策略可写根读写）+ `landlock_restrict_self`，再 `execve` 真实命令。处理的访问位按内核 ABI 推导（ABI1 基础 13 位；ABI≥2 `REFER`、≥3 `TRUNCATE`、≥5 `IOCTL_DEV`），内核无 Landlock（ABI 0）时退回纯 bwrap。Landlock 是 per-thread 属性，wrapper 用 `runtime.LockOSThread` 固定在执行 `execve` 的线程上。证据：`TestLandlockWrapperConfinesWrites`、`TestLandlockWrapperSecondRoot`（不经 bwrap 单独跑 wrapper，证明 Landlock 自身拒绝可写根之外的写、读仍开放）、`TestBwrapArgsStackLandlockWrapper`（bwrap 参数确实走 wrapper + `--landlock`），R9000P（kernel 7.0，ABI 8）实测。
2. **Linux per-host 网络 allowlist 用 seccomp user-notification supervisor**：`net.allow` 非空时不再 `WF6100` 拒绝，而是保留共享网络命名空间并由 wrapper 监督：child（`__wf_sandbox_child`）安装 `SECCOMP_RET_USER_NOTIF` 过滤器（拦截 `connect`/`sendto`/`sendmsg`，拒绝 `io_uring_setup`，非本机架构 `KILL_PROCESS`），把 listener fd 号经 socketpair 交给父 supervisor（`pidfd_open`+`pidfd_getfd` 取 fd），supervisor 用 `process_vm_readv` 读 tracee 的 sockaddr，对解析后的 `ip:port` 集合（`net.allow` 在 confine 时 `net.LookupIP` 解析，语义同 macOS SBPL）回 `CONTINUE`，其余回 `-EPERM`；AF_UNIX/NETLINK/UNSPEC 本地族放行。内核缺 `SECCOMP_RET_USER_NOTIF`（`SECCOMP_GET_ACTION_AVAIL` 探测）时 fail-closed 返回 `WF6100`；`deny_all_else = true` 与 `net.allow` 同时出现也返回 `WF6100`。默认 `deny_all_else = true`（全拒）两端仍是 netns / SBPL 真实强制。证据：`TestConformanceNetAllowlistPerHost`、`TestConformanceNetAllowlistResolvesHostname`、`TestNetAllowlistPolicyAcceptedOnLinux`（R9000P 实测）。残余风险见 §10 的 CONTINUE TOCTOU。
3. **可写根会先做符号链接解析**：macOS 的 `/tmp` 是 `/private/tmp` 的软链，Seatbelt 按解析后的路径匹配；`confine` 对任何入口传来的 root 都统一 `EvalSymlinks`。
4. **后端不可用时 fail closed**：`fail_if_unavailable` 默认 true，Init 直接失败；`Confine` 失败时 shell 返回错误，`run_shell` 不会退化成无沙箱执行（`TestBackendFailureNeverRunsUnsandboxed`）。
5. **`proc-spawn` 未做内核级限制**：shell 本身就要 fork/exec，Seatbelt 与 bwrap 也不提供"禁止 exec"的实用开关，因此策略里不限制进程创建，只用 `fs-write` 与网络两个维度收窄。
6. **CI**：`.github/workflows/ci.yml` 新增 `sandbox` 矩阵（ubuntu + bubblewrap、macOS + sandbox-exec），同时 `go` job 安装 bubblewrap 保证全量测试在 Linux 通过。
7. **Windows 不在范围**：非 darwin/linux 后端为 `none`，对受限 profile 一律返回 `WF6102`。
