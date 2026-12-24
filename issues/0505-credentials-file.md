# 0505 — credentials.file: 凭据/认证存储

| 字段 | 值 |
|---|---|
| ID | 0505 |
| 插件 id | `credentials.file` |
| 插件类型 (PluginKind) | CredentialStore（内核 trait；配置/认证 seam） |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | #0002 |
| blocks | — |
| labels | `area:safety`, `type:plugin`, `sota:D6.4` |

## 1. 背景与目标

provider 需要 API key，MCP server 需要 bearer token，遥测导出可能需要部署密钥。若把这些值写进 `config.toml`、日志或遥测，一次 `cat`、一次 bug report 就泄露。更糟的是把「认证」和「provider」耦合：换 provider 就要改凭据读取逻辑，headless CI 与桌面登录态无法共用一套语义。

本 issue 交付 `credentials.file`：write-only 存储，仅当前用户可读（Unix `0600`，原子写 + fsync）；配置只保存 *引用名* 而不是值；密钥绝不进入日志/遥测（与 #0504 的 counts-only 对齐）；认证存储通过 interface 与 provider 解耦。对应记分卡 D6.4（`docs/006-sota-scorecard.md:83`）。

## 2. 参考实现剖析

- **deepseek-harness**：`packages/credentials` 的 summary 明确「配置只命名 secret 而不是嵌入值；本地 secret 值只有同一 OS 用户可读；存储值优先于 `DEEPSEEK_API_KEY=…` 环境变量，轮换后下一次模型请求生效」（`refs/deepseek-harness/packages/credentials/README.md:12`）。包划分把「运行时存取」「本机私有存储」「需要问人的授权流」拆成三个 seam（`refs/deepseek-harness/packages/credentials/README.md:29`）。这是我们的主要借鉴对象。
- **grok-build**：`xai-grok-login` 的 `auth_store` 序列化明确是「owner-only (0o600) 且 fsync」（`refs/grok-build/crates/codegen/xai-grok-login/src/storage.rs:240`），落盘用原子写并指定 `Some(0o600)`（`refs/grok-build/crates/codegen/xai-grok-login/src/storage.rs:294`）。MCP 凭据路径会被修正到 owner-only：模式不是 `0o600` 就 `set_mode(0o600)`（`refs/grok-build/crates/codegen/xai-grok-mcp/src/credentials.rs:17`、`refs/grok-build/crates/codegen/xai-grok-mcp/src/credentials.rs:27`）。说明「权限被外部改松后自动修复」是必需项。
- **grok-build（解耦）**：`xai-grok-auth` 把 shell 安装的凭据 provider 与数据收集器分开——「Shell installs `ShellAuthCredentialProvider`… Data-collector code holds an `Arc<dyn AuthCredentialProvider>`」（`refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:1`）；trait 要求 snapshot 前做一次廉价的磁盘重读以感知兄弟进程更新（`refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:34`）。这正是「auth storage 与 provider 解耦」的现成范式。
- **pi**：项目资源先信任再加载（`refs/pi/packages/coding-agent/src/core/project-trust.ts:26`），说明环境派生凭据也需信任边界；本机不复用其实现。

小结：dsh 给出「配置只含引用名 + 用户可读」的契约，grok 给出 `0600`+fsync+权限修复与 provider 解耦。我们要补的是「绝不入日志/遥测」的机械保证（由 #0504 的 counts-only 与类型边界共同完成）。

## 3. wonderful 的 SOTA 设计

`CredentialStore` 是内核 interface，内置 `credentials.file`；provider 只依赖 `CredentialRef` 与 interface，不接触文件路径。

组成：

1. **存储格式**：`<wf-home>/credentials/credentials.toml`，原子写（temp + fsync + rename），Unix 模式 `0600`；启动与每次读取时校验模式，松于 `0600` 则报错 `WF6301` 并自动修复（照 grok 的修复思路，`credentials.rs:27`）。
2. **write-only API**：`Insert(ctx, ref, secret) error` / `Remove(ctx, ref) error` / `Resolve(ctx, ref) (*SecretHandle, error)`。`SecretHandle` 的 `fmt.Formatter`/`GoString` 实现只输出 `[REDACTED:credential:<n>]`，杜绝 `fmt.Sprintf("%v")` 泄露。配置里只有 `CredentialRef` 名称，与 dsh 一致（`README.md:12`）。
3. **解耦**：`CredentialStore` interface 与 `Provider` interface 分属不同 seam；provider 拿到 `CredentialStore` interface 值（照 grok `Arc<dyn AuthCredentialProvider>` 的形态，`auth_provider.rs:3`）。snapshot 前做一次磁盘重读以支持 `grok login` 式的兄弟进程更新（`auth_provider.rs:34`）。
4. **零日志**：`SecretHandle` 不暴露明文（`fmt.Stringer`/`fmt.Formatter` 都只输出占位符）；所有遥测 span 只记 `credential_ref` 与 `present: bool`。密钥若意外进入工具输出，由 #0504 的 `redact.default` 兜底（工具输出侧抹掉）。
5. **环境变量回退**：只在 `resolve` 时读取，且读取后立刻包进 `SecretHandle`；值不回写配置、不进 `env` 快照事件。优先级与 dsh 相反（存储值赢）。
6. **错误码**：`WF6300` 引用不存在、`WF6301` 权限过松、`WF6302` 原子写失败回滚、`WF6303` 凭据被脱敏器判定泄漏到日志（致命，终止 run）。

