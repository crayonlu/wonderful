# 1101 — plugin system: on-demand tools, permissions, config-driven loading, discovery

| 字段 | 值 |
|---|---|
| ID | 1101 |
| 插件 id | *(cross-cutting; touches `tool.registry`, `mcp.client`, `core.registry`)* |
| 插件类型 | Platform |
| 里程碑 | M3 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0001（core.registry）, 0301（tool.registry）, 0603（mcp.client） |
| blocks | — |
| labels | `area:platform`, `type:design`, `sota:D8.1`, `sota:D8.2` |

## 1. 背景与目标

wf 的插件哲学是「一切皆插件，但每个插件都内建」：编译期策展、用户只启用/禁用/配置。
调研了市面上 5 个 agent 的插件/工具系统后，我们确认这套哲学是有意的取舍，但暴露了五个具体短板：

| # | 方向 | 现状 | 参照 |
|---|---|---|---|
| D1 | 工具按需检索（progressive disclosure） | 注册表里的工具**全部**进 `tools` 字段。连上 MCP 后 prompt 从 33 KB 涨到 261 KB（实测：145 个工具，vercel 一家 323 个） | Claude Code `ToolSearch`；grok/pi 未做 |
| D2 | 插件级权限声明 | 只有 `CapabilityMask`（fs/net/proc 粗粒度），没有 per-plugin 的可审计声明（哪些路径、哪些域名） | Codex 权限模型；Claude Code 项目信任 |
| D3 | 配置驱动的加载与依赖检查 | 有 `[plugins] preset/enable/disable`，但失败只给一条错误，没有「为什么这个插件没加载」 | Claude Code settings |
| D4 | 插件发现与文档 | `wf plugins list` 只有 id/kind/requires/features，没有配置 schema、权限、启用来源 | Cursor / Codex 的插件管理 |
| D5 | 外部插件加载 | 编译期内建；外部能力只能走 MCP | Claude Code 文件系统插件；MCP |

## 2. 参考实现剖析

- **Claude Code**：`ToolSearch` 把 MCP 工具折叠成检索式注入；settings.json 声明 enabled/disabled、权限 allow/deny、hooks；插件是文件系统目录（可第三方）。
- **grok-build**：MCP-first，启动即连接并把工具**全量**注入（实测 261 KB / 145 工具，其中 vercel 105 KB）；技能只注入一行摘要 + 按需 `use_skill`。
- **pi**：TS 内建 adapter，`packages/ai` 44 个 provider 模块；MCP 同样全量注入。
- **deepseek-harness**：provider-neutral 服务 + 可插拔 adapter，能力面最小。

**结论**：全量注入是 grok/pi 的共同缺陷（prompt 膨胀 → prefill 慢、成本高、选错工具）。Claude Code 的检索式注入是当前 SOTA，而它的「文件系统插件」与我们「编译期内建」的哲学冲突——这一条需要显式决策而不是照抄。

## 3. wonderful 的 SOTA 设计

### D1 工具折叠与检索（`tool.registry`）

**按来源折叠，不按数量乱折。**

- `wfcore.ToolDoc` 增加 `Description` 与 `Source`（`""` = 内建，`mcp:<server>` = 外部）。
- 注册表记录每个工具的 source（`RegisterFrom`），并维护 `activated` 集合。
- **折叠规则**：可延后工具（source 非空）数量 **> `fold_threshold`**（默认 32）时：
  - `Catalog()` 只返回内建工具 + 已激活的延后工具 + 一个合成的 `search_tools`；
  - 未激活的延后工具不进 `tools` 字段。
- `search_tools({query, limit})`：按 name/description/source 子串打分，返回匹配工具的完整 schema，并把它们**激活**（后续请求可见）。
- 低于阈值时行为完全不变（不引入额外一跳）。
- 输出上限与整形沿用 `tool.output`，避免检索结果本身撑爆上下文。

### D2 插件级权限声明（`core.registry`）

`PluginMeta.Permissions` 是**声明式、可审计**的权限集合，与既有 `Features`（粗粒度能力）互补：

```go
type Permissions struct {
    FSRead   []string // globs, e.g. "$WORKSPACE/**"
    FSWrite  []string
    NetHosts []string // e.g. "api.github.com", "*.example.com"
    Exec     bool     // spawns processes
    Secrets  bool     // reads credential store
}
```

- 触碰外部表面的插件必须声明：`mcp.client`（net + exec）、`tool.shell`（exec）、`tool.web_fetch`/`web_search`（net）、`env.ssh`（exec + net）、`provider.goai`（net + secrets）、`credentials.file`（secrets）。
- `wf plugins audit [--json]`：打印全量权限表，并标出**外部**插件（source 来自配置的 MCP server）中未信任的项。
- 信任：`[plugins] trusted = ["mcp.github"]`；`policy.plugin_trust = "enforce"` 时未信任的外部插件在 resolve 阶段返回 `WF1013`（默认 `"warn"`，只上报不阻断）。

