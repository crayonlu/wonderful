# 0002 — core.config: config system: schema, sources, presets, validation

| 字段 | 值 |
|---|---|
| ID | 0002 |
| 插件 id | `core.config` |
| 插件类型 (PluginKind) | Kernel（`core.*`；提供 `Config` 服务，不属于能力 trait） |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | in-progress (2026-12-22) |
| depends-on | 0001 |
| blocks | 0003, 0102, 0103, 0301, 0401, 0501, 0502, 0505, 0602 |
| labels | `area:kernel`, `type:plugin`, `priority:P0`, `status:proposed` |

> **Reuse-first (2026-12-20)**: 用 `github.com/pelletier/go-toml/v2` + `encoding/json` + `github.com/santhosh-tekuri/jsonschema/v6`，不手写解析/schema。见 `docs/012-library-decisions.md`。

## 1. 背景与目标 (Problem)

插件注册表（0001）解决"哪些插件存在、如何被启用"，但**启用的输入**是一份配置。
参考实现里配置系统的常见病导致了很多用户可见的问题：

- **分层不透明**：同一个键在 env、user 文件、项目文件、托管策略里都有值，但用户不知道哪一个赢了。
  Grok Build 在 `xai-grok-config/src/lib.rs` 的模块头把 6 层合并顺序写死（系统/用户 managed → 用户 config →
  用户 requirements → 系统 requirements → macOS MDM），但这是文档化的约定而不是可查询结果；
  pi 的 `SettingsManager` 只有 global/project 两层（`deepMergeSettings`，项目覆盖全局）
  （`refs/pi/packages/coding-agent/src/core/settings-manager.ts:144`）。
- **未知键静默吞掉**：pi 的 `SettingsSchema` 末尾是 `{ additionalProperties: true }`
  （`refs/pi/packages/coding-agent/src/core/settings-schema.ts:491`），拼错的键不报错；
  Grok 的 remote settings 明确写"unknown future keys are ignored"（`refs/grok-build/crates/codegen/xai-grok-config/src/remote_settings.rs:15`），
  且 `deserialize_tolerant` 让"bad per-entry value is skipped and its siblings kept"（同文件 `:213`）。
  DSH 的 schemastery `object` 解析在非 strict 模式下直接 `merge(result, data)` 把 schema 外字段带进来
  （`refs/deepseek-harness/vendor/schemastery/src/index.ts:821`）。这类"宽容"让错配的配置活到运行期。
- **托管策略被用户层盖掉**：Grok 的合并里 `user` 在 `managed` 之上
  （`refs/grok-build/crates/codegen/xai-grok-config/src/config_layers.rs:139`），只有
  `requirements`/MDM 三层在其上（`:144`）；DSH 的 `cordis.patch.yml` 是用户 patch，在 bundle 层之后应用，
  且 home-level 文件 outrank per-profile（`refs/deepseek-harness/packages/boot/app-boot/README.md:65`）。
  我们要求 **managed 不可被任何用户层覆盖**（D7.3 四层，managed 最高）。
- **没有"预设"这一层**：用户要在 `enable` 里列举 30 个插件才能得到一个能用的 coding agent。
  参考里 DSH 的 profile 是"组合（bundle 的有序列表）"（`refs/deepseek-harness/docs/architecture.md:17`），
  但 profile 同时承载"装哪些 out-of-tree 插件"（同 `:17`），它不是纯内建集合。
- **dump 泄露 secret**：Grok 专门把 TOML 解析错误做成"snippet-free"的 `toml_error_detail`，
  因为 `Display` 会把原始行（可能含 secret）回显出来（`refs/grok-build/crates/codegen/xai-grok-config/src/loader.rs:42`）；
  且 MDM 的 payload 刻意不展开 `$VAR`，以免本地环境变量影响管理员策略
  （`refs/grok-build/crates/codegen/xai-grok-config/src/macos_managed.rs:34`）。我们把这两条变成硬规则：
  `wf config dump` 默认脱敏、错误消息永不回显源行。