相对参考更强/更严：grok 的 `CredentialSnapshot` 含 `token: Option<String>`（`refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:14`），字符串可能在 Debug 中泄露；我们用只输出占位符的 handle 把「值」限制在 provider 内部。dsh 的「同一用户可读」是文档保证；我们把它变成启动断言。

### 3.1 实现补充（SOTA 收紧的三处）

1. **模式断言有两个强度**：`strict_mode = false`（默认）在读取时静默修复并记录 `LastWarning`；`strict_mode = true` 让 `OpenFileStoreWith` 直接返回 `WF6301`（修复仍然发生，所以下一次启动即干净）。这样「启动断言」是可选的硬门，而运行中的修复不会打断一个 turn。
2. **凭据接入脱敏器**：`credentials.file` 在首次 `Resolve` 后把值注册给 `wfcore.SecretRegistrar`，origin 只写 `credential:<ref>`。于是工具输出里的意外回显会在 shaping 之前变成 `[REDACTED:credential:N]`，spill 文件与 recall 结果都不含明文。写回方向由 `wfcore.SecretOriginResolver` 反向解析，vault 只持久化 origin 标签。
3. **写入面只在 stdin**：`wf credentials add <ref>` 从 stdin 读值，拒绝空值；argv 只出现引用名。`list` 只打印引用名，`check` 打印路径、模式和引用数。

## 4. 接口与契约

```go
// wf-core/credentials (sketch)
type CredentialRef string // e.g. "openai/main"

type SecretHandle struct {
	vault *Vault // unexported field
	id    uint64
}

// Format writes [REDACTED:credential:<id>] for every verb.
func (h SecretHandle) Format(f fmt.State, verb rune) { /* prints [REDACTED:credential:<id>] */ }

type CredentialStore interface {
	Plugin
	Insert(ctx context.Context, r CredentialRef, secret SecretString) error
	Remove(ctx context.Context, r CredentialRef) error
	Resolve(ctx context.Context, r CredentialRef) (*SecretHandle, error)
	Refresh(ctx context.Context) error // cheap disk re-read
}
```

```toml
[plugins]
enable = ["credentials.file", "redact.default"]

[credentials]
path = "~/.local/share/wonderful/credentials/credentials.toml"
mode = 0o600
strict_mode = true            # 权限不符即 WF6301 并修复
env_fallback = true           # 仅在 resolve 时读，不写回配置

[provider.goai]
api_key = { credential = "openai/main" }   # 只有引用名
```

不变量：
1. 磁盘文件模式恒为 `0600`（或更严）；原子写失败时旧文件仍为 `0600`（照 grok 回滚测试，`refs/grok-build/crates/codegen/xai-grok-login/src/storage.rs:240`）。
2. 配置文件中不存在 secret 值，只有 `CredentialRef`（`refs/deepseek-harness/packages/credentials/README.md:12`）。
3. `SecretHandle` 无明文 `String()`，`fmt.Formatter` 只输出占位符；日志/遥测无明文。
4. provider 不 import 具体 store 类型，只持有 `CredentialStore` interface 值（`refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:3`）。

## 5. 验证方法

证明：（1）文件权限恒 `0600` 且原子写失败后仍 `0600`；（2）配置与日志中无 secret；（3）provider 通过 interface 工作，替换 store 不改 provider；（4）兄弟进程更新后可重读。用 L1 断言文件模式与格式化输出，L3 假 provider + 假 store 覆盖解耦，L4 真二进制扫配置/日志/spill 中是否含 secret 字面量，L6 注入写失败、权限被改成 `0644`、磁盘满，断言 `WF6301`/`WF6302` 且旧文件不泄露。

## 6. 测试方案

