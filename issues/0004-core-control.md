# 0004 — core.control: headless 控制接口（typed operations）

| 字段 | 值 |
|---|---|
| ID | 0004 |
| 插件 id | `core.control` |
| 插件类型 (PluginKind) | ControlInterface |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0102, #0105 |
| blocks | #0701, #0702, #0802 |
| labels | `area:kernel`, `type:plugin`, `d8` |

## 1. 背景与目标

headless 没有用户交互：没有人在终端里敲 `/compact`。调用方是脚本、CI、SDK、另一个 agent —— 它们要的是**可编程、结构化的接口**，不是给文本框用的斜杠语法。因此 wonderful 的 headless 控制面必须是一个 typed operation interface：`op id + 结构化 args → 结构化 result / 结构化 error`，可枚举、可校验、可版本化。

参考里也是这个分野：headless 的 RPC/SDK 是 typed 的（pi 的 `RpcCommand` 联合类型；dsh 的 JSON-RPC 方法表），而 slash command 是 UI 层的词法糖（grok 的 pager builtin 只在 pager；dsh ACP 明确把 commands 划出协议面）。本 issue 把它固化为架构：**`core.control` 是唯一的 headless 命令面；`ui.commands`（0802）的 slash 只是 TUI 的别名映射，不进入 headless 输入路径。**

目标：定义 `wf.control.v1` 操作目录与 `ControlOp` interface / `Dispatch` 入口；所有非交互入口（CLI 动词、JSON-RPC SDK、ACP）都经由它；不解析任何 slash 语法。

## 2. 参考实现剖析