目标：`core.config` 提供 4 层 TOML（`env → user → project → managed`，后者不可覆盖）、
`go-toml/v2` + `jsonschema/v6` 的 schema 校验（未知键 `WF1008`）、内置 presets（`minimal | coding | ci | sdk`）、
`wf config validate`、`wf config dump`（脱敏）、生成的 config catalog、以及 `wf config get <key>`。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**（配置系统最完整的 Rust 参考）：
  - 合并顺序写在 `crates/codegen/xai-grok-config/src/lib.rs:4`–`:10`：
    `/etc/grok/managed_config.toml` < `$GROK_HOME/managed_config.toml` < `$GROK_HOME/config.toml` <
    `$GROK_HOME/requirements.toml` < `/etc/grok/requirements.toml` < macOS MDM；
    `ConfigLayers::merge` 用 `deep_merge_toml` 按 `system_managed → managed → user → env_overlay → requirements_in_order`
    （`crates/codegen/xai-grok-config/src/config_layers.rs:138`–`:147`）。
  - 每层先套 `[[version_overrides]]`（semver 门控的 patch，`crates/codegen/xai-grok-config/src/version_overrides.rs:2`），
    解析失败时是 "soft-fail"（`crates/codegen/xai-grok-config/src/validation.rs:122` 的注释），
    依赖 `validate_requirements` 在启动时做 fail-closed 检查（同 `:210`）。
  - MDM 层（macOS）：强制读 `ai.x.grok` 域的 `requirements_toml_base64`，"only admin-forced values are read"，
    且"被逐字使用：`$VAR`/`${VAR}` 故意不展开"（`crates/codegen/xai-grok-config/src/macos_managed.rs:3`、`:34`）。
  - `GROK_CONFIG`/`GROK_CONFIG_PATH` 环境 overlay：soft-only、fail-closed 的 allowlist，其余表被 drop
    （`crates/codegen/xai-grok-config/src/env_overlay.rs:170`），且 overlay 在 security gate 读取时被排除
    （`config_layers.rs:122`–`:124` 的 `effective_config_base_without_overlay`）。
  - 坑：`ConfigLayers` 的 `user` 层盖 `managed`（`config_layers.rs:139`–`:140`）；`remote_settings` 对未知键
    静默忽略（`remote_settings.rs:15`）；`fail_closed` 的非 bool 值只 warn 一次并按 false 处理
    （`validation.rs:17`–`:24`）。
- **pi**：
  - 只有 global/project 两层：`SettingsManager` 以 `deepMergeSettings(global, project)` 合并（项目覆盖全局），
    `SettingsScope = "global" | "project"`（`refs/pi/packages/coding-agent/src/core/settings-manager.ts:144`、`:162`）；
    存储是各自 `settings.json`（`<agentDir>/settings.json` 与 `.pi/settings.json`，同文件 `:195`、`:196`）。
  - 项目设置只在 project trust 授予后加载（`refs/pi/packages/coding-agent/docs/configuration.md:3`），
    且 `defaultProjectTrust`/`httpProxy` 只能设在 agent-directory settings（`docs/settings.md:39`、`:129`）；
    `defaultTools` 支持 `+name`/`-name` 增量合并（`docs/settings.md:45`、`:59`）。
  - `resolve-config-value.ts`：值以 `!` 开头是**执行 shell 命令**（`execSync`，10s 超时，结果进程内缓存），
    `$VAR`/`${VAR}` 插值，`$$`/`$!` 转义（`refs/pi/packages/coding-agent/src/core/resolve-config-value.ts:140`、`:145`、`:189`、`:210`）；
    `resolveConfigValueOrThrow` 在缺失时给出具体 env 名（`:231`）。坑：配置值等于命令执行，
    这不是我们的（`docs/001-design-philosophy.md` "One sanctioned scripting surface"）。
  - 未知键：`SettingsSchema` 以 `{ additionalProperties: true }` 收尾
    （`refs/pi/packages/coding-agent/src/core/settings-schema.ts:491`），JSON schema 另有生成+提交的 5 份产物
    （`refs/pi/packages/coding-agent/test/config-schemas.test.ts:35`）。