- **L1 单测**：`TestFileStore0600AtomicResolveRefresh`、`TestAtomicWriteRollbackKeeps0600`、`TestResolveRepairsLooseMode`、`TestStrictModeFailsClosedAtStartup`、`TestSecretHandleNeverFormatsPlaintext`。
- **L2 一致性**（`CredentialStore` conformance）：`TestCredentialsPluginProvidesInterface`、`TestEnvStoreResolve`、`TestEnvNameMapping`。
- **L3 假 provider 集成**：`TestFileStoreRefreshSeesSiblingUpdate`、`TestCredentialSecretRedactedBeforeSpill`、`TestVaultHoldsOriginNotSecret`。
- **L4 二进制 e2e**：`TestE2ESecretNotInLogsOrSpillOrSession`、`TestConfigContainsOnlyRefs`。
- **L5 golden/replay**：`TestTelemetryRecordsRefAndPresenceOnly`（会话头与遥测只有引用名）。
- **L6 故障注入**：`TestAtomicWriteRollbackKeeps0600`（sync/rename 失败，旧文件字节不变）、`TestStrictModeFailsClosedAtStartup`、`TestLiteralKeyInConfigIsWF6303`。
- **L7 property**：`TestProptestNoSecretInSerializedConfig`。
- **L8 CLI/benchmark**：`TestCredentialsCLIAddListRemove`、`TestCredentialsCLIRejectsEmptyValue`、`BenchmarkResolve`（实测 1.29 µs/op，目标 < 100 µs）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 凭据文件 Unix 模式恒为 `0600`；被改成 `0644` 后启动/读取时自动修复并告警；原子写失败后旧文件仍 `0600` 且字节不变 | `TestFileStore0600AtomicResolveRefresh`、`TestAtomicWriteRollbackKeeps0600`、`TestResolveRepairsLooseMode`、`TestStrictModeFailsClosedAtStartup` | ✅ |
| AC-02 | 配置、日志、遥测、spill、session 头中均无 secret 明文，只有 `CredentialRef` 与 counts | `TestConfigContainsOnlyRefs`、`TestProptestNoSecretInSerializedConfig`、`TestTelemetryRecordsRefAndPresenceOnly`、`TestCredentialSecretRedactedBeforeSpill`、`TestVaultHoldsOriginNotSecret`、`TestE2ESecretNotInLogsOrSpillOrSession`、`TestLiteralKeyInConfigIsWF6303` | ✅ |
| AC-03 | provider 仅通过 `CredentialStore` interface 解析凭据；替换 store 实现无需改 provider 代码 | `TestCredentialsPluginProvidesInterface`、`TestEnvStoreResolve` | ✅ |
| AC-04 | 兄弟进程更新凭据后 `refresh()` 可重读；env 回退值不写回配置、不进事件 | `TestFileStoreRefreshSeesSiblingUpdate`、`TestEnvStoreResolve`、`TestFileStore0600AtomicResolveRefresh` | ✅ |
| AC-05 | 值只经 stdin 进入；`add/list/remove/check` 的任何输出都不含明文，空值被拒绝且不建文件 | `TestCredentialsCLIAddListRemove`、`TestCredentialsCLIRejectsEmptyValue` | ✅ |
| AC-06 | 解析延迟 < 100 µs，避免每请求税 | `BenchmarkResolve`（1.29 µs/op） | ✅ |

## 8. 为什么这是 SOTA

| 轴 | deepseek-harness | grok-build | wonderful（本 issue） |
|---|---|---|---|
| 配置形态 | 只含凭据名（`README.md:12`） | auth_store 独立文件（`storage.rs:240`） | 只含 `CredentialRef`，与 provider 解耦 |
| 文件权限 | 同用户可读（`README.md:12`） | `0600` + fsync（`storage.rs:240`）、自动修复（`credentials.rs:27`） | 两者都做，且启动断言 |
| 日志泄露 | 未约定 | `CredentialSnapshot` 含 `Option<String>`（`auth_provider.rs:12`） | handle 无 `fmt.Stringer` 明文，counts-only，泄露报 `WF6303` |
| 输出泄露兜底 | 未约定 | 未约定 | 值注册进 `redact.default`，spill/recall 只见 `[REDACTED:credential:N]` |

对应 `docs/006-sota-scorecard.md:83` 的 D6.4：目标「enforced」由 AC-01/02 的机械扫描证明。与 #0504 联合后，密钥从「存储 → 使用 → 输出 → 遥测」的每一跳都有明确边界。

## 9. 溯源