### D3 配置驱动的加载与依赖检查（`core.registry`）

- `wf plugins plan [--config FILE] [--json]`：解析图并解释**每个**插件为什么在/不在图里：
  - `preset` / `enable` / `dependency:<id>` / `disabled` / `not-built-in` / `kernel`；
  - 列出 `missing_optional` 与 `unavailable`（编译期目录里有但没有 built-in）。
- 依赖错误信息带 `requires` 链：`plugin X requires Y (missing)`，而不是只报 X。

### D4 插件发现与文档（CLI）

- `wf plugins info <id> [--json]`：id、kind、version、abi、状态（enabled/disabled + 原因）、requires/optional、features、permissions、`ConfigSchema`（格式化）、对应 issue 文件。
- `wf plugins manifest [--json]`：机器可读的全量清单（供外部工具/文档生成），含 permissions 与 config schema 摘要。

### D5 外部插件加载：显式决策

**决策：不引入第二套 ABI。外部代码一律通过 MCP 进入。**

理由：
1. 我们已经实现了 MCP 客户端（stdio + Streamable HTTP + OAuth 2.1 + 注解分类），它天然就是「外部工具进程」的成熟协议，带 schema 协商、生命周期、重连。
2. 再定义一套 `wf.plugin.v1` 子进程协议会重复 MCP 的全部职责，并扩大攻击面（本地可执行 + 自研 RPC），收益为零。
3. 编译期策展保证静态二进制、可复现、无热路径动态加载——这是核心约束（`AGENTS.md` C-4）。

落地为 `docs/016-plugin-extensibility.md`（ADR），并让 `wf plugins manifest` 成为外部工具作者的目标合同。

## 4. 接口与契约

```go
// wfcore
type ToolDoc struct {
    Name        string
    Description string
    Source      string // "" = built-in, "mcp:<server>" = external
    Schema      json.RawMessage
}

type ToolDescriber interface{ Description() string } // optional

type Permissions struct {
    FSRead, FSWrite, NetHosts []string
    Exec, Secrets             bool
}

type PluginMeta struct {
    // ... existing ...
    Permissions Permissions
}

// wftool
func (r *Registry) RegisterFrom(source, name string, tool wfcore.Tool) error
// Options: FoldThreshold int, AlwaysVisible []string
```

配置：

```toml
[plugins]
trusted = ["mcp.github"]           # D2
[plugins.options."tool.registry"]
fold_threshold = 32                # D1
[plugins.options.policy]
plugin_trust = "warn"              # D2: warn | enforce
```

## 5. 验证方法

每条 AC 都由一个 Go 测试驱动**真实入口**，不 mock 被测对象本身：

- D1（折叠/检索）：`wftool.Registry` 的真实注册与 `ExecuteBatch`；引擎级用真实 `wfengine.RunTurn` 断言 `req.Tools`；MCP 级用真实子进程 MCP server + 真实 `wfcore.NewResolvedGraph(...).Instantiate()`。
- D2（权限/信任）：`PluginMeta.Permissions` 经 `wf plugins audit` 输出；信任门用真实 graph Instantiate 断言 `WF1013`。
- D3/D4（plan/info/manifest）：`wfcli.Run` 真实分发，JSON 反序列化后断言字段。

## 6. 测试方案