- **deepseek-harness**：
  - `docs/config-catalog.md` 是生成的："Every `config:` block a `cordis.yml` entry can set"，列出每个包的配置
    声明与 `inject`/`refs`/`source`（`refs/deepseek-harness/docs/config-catalog.md:2`、`:6`），
    由 `scripts/gen-config-catalog.ts` 生成、`verify-config-catalog` 在 `doc-sync` 中校验"fresh"（`:8`）；
    生成器还交叉检查运行时 schemastery schema 与声明类型（`:8`）。共 207 个包条目（`grep '^## '`）。
  - app-boot 的 `--dump-config` 打印"组合后的 entry list，`!!js` 表达式原样保留，并按来源文件与改动它的 patch 层分组"
    （`refs/deepseek-harness/packages/boot/app-boot/README.md:77`）；`--dump-config-schema` 会 import 每个组合模块
    （同 `:56` 行末）——即读 schema 会执行模块代码，所以文档说"只对你已信任的 profile 跑"。
  - 坑：层很多（env/.env、bundle、per-profile patch、home patch、invocation patch、overlay），
    每层来源标签需要单独追；`!!js` 让配置带执行语义（`refs/deepseek-harness/docs/cordis-primer.md:39`）。
- **claude-code-analysis**：配置面是 `~/.claude` 与项目内 settings/hooks 等的声明式文件
  （`docs/007-references.md` 定位），闭源实现无法核对逐层优先级；不在本 issue 展开。

小结：Grok 证明"分层 + 文件/MDM 管理员层 + env overlay 白名单 + redacted 解析错误"是可行的，
但它的层级顺序让 managed 低于 user，且未知键被容忍。pi 证明"项目层需信任门控"和
"设置值可以很简洁"，但 `!command` 是危险面、schema 留口子。DSH 证明 "config catalog 由源码生成并在 CI 校验"可行，
但 6 层 patch + `!!js` 让配置不再是可信数据。我们取：4 层（含不可覆盖 managed）、
未知键硬错误、presets 内建、dump 默认脱敏、catalog 由 schema 生成并被 CI 校验；不取 `!command` 与 `!!js`。

## 3. wonderful 的 SOTA 设计 (Design)

**四层（低 → 高），managed 最高且不可覆盖。** 每层是 TOML 表，来源带显式标签：
`Layers{Env EnvLayer, User, Project File, Managed File | ManagedPolicy}`。
1. `env`：仅白名单键（`WF_*` 里的 soft 设置，类似 Grok 的 allowlist，`config_layers.rs:25`），
   不允许通过 env 覆盖 managed。
2. `user`：`$WF_HOME/config.toml`。
3. `project`：`<cwd>/.wf/config.toml`，仅在项目被信任后加载（同 pi 的 project trust，
   `refs/pi/packages/coding-agent/docs/configuration.md:3`）；`trust` 自身、`sandbox`/`approval` 相关 key
   属于"只能 managed 或 user 层设置"的 pin（pin 表见 §4）。
4. `managed`：系统管理员层——文件（`/etc/wf/managed.toml`、`$WF_HOME/managed.toml`）或 macOS MDM 强制值
   （语义照搬 Grok：只读 admin-forced，payload 逐字使用不展开 `$VAR`，`macos_managed.rs:3`、`:34`）。
   **合并顺序保证 managed 永远赢**：先 env→user→project，最后把 managed 逐键覆盖；被 managed 覆盖的
   用户值在 `wf config dump` 里以 `overridden_by = "managed"` 显示，不静默消失。

**Schema。** 每个插件通过 `PluginMeta` 的 `ConfigSchema func() json.RawMessage` 暴露自己的配置类型
（Go struct + `json` tag；未知字段由 schema 的 `additionalProperties: false` 拒绝）。`core.config` 把它们聚成一棵
`ConfigSchema` 树：`[plugins.options.<plugin-id>]` 是每插件的子 schema。校验对所有层**合并后**的表做，
未知键是 `WF1008 unknown_config_key(path)`（附最近合法键与 `wf config catalog` 指引），类型/约束不符是
`WF1009 invalid_config_value(path, expected, got)`，必需键缺失 `WF1010 missing_config_key(path)`。
错误永不回显原值/源行（只给 key 路径、期望类型，和截断后的 repr，长度 ≤ 40 字符），沿用 Grok `toml_error_detail`
的"绝不包含 offending source line"原则（`refs/grok-build/crates/codegen/xai-grok-config/src/loader.rs:42`）。

**Presets。** 4 个内建、不可被用户重定义的插件集合（编译进 `wfcore/presets`）：

| preset | 插件集合（示意，随 issue 落地） |
|---|---|
| `minimal` | `engine.default`, `provider.goai`, `session.jsonl`, `context.four-layer` |
| `coding` | minimal + `tool.fs`, `tool.shell`, `tool.search`, `tool.todo`, `memory.markdown-fts`, `approval.ask`, `sandbox.seatbelt`(平台默认) |
| `ci` | coding − `approval.ask` + `approval.yolo`, `hooks.claude-compat`, `interop.headless` 默认 `json` |
| `sdk` | minimal + `interop.headless` 默认 `stream-json`，无交互 |