- `refs/deepseek-harness/packages/credentials/README.md:12` — 配置只含名字、同 OS 用户可读、存储值优先于环境变量。
- `refs/deepseek-harness/packages/credentials/README.md:29` — 运行时存储 / 本机存储 / 授权流三 seam 划分。
- `refs/grok-build/crates/codegen/xai-grok-login/src/storage.rs:240` — auth_store owner-only `0o600` 且 fsync。
- `refs/grok-build/crates/codegen/xai-grok-login/src/storage.rs:294` — 原子写指定 `Some(0o600)`。
- `refs/grok-build/crates/codegen/xai-grok-mcp/src/credentials.rs:17` — 凭据路径 owner-only 约束。
- `refs/grok-build/crates/codegen/xai-grok-mcp/src/credentials.rs:27` — 权限过松时 `set_mode(0o600)` 修复。
- `refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:1` — shell 安装 provider，数据收集器持有 trait object。
- `refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:3` — `Arc<dyn AuthCredentialProvider>` 解耦形态。
- `refs/grok-build/crates/codegen/xai-grok-auth/src/auth_provider.rs:34` — snapshot 前做廉价磁盘重读。
- `docs/006-sota-scorecard.md:83` — D6.4 基线与目标。
- [unverified] grok 是否对 `CredentialSnapshot.token` 的 Debug 输出做脱敏：快照中该字段是 `Option<String>`（`auth_provider.rs:12`），未找到自定义 `Debug` 实现；本文不断言其会泄露，只说明我们为何改用 handle。

## 10. 风险与回滚

- **权限修复失败**：只读文件系统或 Windows 无 `0600` 语义；缓解：非 Unix 平台走 ACL 等价实现，无法表达时报 `WF6301` 而非静默放行。
- **兄弟进程竞态**：两进程同时轮换可能丢更新；缓解：与 `xai-grok-file-lock` 同思路的 advisory lock（本 issue 内实现最小版本）。
- **env 回退误用**：CI 注入的临时 key 被当成持久凭据；缓解：`env_fallback` 只内存态，不写盘、不进 replay。
- **回滚**：配置移除 `[credentials]` 并退回明文 provider key 可绕过存储（CI lint 会拒绝）；安全回滚建议保留 store 只关闭 `refresh()`。遗留项：OS keychain / macOS Keychain 后端不在本 issue 范围，留在后续 `credentials.keychain`。

## 11. 实现差异与遗留

与上面的设计草图相比，落地的取舍：

1. **`strict_mode` 是启动断言而不是常驻失败**：值为 `true` 时 `OpenFileStoreWith` 修复后返回 `WF6301`，下一次启动即通过；读取路径只修复并记录 `LastWarning`，避免一个 turn 因外部 chmod 中断。
2. **占位符 kind 区分来源**：文件里的值渲染为 `[REDACTED:credential:N]`，`extra_env` 的值仍是 `[REDACTED:env:N]`。占位符因此能告诉操作者去哪个 store 找原值。
3. **vault 不持有值**：`Restore` 对 `credential:` 前缀回调 store 自身（`SecretOriginResolver`），持久化的 `vault.json` 只有 `[REDACTED:credential:N] -> credential:<ref>`。
4. **配置节名要加引号**：`[plugins.options."credentials.file"]`，因为插件 id 含点，TOML 会把裸键读成嵌套表。
5. **跨进程轮换仍是 rename 级原子**：没有实现 advisory lock，两个进程同时 `add` 可能丢一次更新。已登记 `BF-0505-LOCK`，触发条件是出现并发写入 `wf credentials` 的真实场景。
6. **设置只从 `WF_CONFIG` 读取**：`[plugins.options."credentials.file"]` 与其余插件一致地解析单个 TOML；0002 的四层合并目前只服务于 `wf config`，尚未喂给插件图。已登记 `BF-0002-PLUGINCFG`，与 `0602` 一起修（托管策略必须到达插件）。

## 12. 对比补强（2026-12-25）：durable 日志出口

AC-02 的“日志无明文”此前只覆盖 spill 与 telemetry，**没有覆盖 session 日志本身**：`RecordAssistant` 会原样写入 assistant 文本与工具参数，`RecordToolResults` 写入工具输出，`AppendUser` 写入用户提示。模型把粘贴的密钥复述进任一处，就会以明文落在 `compact.db`。

现在 `wfdurable.Session.SetRedactor` 在 `Append` 之前对 assistant 文本、工具参数、工具结果与用户文本做脱敏；`wf run` 安装 `redact.default`。从脱敏后的日志重放会发送占位符——这是有意为之：真实值必须重新从凭据库取。同一个出口问题还有两处，一并修掉：

- **compaction 记录**：`RecordCompaction` 把模型生成的 summary/runtime_state 写进同一个库，现在经同一 `redact` 处理（含 `details` 里的字符串）。
- **handoff 文件**：`context.compact` 会把 summary 落成 `handoff-<n>.md`，那是另一条出口；`Compactor.SetRedactor` 现在覆盖它。

测试：`TestLogRedactsSecretsOnWrite`、`TestRecordCompactionIsRedacted`（扫描整个会话目录含 WAL）、`TestHandoffFileIsRedacted`（扫描 handoff 目录）。