- **pi**：headless 走 `RpcCommand` —— 按 `type` 字面量判别的 tagged union，不是斜杠字符串：`prompt`/`steer`/`follow_up`/`abort`（`refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:22`–`:25`）、`get_state`（`:30`）、`set_model`（`:33`）、`compact`（`:47`）、`get_commands`（`:74`）；联合定义见 `:20`，`RpcCommandType = RpcCommand["type"]` 见 `:303`。`get_commands` 返回的 `RpcSlashCommand` 只是"可经 prompt 调用"的名字清单（带 source）——slash 名是 UI 概念，headless 的直接调用是 typed message。
- **deepseek-harness**：SDK 是 JSON-RPC 2.0（每行一帧）方法表：`initialize`、`session/prompt`、`session/query`、`session/resume`、`session/wait`、`shutdown` 等（`refs/deepseek-harness/packages/sdk/protocol/README.md:42`–`:49`）。文档明确：`session/prompt` "queues content blocks **without native slash-command routing**; runtime skill recognition still applies"（`:67`）—— SDK 层根本没有 slash 解析。ACP 服务端也只暴露标准 `session/update` 语义（`refs/deepseek-harness/packages/acp/acp/README.md:102`），且明确 commands 不在标准面内（`:175`）。
- **grok-build**：命令来自 "shell builtins（agent backend）+ pager builtins（pager frontend）"（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:5`）——pager builtin 属于 UI 层；跨进程面是 `xai-acp-lib` 的 typed `AcpClientMessage` 方法（`refs/grok-build/crates/codegen/xai-acp-lib/src/message.rs:199`）。佐证：backend 语义要有 backend 的 typed 入口，slash 只是 pager 的输入语法。
- **claude-code-analysis**：命令面由 101 个 `src/commands/` 条目构成，`COMMANDS = memoize(...)` 集中注册（`refs/claude-code-analysis/src/commands.ts:258`）；命令与 UI 组件交织、没有独立的可编程操作接口 —— 正是要避免的形态。

小结：参考里 headless/SDK 面原本就是 typed 的；"slash command" 只活在 UI。wonderful 把这条界线写成架构：**headless = `core.control` typed ops；slash = `ui.commands` 的前端绑定**。

## 3. wonderful 的 SOTA 设计

- **`wf.control.v1`**：版本化的操作目录 `[]OpSpec`。每个 `OpSpec` 带 `ID`、`Summary`、`ArgsSchema`（JSON Schema）、`ResultSchema`、`Mutates bool`、`Capability *Capability`（可空）、`Owner IssueID`、`AvailableIn []Surface`（`cli | sdk | acp`）。
- **`ControlOp` interface**：每个 op 是一个内置插件（向 0001 的 registry 注册）。`Dispatch(ctx, op, args) (Value, error)` 是唯一入口；strict schema 校验（未知字段拒绝、缺必填拒绝）；错误带稳定码：`WF8101` 未知 op / `WF8102` 参数非法 / `WF8103` 不可用 / `WF8104` 无权限。
- **一处定义，多处暴露**：`wf op list --json` / `wf op describe <id>` 由同一个 `Ops()` 生成；SDK 方法、ACP method、CLI `wf op call <id> --json` 全调 `Dispatch`。CLI 的 convenience 子命令（如 `wf session list`）是 op 的薄糖，不另写语义。
- **headless 不解析 slash**：`wf run --prompt "/compact"` 的 `/compact` 当普通用户文本（payload）发送，绝不触发命令；不存在"headless 版 slash"。语义只在 `core.control` 定义；0802 的 TUI slash 通过静态 `SlashCommand → op` 绑定调用。
- **只收非交互 op**：不含 `/theme` `/vim-mode` 之类纯 UI 命令；`ask_user` 这类交互原语由显式参数/策略表达（见 0306），不向"用户"弹问题。
- 相对参考更强：pi 的 RPC union 是类型级但不可发现（无 schema 输出）；dsh SDK 方法表是线协议但覆盖面窄；grok 无机器可读 op 目录。`wf.control.v1` 是**可自描述、可快照、可 schema 校验的 op 目录**，并且是 CLI / SDK / ACP / TUI 的同一真源。

### v1 op 目录（必须齐；family → op ids）

| family | op ids |
|---|---|
| turn | `turn.submit` `turn.steer` `turn.follow_up` `turn.interrupt` |
| session | `session.list` `session.get` `session.new` `session.resume` `session.fork` `session.clone` `session.rename` `session.delete` `session.export` `session.import` |
| context | `context.status` `context.compact` |
| model | `model.list` `model.set` `effort.set` `thinking.set` |
| plan | `plan.enter` `plan.view` |
| memory | `memory.search` `memory.add` `memory.flush` |
| orchestration | `goal.set` `goal.pause` `goal.resume` `goal.clear` `schedule.add` `schedule.list` `schedule.remove` `workflow.run` |
| extensions | `skill.list` `mcp.list` `hooks.list` |
| diagnostics | `doctor.run` `usage.get` `cost.get` |
| introspection | `op.list` `op.describe` |

每项的 `owner` 在 registry 里指明（如 `context.compact`→0202、`memory.search`→0204、`goal.set`→0403、`workflow.run`→0402）。

## 4. 接口与契约

```go
// sketch — wfcore/control
const ControlSchema = "wf.control.v1"

type OpSpec struct {
    ID           string          // "context.compact"
    Summary      string
    ArgsSchema   json.RawMessage // JSON Schema
    ResultSchema json.RawMessage
    Mutates      bool
    Capability   *Capability     // FsWrite | Net | ProcSpawn | Secrets
    Owner        string          // issue id
    AvailableIn  []Surface       // Cli | Sdk | Acp
}

type ControlOp interface {
    Spec() OpSpec
    Invoke(ctx context.Context, args json.RawMessage, cx *ControlCtx) (json.RawMessage, error)
}