解析顺序（确定性，记入 `wf plugins graph --json` 的 `presets[]`）：`preset` 展开 → 应用 `disable` →
应用 `enable` → 必须先通过 0001 的依赖/能力校验（preset 展开出的集合也必须显式写明依赖闭包，
preset 只是 `enable` 的缩写，不是特权）。

**来源追踪。** `ConfigValue[T]{Value T, Source LayerID, OverriddenBy *LayerID, Pinned bool}`；
`wf config get <dotted.key>` 输出值与来源层。这与 DSH `--dump-config` "按来源文件分组"的意图一致
（`packages/boot/app-boot/README.md:77`），但我们不做 `!!js` 求值。

**Secrets。** `Secret` 是包装 `string` 的独立类型：`fmt.Stringer`/`fmt.GoStringer` 打印 `"<redacted>"`，只在
`Secret.Expose()` 时取出（供 0505 `credentials.file` 与 provider 使用）；`wf config dump` 一律脱敏，
`--reveal` 不提供。env overlay 的 `WF_*` 白名单之外不接受任何含 `KEY/TOKEN/SECRET/PASSWORD` 的键以免泄露面。

**Config catalog。** `wf config catalog [--json]` 从 `ConfigSchema` 生成（Markdown + JSON），
每个插件一节：`id`、`kind`、`requires`、`features`、配置字段（类型、默认值、说明）与来源模块。
CI 用 `wf config catalog --check` 与提交的 `docs/` 里的 catalog 比对（字节相等），对应 DSH 的
`verify-config-catalog`（`refs/deepseek-harness/docs/config-catalog.md:8`）；catalog 是一份需要人工审阅的生成物（非手写）。
与 DSH 的区别：DSH 生成时 import 模块、`--dump-config-schema` 会执行模块（`app-boot/README.md:56`），
我们的 catalog 只从 Go struct/tag 静态生成，不执行任何用户代码。

**CLI。**
- `wf config validate [--file f.toml]`：加载→合并→校验；退出码 0/1，错误以 `WF1008..WF1010` 打印，带层与 key 路径。
- `wf config dump [--json]`：有效配置（四层合并后）+ 每键来源；secrets 脱敏；含 `presets` 展开结果。
- `wf config catalog [--json] [--check]`：生成/校验 catalog。
- `wf config get <dotted.key>`：值与来源层。

## 4. 接口与契约 (Interface & contracts)

```go
// wfcore/config
type Layer int

const (
    LayerEnv Layer = iota
    LayerUser
    LayerProject
    LayerManaged
)

type LayerSource struct {
    Kind   string        // "env" | "file" | "managed-policy"
    Key    string        // env var key
    Path   string        // file path
    Origin ManagedOrigin // File | MacOsMdm{Domain string}
}

type EffectiveConfig struct {
    Table       map[string]any        // merged effective values
    Provenance  map[string]Provenance // per-leaf source + OverriddenBy
    Preset      *Preset               // nil if unset: minimal | coding | ci | sdk
    ManagedPins []string              // key paths pinned by managed
}

func Load(opts ConfigLoadOpts) (*EffectiveConfig, error)
func Validate(cfg *EffectiveConfig, schema *ConfigSchema) []ConfigError

type ConfigError struct {
    Code     string // WF1008 | WF1009 | WF1010 | WF1011
    Path     string
    Hint     string
    Expected string
    Layer    *Layer
}

// Error renders e.g. "WF1008 unknown config key `<path>`..." and never echoes source lines.
func (e ConfigError) Error() string
```

```toml
# 示例：$WF_HOME/config.toml（user 层）
[plugins]
preset  = "coding"
disable = ["tool.web"]
[plugins.options.provider.goai]
base_url = "https://api.example.com/v1"
api_key  = "${OPENAI_API_KEY}"     # 仅 ${ENV} 插值；不支持 "!" 命令执行

# /etc/wf/managed.toml（managed 层；不可被覆盖）
[policy]
trust_project_config = false        # pin
[plugins.options.sandbox.seatbelt]
network = false                     # pin；user 层设 true 会得到 WF1011
```