| 层 | 文件 | 覆盖 |
|---|---|---|
| 注册表折叠 | `tests/wftool/fold_test.go` | 阈值下/上、激活、未命中、禁用、always_visible、内建不折叠 |
| 引擎 wire | `tests/wfengine/fold_test.go` | 折叠后 `req.Tools` 只含内建 + `search_tools`；对照组不折叠时 60 个全发 |
| MCP 真实图 | `tests/wfmcp/plugin_test.go` | 真实子进程 server：Trust 门 `WF1013`、trusted 放行、`Source`/`Description`、`fold_threshold=1` 折叠与检索激活 |
| 信任纯函数 | `tests/wfmcp/trust_test.go` | warn/enforce、多 offender 单错、通配 |
| 配置信任 | `tests/wfconfig/trust_test.go` | 字面键/嵌套表两种 TOML、`[plugins] trusted` 通过 Validate |
| CLI | `tests/wfcli/plugins_info_test.go` | info/audit/manifest/plan 的字段与原因、ADR 存在 |

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 延后工具数低于阈值时 catalog 与折叠前一致，不出现 `search_tools`；内建工具永不折叠 | `TestCatalogUnfoldedBelowThreshold`、`TestBuiltinsNeverFold` | ✅ |
| AC-02 | 达到阈值时 catalog 只含内建 + `search_tools`；真实引擎请求同样收缩（对照组不折叠时全发） | `TestCatalogFoldsAboveThreshold`、`TestFoldedCatalogShrinksRequestTools`、`TestUnfoldedCatalogSendsEveryTool` | ✅ |
| AC-03 | `search_tools` 命中后返回完整 schema（含 source）并激活工具，下一次 catalog 可见 | `TestSearchToolsActivatesAndReturnsSchema` | ✅ |
| AC-04 | 未命中返回 `matched=0` 且不激活任何工具 | `TestSearchToolsNoMatch` | ✅ |
| AC-05 | 权限出现在 `wf plugins audit`；enforce 下未信任外部插件在 Init 前 `WF1013`，warn 下只上报 | `TestPluginsAuditListsPermissionsAndTrust`、`TestCheckTrustEnforceAndWarn`、`TestMcpTrustEnforceStopsGraph`、`TestMcpTrustedServerStartsGraph` | ✅ |
| AC-06 | `wf plugins plan` 为每个插件给出原因（preset/enable/dependency/disabled/kernel） | `TestPluginsPlanReasons` | ✅ |
| AC-07 | `wf plugins info <id>` 输出权限、config schema、启用来源；未知 id 非零退出 | `TestPluginsInfoShowsPermissionsAndSchema`、`TestPluginsInfoUnknownExitsNonZero` | ✅ |
| AC-08 | `wf plugins manifest --json` 覆盖全部已注册插件且可解析 | `TestPluginsManifestCoversEveryPlugin` | ✅ |
| AC-09 | 外部插件决策记录为 ADR 且含 Decision/MCP 说明 | `TestExternalPluginADRExists` | ✅ |
| AC-10 | MCP 工具带 `Source="mcp:<server>"` 与 server 提供的描述 | `TestMcpToolsCarrySourceAndDescription` | ✅ |
| AC-11 | 真实图里 `fold_threshold=1` 折叠单个 MCP 工具，检索后重新可见 | `TestMcpToolsFoldBehindSearchInRealGraph` | ✅ |
| AC-12 | 折叠可关闭（负阈值），`[plugins] trusted` 两种 TOML 写法都能读出，且通过 Validate | `TestFoldDisabledByNegativeThreshold`、`TestPluginTrustBothTableForms`、`TestTrustedListValidates` | ✅ |

## 8. 为什么这是 SOTA

1. **按来源折叠而非按总量**：内建工具再多也不引入检索跳，外部工具一多就折叠。Claude Code 的 ToolSearch 只处理 MCP 工具，语义一致；grok/pi 全量注入（实测 261 KB / 145 工具）。
2. **检索结果走同一条出口**：`search_tools` 的返回经过 `tool.registry` 的脱敏与 24 KB 整形，所以检索本身不会撑爆上下文——这是全量注入做不到的。
3. **权限是声明的、可审计的**：`wf plugins audit` 能枚举每一个触网/起进程的插件与每个已配置的 MCP server 的信任状态，而不是运行时才发现。
4. **信任门在正确的一层**：未信任的 MCP server 在 `Init` 里就被 `WF1013` 拦下，子进程不会被启动；`warn` 模式发 `PluginUntrusted` 事件而不是静默。
5. **plan 解释图**：`wf plugins plan` 给出 `preset:x` / `enable` / `dependency` / `disabled` / `kernel`，把「为什么这个插件没生效」从猜变成查。
6. **不引入第二套 ABI**：外部能力统一走 MCP（ADR 0006），保住静态二进制与可复现构建。

## 9. 溯源

- 折叠与检索：Claude Code 的 ToolSearch；本仓库实测 grok-build 请求体 `refs/grok-build/`（145 工具 / 261 KB）。
- MCP 全量注入对照：`refs/pi/packages/mcp`、`refs/grok-build/crates/xai-grok-mcp`。
- 权限模型：Codex 的权限声明与 Claude Code 的项目信任（`refs/claude-code-analysis`）。
- 配置分层：`refs/pi/packages/core` 的 settings 合并。

## 10. 风险与回滚

| 风险 | 缓解 |
|---|---|
| 折叠后模型不知道有某个工具 | `search_tools` 的描述写明「未列出的工具可检索」；未命中时返回 `deferred_total` 提示还有多少；阈值默认 32，小规模 MCP 不折叠 |
| 检索多一次往返 | 只有超过阈值才折叠；检索结果同样受限，不会二次膨胀 |
| 信任门误伤现有配置 | 默认 `warn`（只上报）；`enforce` 需显式开启，且可用 `mcp.*` 通配一键信任 |
| 阈值语义边界 | `fold_threshold` 为「达到即折叠」（`>=`），`0` 用默认 32，负数关闭 |
| 回滚 | `fold_threshold = -1` 关闭折叠；`plugin_trust = "warn"` 关闭门禁；两者都不改存储格式 |