func Ops() []OpSpec // 唯一目录（快照校验）
func Dispatch(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error)
```

wire（SDK / ACP 复用）：

```json
{"control":"wf.control.v1","id":7,"op":"session.fork","args":{"session":"..."}}
{"id":7,"ok":true,"result":{"session":"..."}}
{"id":7,"ok":false,"error":{"code":"WF8102","message":"...","hint":"..."}}
```

不变量：`Ops()` 的 id 唯一且与快照一致；`ArgsSchema` 校验严格（unknown field 拒）；`Mutates` 的 op 必须写 `SessionEvent` 且 replay 可重建；`Capability` 声明的权限由 0501/0502 强制；所有 `AvailableIn` 的表面都调同一 `Dispatch`。

## 5. 验证方法

- 快照：`control/ops.snapshot` 与 `Ops()` 逐行一致（id、schema 摘要、mutates、owner）。
- schema：对每个 op 用合法/非法样例断言接受/拒绝（`WF8102`）；unknown op → `WF8101`。
- 反 slash：`wf run --prompt "/compact"` 断言没被当命令（无 compact 事件，文本原样）；不存在 `wf slash` 这类路径。
- 绑定闭环：遍历 0802 的 `registry()` 每条 `op` 字段，断言在 `Ops()` 中存在（无 orphan）。
- 可发现性：`wf op list --json` 可解析且字段稳定；`wf op describe context.compact` 带 args_schema。

## 6. 测试方案

- L1：`TestControlOpCatalogSnapshot`（含 UPDATE_GOLDEN 更新）、`TestControlArgsSchemaStrict`（遍历 41 个 op 注入未知字段，断言 `WF8102` 且 spy handler 调用数为 0）、`TestControlUnknownOpError`、`TestControlOpIDsUniqueAndComplete`。
- L3：`TestControlWireRoundtrip`、`TestControlRandomArgsNeverPanic`。
- L4：`TestControlOpDiscoveryCLI`（真二进制 `wf op list/describe`）、`TestHeadlessSlashInputIsText`（`tests/wfrun`：prompt `/compact` 原样进模型且无 compaction 条目）。
- L6：`TestControlCapabilityAndReplay`（`WF8104` 拒绝、重放与存储状态等价）。
- 线协议：`TestControlWireRoundtrip`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0004-1 | `Ops()` 覆盖 §3 的 v1 op 目录（10 个 family，共 41 个 id）；`ops.snapshot` 与 `Ops()` 一致 | `TestControlOpCatalogSnapshot`、`TestControlOpIDsUniqueAndComplete` | ✅ |
| AC-0004-2 | 每个 op 有 args/result schema、mutates、capability、owner；非法 args 返 `WF8102` 且不执行 | `TestControlArgsSchemaStrict`、`TestControlRandomArgsNeverPanic` | ✅ |
| AC-0004-3 | 未知 op 返 `WF8101`，不 fall through，不落成模型文本 | `TestControlUnknownOpError` | ✅ |
| AC-0004-4 | headless 不解析 slash：`wf run --prompt "/compact"` 原样进模型，不产生 compaction 条目 | `TestHeadlessSlashInputIsText` | ✅ |
| AC-0004-5 | 绑定闭环：不存在 slash 形式的 op；CLI/SDK 只通过 Dispatch 暴露（0802 TUI 尚未存在，落地后在此测试上补绑定表） | `TestControlBindingClosure` | ✅ |
| AC-0004-6 | `wf op list --json` / `wf op describe <id>` 返回稳定机器可读 schema（含 args_schema） | `TestControlOpDiscoveryCLI` | ✅ |
| AC-0004-7 | 未声明 capability 的调用被拒 `WF8104`；已执行的 mutates op 写 durable control 条目且 `ReplayState` 与存储状态一致 | `TestControlCapabilityAndReplay` | ✅ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D8（interop）。参考只有 pi 的 RPC union 是类型级（不可发现、无 schema 输出）；dsh SDK 方法表是线协议但覆盖面窄；grok 没有机器可读 op 目录；claude code 的命令深绑 UI。wonderful 的 `wf.control.v1` 把**可发现、可校验、可快照、唯一真源**的 typed 操作接口作为 headless 的命令面，并让 TUI slash 只做静态绑定（0802）—— 没有用户交互的 headless 里没有任何 slash 语法。

## 9. 溯源

- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:20` — `RpcCommand` 联合类型。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:22`–`:25` — prompt/steer/follow_up/abort。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:30` — `get_state`。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:33` — `set_model`。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:47` — `compact`。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:74` — `get_commands`。
- `refs/pi/packages/coding-agent/src/modes/rpc/rpc-types.ts:303` — `RpcCommandType`。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:42`–`:49` — SDK method table。
- `refs/deepseek-harness/packages/sdk/protocol/README.md:67` — `session/prompt` "without native slash-command routing"。
- `refs/deepseek-harness/packages/acp/acp/README.md:102` — ACP 只暴露标准 update。
- `refs/deepseek-harness/packages/acp/acp/README.md:175` — commands 不在 ACP 标准面。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:5` — shell builtins + pager builtins 两来源。
- `refs/grok-build/crates/codegen/xai-acp-lib/src/message.rs:199` — `AcpClientMessage` 方法。
- `refs/claude-code-analysis/src/commands.ts:258` — `COMMANDS = memoize(...)` 注册。

## 10. 风险与回滚

- 风险：op 目录漂移。缓解：`control/ops.snapshot` + CI 快照校验；增删改必须改 issue。
- 风险：把 slash-only 的命令误入 op 目录（如 `/theme` `/vim-mode`）。约束：只收非交互行为，UI-only 留 0802。
- 风险：op 与 CLI 子命令双重语义。约束：CLI 子命令只是 `Dispatch` 的薄糖，测试断言同源。
- 回滚：`core.control` 在 headless profile 是必需插件（不可 disable）；emergency 时 `wf run` 只走 prompt/turn 最小路径，`wf doctor` 报「control interface unavailable」。后续：扩展 `wf.control.v1.x`，版本号随 schema 演进。

## 11. 实现差异与遗留

1. **op 数是 41，不是 45**：§3 表内 10 个 family 的实际 id 数是 41（turn 4 + session 10 + context 2 + model 4 + plan 2 + memory 3 + orchestration 8 + extensions 3 + diagnostics 3 + introspection 2）。
2. **两个 tier 的 op**：目录 41 个全部可发现、strict schema 校验、capability 门禁。有真实执行体的是会话/状态/自省类（`session.*`、`model.set`、`effort.set`、`thinking.set`、`goal.*`、`context.status`、`doctor.run`、`mcp.list`、`hooks.list`、`op.*`），它们写入 durable `control` 条目和 `wf.control` 文档（单次 Commit）。其余（`turn.*`、`plan.enter`、`context.compact`、`memory.*`、`schedule.*`、`workflow.run`、`skill.list`、`usage.get`）接受外部 seam（`ControlCtx.Turn/Plan/Memory/...`）；seam 未挂载时返回 `WF8103` 而不是伪造成功。接线登记为 `BF-0004-SEAMS`。
3. **重放语义**：`ReplayState` 对日志中的 `control` 条目做纯 fold（`fold`），与 `applyMutate` 内执行的转换一一对应；AC-7 断言 `ReplayState == StoredState`。`session.fork`/`clone` 只在日志里记录 lineage，不改变源会话 fold。
4. **`core.control` 在 `headless` preset 且不可 disable**：`graph.go` 对 `core.control` 的 Disable 忽略（与 `core.registry` 同级）。
5. **AC-5 的 0802 约束**：0802（TUI slash 映射）尚未实现，所以没有 TUI registry 可遍历；当前测试断言 op 目录中无 slash 形式 id。0802 落地后需在此 AC 上补"逐条绑定"断言。
6. **提供的能力门**：`ControlCtx.Caps` 由调用方传入。CLI `wf op call` 默认给满本机能力（本机脚本场景）；服务端可通过 `ControlCtx.Caps` 收紧。

## 12. Dogfooding 修正（诊断与文案）

- `wf plugins graph` 在无 `--config`/`WF_CONFIG` 时只显示 `core.registry`，与 `wf run` 实际加载的 headless+用户配置不一致；现在按 `--config` → `WF_CONFIG` → 用户配置 → headless preset 解析。
- `wf --help` 漏了 `workflow`、`schedule` 与新的 `run` flag，已同步。