不变量：
1. **managed 最高**：`EffectiveConfig.Table` 中任一被 `ManagedPins` 列出的键，其 `Provenance.Source == LayerManaged`；
   用户层试图在同层设值不改变结果，只是被记为 `overridden_by`；对 `pin` 键在 user/project/env 层写非法值 → `WF1011`。
2. **未知键必报**：`Validate` 对合并后的表做 `schema.properties` + `additionalProperties = false` 检查；
   任一未知键使 `wf config validate` 退出码 1（不静默）。
3. **确定性**：同一组层文件与同一 binary ⇒ `EffectiveConfig` 与 `wf config dump --json` 字节相等（`source` 路径规范化后）。
4. **脱敏**：`wf config dump` 输出中不出现任何 `Secret` 明文；错误消息中不出现源行；`fmt`（含 `%+v`/`%#v`）输出不含 secret。
5. **不执行**：没有任何配置值被当作命令或表达式求值（无 `!command`、无 `!!js`）。
6. **插值限定**：仅 `${VAR}` 与 `$VAR`（`$$` 转义）；缺失 env 时为 `WF1009` 并给出变量名（照 pi `resolveConfigValueOrThrow`
   的行为，`resolve-config-value.ts:231`）；managed 层不做插值（照 Grok MDM，`macos_managed.rs:34`）。
7. **preset 闭包**：每个内建 preset 的展开结果在 0001 的 `NewResolvedGraph` 下必须解析成功
   （preset 是 `enable` 的缩写）；`preset = "x"` 未知时为 `WF1012 unknown_preset`。

## 5. 验证方法 (Verification)

- **层次**：用 `t.TempDir()` 构造四层目录，逐层加键，断言 `provenance`（source 层）与合并值；managed 写 `network=false`，
  user 写 `true`，断言有效值为 `false` 且 `overridden_by == "user"`。
- **schema**：对 `ConfigSchema` 生成的 JSON Schema 用 `jsonschema/v6` 或直接调用 `Validate`，喂未知键/错类型/缺必需键，
  断言错误码与 key 路径；用 `pgregory.net/rapid` 生成随机 TOML 树确认"合法 iff schema 通过"。
- **脱敏**：注入 `api_key = "sk-…"`，`dump --json` 与错误文本都做子串断言不含该值；用 `fmt.Sprintf("%v", secret)` / `%#v` 断言 `Secret` 显示。
- **catalog**：`wf config catalog --check` 与仓库内提交的 catalog 文件比对；CI job 运行。
- **preset**：4 个 preset 分别过 0001 的 `NewResolvedGraph`，manifest 与 golden 比对。

## 6. 测试方案 (Test plan)

**L1 单元**（`internal/wfcore/config/*_test.go`）
- `config::tests::four_layer_merge_orders_managed_last`
- `config::tests::managed_pin_cannot_be_overridden_by_user`
- `config::tests::unknown_key_is_wf1008`
- `config::tests::invalid_type_is_wf1009_with_path`
- `config::tests::missing_required_key_is_wf1010`
- `config::tests::env_interpolation_only_dollar_braces`
- `config::tests::managed_layer_is_verbatim_no_interpolation`
- `config::tests::secret_debug_display_redacted`
- `config::tests::project_layer_skipped_when_untrusted`

**L2 一致性**
- `config::conformance::every_builtin_plugin_has_config_schema`（遍历 0001 registry 的 `ConfigSchema()`，每个必须可生成）
- `config::tests::catalog_matches_committed_fixture`

**L3 集成**
- `config::tests::preset_coding_resolves_to_valid_graph`（联动 0001）
- `config::tests::preset_minimal_coding_ci_sdk_are_disjoint_documented_sets`

**L4 二进制 e2e**（`os/exec` / `testscript`）
- `config_cli::tests::validate_ok_exit_0`
- `config_cli::tests::validate_unknown_key_exit_1_stderr_wf1008`
- `config_cli::tests::dump_json_redacts_secrets_and_shows_sources`
- `config_cli::tests::catalog_check_passes_in_ci`
- `config_cli::tests::get_reports_value_and_layer`

**L5 golden**
- `config::golden::dump_coding_fixture`（`testdata/config/dump-coding.json`）

**L6 故障注入**
- `config::tests::corrupt_toml_error_never_echoes_source_line`
- `config::tests::unreadable_managed_layer_fails_closed`（managed 文件不可读 → 启动失败而非降级）

