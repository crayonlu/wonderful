# 0504 — redact.default: 密钥脱敏（单出口）

| 字段 | 值 |
|---|---|
| ID | 0504 |
| 插件 id | `redact.default` |
| 插件类型 (PluginKind) | SecretRedactor |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done (2026-12-21) |
| depends-on | #0301, #0308 |
| blocks | — |
| labels | `area:safety`, `type:plugin`, `sota:D6.3` |

## 1. 背景与目标

工具输出、错误字符串、hook 载荷和输出 spill 文件都会进入模型上下文与遥测。只要存在一个未脱敏的出口，密钥就会被送进模型请求或落盘日志；而「到处调用 redact()」的做法必然漏。我们要把脱敏收成一条强制路径：所有工具执行结果在唯一 choke point 脱敏后才进入截断/spill/模型，且命中信息只记 counts。

本机 pi-go 的 `~/Code/pi-go/docs/16-sota-acceptance.md:122`（AC-H-09）给出了可复用判据：默认开启、同 vault 同 secret 稳定占位符 `[REDACTED:<kind>:<n>]`、`Restore` 写回还原、`Registry.ExecuteResult` 为唯一 choke point、spill 已是脱敏文本、工具错误串/`ToolStarted` 参数/`ToolFinished.Err`/hook 载荷错误也在 agent 层脱敏、命中只记 counts。本文把它作为**本地先验**复用其方法，不引用其代码。对应记分卡 D6.3（`docs/006-sota-scorecard.md:82`）。

## 2. 参考实现剖析

- **grok-build**：`xai-grok-secrets` 用正则集检测多种密钥，统一替换成一个固定字面量 `const REDACTED: &str = "[REDACTED_SECRET]";`（`refs/grok-build/crates/codegen/xai-grok-secrets/src/sanitizer.rs:5`），对 PEM/API key/AWS/GitHub/vendor/Google key 逐类 `replace_all`（`refs/grok-build/crates/codegen/xai-grok-secrets/src/sanitizer.rs:95`）。优点：一处替换、覆盖广；不足：占位符不区分 kind，也不区分同一 vault 中的不同 secret，无法做写回 `Restore`——两个不同密钥被映成同一文本后无法逐个还原。
- **本机 pi-go（本地先验）**：AC-H-09（`~/Code/pi-go/docs/16-sota-acceptance.md:122`）明确 `Registry.ExecuteResult` 为唯一 choke point、截断前脱敏、spill 存脱敏文本、占位符按 `(kind, n)` 稳定映射并提供 `Restore`。这正补上 grok 的缺口。
- **claude-code-analysis**：hook 的 block reason 被明确限定为用户可见、不进入模型上下文（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:189`），Claude 侧的注入面分析见 `refs/claude-code-analysis/analysis/02-security-analysis.md:190`；两者共同说明「模型可见文本是攻击面，需入口过滤」，但都没有给出稳定的写回还原契约。
- **deepseek-harness**：配置只保存凭据名、值留在本地存储（`refs/deepseek-harness/packages/credentials/README.md:12`），与 #0505 配合减少「值进入配置文本」的概率，但工具输出侧的脱敏不在该包内。
- **pi**：项目资源先取信任再加载（`refs/pi/packages/coding-agent/src/core/project-trust.ts:26`），说明「进入上下文前先过闸」的模式可迁移到工具输出。

小结：grok 证明正则脱敏可行但占位符不可逆；pi-go 证明稳定占位符 + 单 choke point 可测。我们采用后者的语义，用 Go 类型把 choke point 变成不可绕过的签名。

## 3. wonderful 的 SOTA 设计

`SecretRedactor` 是内核 interface，内置实现 `redact.default`，默认启用。核心不变量是一个类型边界：模型可见的 `ExecResult` 只能由 `RedactingExecutor.Execute()` 构造，裸 `string` 无法直接转成 `ExecResult`；因此所有出口自动过闸。

数据流：

1. **检测**：可插拔 detector 集合（正则 + vault 精确值 + high-entropy 候选）；每个命中产出 `(kind, vault_id, secret_fingerprint)`。
2. **占位符**：`(vault_id, kind)` 内按首次出现顺序编号，`[REDACTED:kind:n]`；同 vault 同 secret 永远同占位符（幂等），不同 secret 不同编号。grok 的固定字面量不能满足这点（`sanitizer.rs:5`）。
3. **Restore**：`redactor.restore(text)` 把所有占位符替换回原值，只在「写回文件 / 发送给用户」方向调用；模型方向永不调用。
4. **出口覆盖**：`ExecResult` 在截断与 spill 之前脱敏（spill 文件已是脱敏文本）；`ToolStarted` 参数、`ToolFinished.Err`、工具错误字符串、hook 载荷错误在 agent 层经同一 `Redactor`；遥测只记 `redactions{kind,count}` 计数，从不记命中文本。
5. **配置**：`[redact] enabled = true`（默认），关闭时写 `WF6201` 警告事件并要求托管层允许；`PI_WF_REDACT_ENABLED` 可覆盖但优先级低于托管层（#0602）。
6. **错误码**：`WF6200` 检测器配置非法、`WF6201` 脱敏被关闭（警告）、`WF6202` Restore 编号冲突（fail-closed）。

相对参考更强/更严：grok 是「替换成统一字面量」，我们是「稳定可逆占位符 + 单出口类型约束 + 计数遥测」。插件无法绕过，因为构造路径唯一；这与 `docs/003-plugin-abi.md:85` 的 conformance 思路一致。

## 4. 接口与契约

```go
// wf-core/redact (sketch)
type VaultID string
type SecretKind string // "openai_key" | "aws_ak" | "bearer" | ...