**L7 属性测试**（`pgregory.net/rapid`）
- `config::prop::merge_is_idempotent`（同一层重复合并结果不变）
- `config::prop::managed_beats_any_user_value`
- `config::prop::validate_accepts_iff_schema_valid`

**L8 基准**
- `config::bench::cold_start_load_validate_no_layers`（< 2 ms，计入 D5.1）

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 四层合并顺序为 `env < user < project < managed`；任一被 managed pin 的键，最终有效值等于 managed 的值，且 provenance 的 `overridden_by` 指出被覆盖层 | `config::tests::four_layer_merge_orders_managed_last` + `config::prop::managed_beats_any_user_value` | ⬜ |
| AC-2 | 未知键（任意层，含嵌套 `[plugins.options.<id>]` 内）使 `Validate` 返回 `WF1008`，并给出 key 路径与最近的合法键；`wf config validate` 退出码 1 | `config::tests::unknown_key_is_wf1008` + `config_cli::tests::validate_unknown_key_exit_1_stderr_wf1008` | ⬜ |
| AC-3 | 错类型/缺必需键分别为 `WF1009`/`WF1010`，消息含 key 路径与期望类型；`rapid` 下"通过 `Validate` 当且仅当符合生成的 JSON Schema" | `config::tests::invalid_type_is_wf1009_with_path` + `config::prop::validate_accepts_iff_schema_valid` | ⬜ |
| AC-4 | `wf config dump --json` 对含 secret 的配置输出中不含该 secret 明文，`Secret` 的 `String()`/`fmt` 为 `"<redacted>"`，且每个叶键带 `source` 层标签 | `config_cli::tests::dump_json_redacts_secrets_and_shows_sources` + `config::tests::secret_debug_display_redacted` | ⬜ |
| AC-5 | `minimal/coding/ci/sdk` 四个 preset 均通过 0001 的 `NewResolvedGraph` 并产出 golden manifest；未知 preset 为 `WF1012` | `config::tests::preset_coding_resolves_to_valid_graph` + `config::golden::dump_coding_fixture` | ⬜ |
| AC-6 | `wf config catalog --check` 在 CI 中按字节比较通过（catalog 为生成物）；每个 builtin 插件都有可生成的 config schema | `config_cli::tests::catalog_check_passes_in_ci` + `config::conformance::every_builtin_plugin_has_config_schema` | ⬜ |
| AC-7 | 未授予项目信任时 project 层不加载（含 `preset`/`enable` 也不生效）；授予后加载 | `config::tests::project_layer_skipped_when_untrusted` | ⬜ |
| AC-8 | 配置值从不被当作命令/表达式求值：`"!echo hi"` 被当作字面量或拒绝（`WF1009`），`!!js` 同理；仅 `${VAR}`/`$VAR` 插值，managed 层无插值 | `config::tests::env_interpolation_only_dollar_braces` + `config::tests::managed_layer_is_verbatim_no_interpolation` | ⬜ |
| AC-9 | TOML 解析错误、未知键错误、错类型错误的字符串中不出现任何源行文本（用含 secret 的 fixture 断言不出现 secret 与整行）；managed 文件不可读时启动 fail-closed | `config::tests::corrupt_toml_error_never_echoes_source_line` + `config::tests::unreadable_managed_layer_fails_closed` | ⬜ |
| AC-10 | 同层重复合并幂等；`wf config get <key>` 输出来源层 | `config::prop::merge_is_idempotent` + `config_cli::tests::get_reports_value_and_layer` | ⬜ |
| AC-11 | 在 user/project/env 层对 `pin` 键写入与 managed 不同的值，结果为 `WF1011`（不是静默忽略） | `config::tests::managed_pin_cannot_be_overridden_by_user` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对照 `docs/006-sota-scorecard.md` 的 D7.3（Config layering: env→user→project→managed，managed non-overridable）：

| | Grok Build | pi | DSH | wonderful |
|---|---|---|---|---|
| 层数/顺序 | 6 层（系统/用户 managed→user→requirements→MDM），user 可覆盖 managed（`config_layers.rs:139`） | 2 层（global/project，`settings-manager.ts:144`） | env/.env + bundle + 多重 patch（`app-boot/README.md:64`–`:65`） | 4 层 env→user→project→managed，managed 最高 |
| 托管不可覆盖 | 靠 requirements 层位于 user 之上（`config_layers.rs:144`），但 `managed` 本身可被 user 覆盖 | 无托管层 | 无显式托管最高层 | `managed` 逐键覆盖，`overridden_by` 可查 |
| 未知键 | remote settings 忽略（`remote_settings.rs:15`），tolerant 跳过坏条目（`:213`） | `additionalProperties: true`（`settings-schema.ts:491`） | schemastery 非 strict 合并额外字段（`vendor/schemastery/src/index.ts:821`） | `WF1008` 硬错 |
| 配置求值 | 无（但 `version_overrides` 语义复杂） | `!command` 执行 shell（`resolve-config-value.ts:145`） | `!!js` 表达式（`cordis-primer.md:39`） | 仅 `${ENV}` 插值，代码/表达式零执行 |
| catalog | 无生成 catalog | 5 份生成 JSON Schema（`config-schemas.test.ts:35`） | 生成 + `verify-config-catalog`（`config-catalog.md:8`） | `wf config catalog --check`，且不执行模块 |
| dump 脱敏 | `toml_error_detail` 不回显源行（`loader.rs:42`） | — | dump 保留 `!!js` 原文（`app-boot/README.md:77`） | 默认脱敏 + 回显来源层 |