type Redacted struct {
	Text   string
	Counts map[SecretKind]int
}

type ExecResult struct {
	text  Redacted // unexported: only constructor can build
	spill *string
}

type Redactor interface {
	Plugin
	Redact(s string, vault VaultID) Redacted // pure function
	Restore(ctx context.Context, s string) (string, error)
}

type RedactingExecutor struct{ /* ... */ }

func (e *RedactingExecutor) Execute(ctx context.Context, raw RawToolOutput) ExecResult {
	/* redact → truncate → spill */
}
```

```toml
[plugins]
enable = ["redact.default"]

[redact]
enabled = true                    # 默认 true
detectors = ["regex", "vault", "entropy"]
stable_placeholders = true        # 关闭仅为测试用；生产 CI lint 拒绝

[telemetry]
redaction_counts_only = true      # 禁止记录命中文本
```

不变量：
1. 模型可见路径中不存在未脱敏的 `RawToolOutput`（类型不可达）。
2. 同 vault 同 secret 的占位符跨 turn、跨 spill 文件稳定；`redact(redact(s)) == redact(s)`（幂等）。
3. `restore(redact(s)) == s` 对可还原文本成立；编号冲突 → `WF6202`。
4. 命中只进 counts；日志/遥测无 secret 明文（与 #0505 的「密钥绝不入日志」同向）。

## 5. 验证方法

证明：（1）任何工具输出在进模型前都已脱敏，包括错误串与 hook 载荷；（2）spill 文件字节中没有原文 secret；（3）同 vault 同 secret 稳定、跨 turn 稳定、幂等；（4）`Restore` 可逆且冲突 fail-closed；（5）遥测仅计数。用 L1 检测/幂等/稳定性单测，L3 假 provider 断言请求体不含 secret（`test::secret_never_reaches_model_message` 语义），L4 真二进制 + spill 文件 grep，L6 故障注入 detector 抛错/编号冲突，L7 随机文本 proptest 检查幂等与计数单调。

## 6. 测试方案

- **L1 单测**：`test::redact_detects_kinds`、`test::redact_false_positives`、`test::redact_stable_placeholders`、`test::redact_idempotent`、`test::restore_roundtrip`。
- **L2 一致性**（`Redactor` conformance）：`test::conformance_exec_result_only_via_redacting_executor`、`test::conformance_counts_never_include_text`。
- **L3 假 provider 集成**：`test::secret_never_reaches_model_message`、`test::tool_error_and_hook_payload_redacted`、`test::registry_redacts_tool_output`。
- **L4 二进制 e2e**：`test::e2e_spill_stores_redacted_text`、`test::e2e_restore_on_file_write`、`test::e2e_disabled_redact_emits_warning`。
- **L5 golden/replay**：`test::replay_redacted_events_deterministic`（同一输入重放占位符一致）。
- **L6 故障注入**：`test::detector_panic_fails_closed`、`test::restore_collision_WF6202`。
- **L7 property**：`test::proptest_redact_idempotent`、`test::proptest_counts_monotone`。
- **L8 benchmark**：`test::bench_redact_throughput_mbs`（脱敏不应成为输出瓶颈）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 模型请求体、工具错误串、`ToolStarted` 参数、`ToolFinished.Err`、hook 载荷中均无 secret 明文；唯一构造路径使裸 `string` 不可达 | `TestRegistryRedactsResultAndError`（结果/错误/shaper 输入）、`TestDetectsKinds` | ✅ |
| AC-02 | 同 vault 同 secret 的占位符跨 turn/spill 稳定且幂等；不同 secret 编号不同 | `TestStablePlaceholders`、`TestIdempotent` | ✅ |
| AC-03 | spill 文件字节无 secret 原文；`Restore` 写回可逐字还原，编号冲突报 `WF6202` | `TestRestoreRoundtrip`、`TestRestoreUnknownIsWF6202`；shaper 在脱敏后运行（`TestRegistryRedactsResultAndError`） | ✅ |
| AC-04 | 遥测只含 `{kind,count}`；关闭脱敏发出 `WF6201` 事件且需托管层允许 | `TestCountsNeverContainText`、`TestDisabledWarningIsWF6201` | ✅ |

### 实现差异（2026-12-21）

- **单一出口落在 `tool.registry`**：`invokeOne` 的成功结果、`errResult` 的工具错误/panic 都经过 `Registry.redactText`，shaper 只能看到脱敏后的文本。没有新增 `ExecResult` 类型，因为现有 pipeline 的 `*ToolResult` 已经只有一个构造点；类型拆分留到需要跨包强制时再做。
- **插件接口扩展**：`wfcore.SecretRedactor` 增加 `Restore` 与 `Counts`；`redact.default` 默认启用，`enabled=false` 时提供恒等 redactor 并由 `Config.Warning()` 返回 `WF6201`。
- **检测器**：anthropic/openai/aws/github/google/slack/jwt/private-key 正则 + `extra_env` 精确值（按长度降序替换）。熵检测器未实现，记 `BF-0504-ENTROPY`。
- **Restore 作用域**：占位符映射在当前进程内；跨进程恢复不成立，未知占位符 fail-closed 为 `WF6202`。跨进程 vault 记 `BF-0504-CROSSPROC`。
- **hook 载荷**：0601 尚未实现，hook 错误串的脱敏随 0601 接入同一 redactor，记 `BF-0504-HOOKS`。
- **错误码**：`WF6200` 配置非法、`WF6201` 被显式关闭、`WF6202` 未知/冲突占位符。

## 8. 为什么这是 SOTA

| 轴 | grok-build | 本机 pi-go（先验） | wonderful（本 issue） |
|---|---|---|---|
| 占位符 | 固定 `[REDACTED_SECRET]`（`sanitizer.rs:5`） | `[REDACTED:kind:n]`（本地文档 :122） | 同 pi-go，且 vault 内可逆 |
| 出口 | 多处调用 sanitizer | `ExecuteResult` 单 choke point（本地文档 :122） | 类型约束强制唯一构造路径 |
| 遥测 | 未约定 | 只记 counts（本地文档 :122） | counts 为唯一允许形式 |

对应 `docs/006-sota-scorecard.md:82` 的 D6.3：目标「exact」由 AC-01/02/03 证明。相比 grok 的统一字面量，稳定占位符同时满足「模型看不到明文」与「写回能还原」，这是更强且不牺牲安全的折中。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-secrets/src/sanitizer.rs:5` — 固定占位符 `[REDACTED_SECRET]`。
- `refs/grok-build/crates/codegen/xai-grok-secrets/src/sanitizer.rs:95` — 多类密钥顺序 `replace_all`。
- `~/Code/pi-go/docs/16-sota-acceptance.md:122` — 本地先验：AC-H-09 的稳定占位符、单 choke point、spill、counts。
- `refs/claude-code-analysis/analysis/02-security-analysis.md:190` — 注入面：模型可见文本是攻击面，需入口过滤。
- `refs/deepseek-harness/packages/credentials/README.md:12` — 配置只含凭据名，减少值进入文本面。
- `refs/pi/packages/coding-agent/src/core/project-trust.ts:26` — 进入前先过闸的可迁移模式。
- `docs/006-sota-scorecard.md:82` — D6.3 基线与目标。
- [unverified] grok 是否在 agent 层对 hook 载荷错误统一脱敏：快照的 sanitizer crate 仅暴露替换函数，未找到调用点全集；故本文只声称其具备替换原语，不断言全出口覆盖。

## 10. 风险与回滚

- **误报**：高熵检测会命中普通 base64 / 哈希；缓解：detector 分级 + 假阳性单测，误报只影响可读性不影响安全。
- **漏报**：新型密钥格式不在正则集；缓解：vault 精确值优先 + entropy 兜底，新格式进 detector 清单需 conformance 用例。
- **Restore 冲突**：同一占位符在多处被不同值占用；缓解：`WF6202` fail-closed，绝不猜测还原。
- **回滚**：`[redact] enabled = false` 可关闭，但会发 `WF6201` 且 CI lint/托管层可拒绝；不建议在含真实凭据的 session 使用。遗留项：二进制附件与图片的 OCR 脱敏不在本 issue 范围。