更强之处：我们把"D7.3 四层 + managed 不可覆盖"做成 **provenance 级可查询**（`wf config get`/`dump` 给每个叶键来源），
而参考里 Grok 的层序只是注释约定；同时用硬错误和脱敏把"D7.3 的治理"和 "D6 安全"绑在一起：
用户的错误配置不会因为"宽容解析"活到运行期，管理员 pin 也不会被本地文件/环境变量绕开。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-config/src/lib.rs:4`–`:10` — 6 层合并顺序
- `refs/grok-build/crates/codegen/xai-grok-config/src/config_layers.rs:138`–`:147` — `merge` 与 `requirements_in_order`
- `refs/grok-build/crates/codegen/xai-grok-config/src/config_layers.rs:25` — overlay allowlist fail-closed
- `refs/grok-build/crates/codegen/xai-grok-config/src/config_layers.rs:122`–`:124` — security gate 读 overlay-free 配置
- `refs/grok-build/crates/codegen/xai-grok-config/src/validation.rs:210`、`:17`、`:24` — `validate_requirements`；非 bool `fail_closed` 仅 warn
- `refs/grok-build/crates/codegen/xai-grok-config/src/macos_managed.rs:3`、`:34` — MDM 只读 admin-forced；不展开 `$VAR`
- `refs/grok-build/crates/codegen/xai-grok-config/src/loader.rs:42` — snippet-free TOML 错误
- `refs/grok-build/crates/codegen/xai-grok-config/src/remote_settings.rs:15`、`:213` — 未知键忽略；tolerant 跳过坏条目
- `refs/grok-build/crates/codegen/xai-grok-config/src/version_overrides.rs:2` — semver 门控 patch
- `refs/pi/packages/coding-agent/src/core/settings-manager.ts:144`、`:162`、`:195`、`:196` — 两层覆盖合并、scope、两个 settings.json 路径
- `refs/pi/packages/coding-agent/docs/configuration.md:3` — 项目配置在 project trust 之后加载
- `refs/pi/packages/coding-agent/docs/settings.md:3`、`:39`、`:45`、`:59`、`:129` — 项目覆盖全局、仅 agent-dir 可设的键、`defaultTools` 修饰符
- `refs/pi/packages/coding-agent/src/core/settings-schema.ts:491` — `additionalProperties: true`
- `refs/pi/packages/coding-agent/src/core/resolve-config-value.ts:140`、`:145`、`:189`、`:210`、`:231` — `!command`、缓存、缺失时报 env 名
- `refs/pi/packages/coding-agent/test/config-schemas.test.ts:35` — 5 份生成 schema 产物
- `refs/deepseek-harness/docs/config-catalog.md:2`、`:6`、`:8` — 生成 catalog、覆盖范围、`verify-config-catalog`
- `refs/deepseek-harness/packages/boot/app-boot/README.md:64`、`:65`、`:77`、`:56` — `.env`/patch 层、`--dump-config`、schema dump
- `refs/deepseek-harness/vendor/schemastery/src/index.ts:821` — 非 strict 合并额外字段
- `refs/deepseek-harness/docs/cordis-primer.md:39` — `!!js`
- https://crates.io/api/v1/crates/schemars — `schemars 1.2.3`（Rust 方案；Go 版用 `jsonschema/v6`）
- `[unverified]` — `issues/index.md` 列的 "pi `core/config.ts`"：`refs/pi/packages/coding-agent/src/core/config.ts` 不存在（`test -f` 失败）；同目录的 `config.ts` 实为 `refs/pi/packages/coding-agent/src/config.ts`，内容是安装方式/路径探测（`getAgentDir` 等），不是配置系统。本 issue 的 pi 证据改用 `settings-manager.ts`、`settings-schema.ts`、`resolve-config-value.ts` 与 `docs/configuration.md`/`docs/settings.md`。
- `[unverified]` — `issues/index.md` 的 "dsh `docs/config-catalog.md`" 存在且已引用；`issues/index.md` 未列但 0001 摘要提到 `docs/module-graph.md`，该文件不存在（见 0001 的 `[unverified]`）。

## 10. 风险与回滚 (Risks & rollback)

- **未知键硬错会打断已有配置**：这是有意为之（D7.3），但需要**迁移路径**——`wf config validate` 报错的
  `hint` 必须给出重命名建议（如 `compaction.reserve_tokens` → `compaction.reserveTokens` 的历史别名表，
  类似 pi 的 `migrateSettings`，`settings-manager.ts:399`）。若 rename 判断为高风险，可在 managed 层放
  `[policy] strict_unknown_keys = false` 作为**管理员**的临时豁免（仅 managed 层可设）。
- **managed 文件不可读**：选择 fail-closed（启动失败），而不是像 Grok `load_requirements_layer` 那样
  soft-fail 到 `None` 或 warn 后继续（`validation.rs:17`、`:122`）；因此运维要注意 `$WF_HOME/managed.toml`
  权限错误会阻止启动——错误消息必须指明路径与权限修复方法。
- **env 白名单过窄**：CI/沙箱里常用 env 传配置；白名单用 `WF_*` 前缀做扩展点，新增键通过 `core.config` 的
  allowlist 常量与测试 fixture 一起改，避免"隐式接受任意 env"。
- **回滚**：`core.config` 是 kernel（不可 disable）；回滚路径是删除/重命名有问题的层文件（或修 TOML），
  或把 `preset` 降回 `minimal`。没有运行期热重载，所以不存在"配置半应用"状态。
- **遗留/后续**：项目信任的判定与 UI 归 0602（managed policy & trust）；环境变量插值使用到的 provider key 归 0505；
  `[policy]` 段的语义（企业控制）主要在 0602 展开，本 issue 只定义 `pin` 机制与 managed 层加载；
  `wf config catalog` 文档生成与 0902 的 docs lint 对接。


### 实现进度（2026-12-22，第一增量）

已完成并对齐测试：

| 能力 | 落点 | 测试 |
|---|---|---|
| 四层合并 `env < user < project < managed` + provenance/overridden_by | `internal/wfconfig/load.go` | `TestFourLayerMerge` |
| managed pin 不可覆盖（`WF1011`） | `load.go` `collectPins/checkPins` | `TestManagedPinConflict` |
| `${VAR}`/`$VAR` 插值、managed 逐字、缺失 `WF1009` | `load.go` `interpolate` | `TestInterpolation` |
| 项目层信任门控 | `Load` `TrustProject` | `TestProjectLayerTrustGate` |
| 未知键 `WF1008`、未知 preset `WF1012`、插件 id 命名空间校验 | `validate.go` | `TestUnknownKeyAndPreset` |
| dump 脱敏 + `Secret` 类型 | `secret.go` | `TestDumpRedactsSecrets` |
| CLI：`wf config layers validate|dump|get|catalog` | `internal/wfcli/configcore.go` | `TestConfigLayersValidateAndGet`、`TestConfigLayersUnknownKey` |

尚未完成：每插件 `ConfigSchema` 与 `catalog --check`（AC-6）、preset→graph golden（AC-5）、
缺失必需键 `WF1010` 与完整 schema 属性测试（AC-3/10）、TOML 源行泄漏的专门回归（AC-9 的
错误消息目前只含 key 路径，尚无 fixture 断言）、`wf config validate/dump` 的最终命名统一
（当前保留 `wf config validate|dump` 给 provider 配置，四层入口在 `wf config layers`）。
