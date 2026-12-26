# 0501 — approval.policy: 审批策略（yolo/ask）

<!-- 规格文档：一切都插件，但所有插件内置、编译期静态注册。正文中文，代码英文。 -->

| 字段 | 值 |
|---|---|
| ID | 0501 |
| 插件 id | `approval.policy` |
| 插件类型 (PluginKind) | ApprovalPolicy |
| 里程碑 | M5 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | #0301 |
| blocks | — |
| labels | `area:safety`, `type:plugin`, `sota:D6.2` |

## 1. 背景与目标

headless harness 没有可依赖的 tty：当模型发起 `write_file` / `edit_file` / `run_shell`，工具执行管线必须在调用内核句柄之前同步得到一个确定决策。当前工具注册表（#0301）只有 schema 校验与并行调度，没有把「谁能放行」抽象成可替换策略插件；结果是（a）CI 中策略随环境变量漂移，同一 session 无法复现；（b）交互前端若不可达，只能靠约定默认的「先斩后奏」；（c）审批状态不可观察，headless 消费者无法在 NDJSON 事件流里看到「正在等待人」和「已拒绝」。

本 issue 交付 `approval.policy`：按 action 给出 `allow` / `deny` / `ask` 三类决策；`ask` 必须阻塞写类工具直到收到 `y` / `n`（或 run 被取消）；非 tty 采用确定策略（默认拒绝 + 预设允许清单），绝不静默降级为放行；每一次决策都作为 `CapabilityEvent` 发布，可回放、可断言。对应记分卡 D6.2（`docs/006-sota-scorecard.md:81`）。

## 2. 参考实现剖析

- **grok-build**：权限规则把决策建成枚举 `Decision { Allow, Ask, FollowupMessage, Reject, PolicyDeny, Cancelled }`（`refs/grok-build/crates/codegen/xai-grok-permission-rules/src/types.rs:29`），默认 `prompt_policy: PromptPolicy::Ask`（`refs/grok-build/crates/codegen/xai-grok-permission-rules/src/types.rs:91`）。gate 层进一步带来源：`GateDecision { Reject, AskRuleMatch, AskFailClosed }`（`refs/grok-build/crates/codegen/xai-grok-permission-rules/src/policy.rs:25`），并规定优先级 `Reject > rule-match Ask > fail-closed Ask`（`refs/grok-build/crates/codegen/xai-grok-permission-rules/src/policy.rs:57`）。可借鉴的是「枚举 + 单一归约函数」；不足是决策面向交互式 shell gate，未规定无 tty 时的确定性落点。
- **claude-code-analysis**：sandbox 的 auto-allow 不是免审通行证——先检查整条命令的显式 deny，再逐 subcommand 检查 deny / ask，最后才返回自动放行（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:560`、`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:570`、`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:588`）；`autoAllowBashIfSandboxed` 还要求「sandbox 已启用 + 已开启 + 命令确实进沙箱」三重条件（`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:530`）。工具层把 `allow` / `deny` / `ask` 在 PreToolUse 汇总（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:308`）。可借鉴的是决策顺序；其落地依赖 UI 弹窗与 `excludedCommands` 便利豁免（后者明确不是安全边界，`refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:139`）。
- **pi**：项目信任在加载项目资源前先询问并持久化（`refs/pi/packages/coding-agent/src/core/project-trust.ts:26`），说明「首次运行需确认」是可行的先验，但不是按 action 的审批策略。
- **deepseek-harness**：插件可替换权限链路，但策略来源分散在 profile/bundle 中；其 churn 正是我们要用「编译期固定策略插件 + 静态配置」规避的对象（`refs/deepseek-harness/packages/credentials/README.md:12` 展示的配置只含名字、值在插件内的分工可借鉴）。

小结：参考把决策建模得不错，但都假设有交互面；我们把优先级归约做成 interface 契约，并为「无交互面」规定可测试的唯一默认。

## 3. wonderful 的 SOTA 设计

`ApprovalPolicy` 是内核 interface，实现内置（`approval.yolo`、`approval.ask`），配置选择启用哪一个；未知 id 启动即 `WF1xxx`，不静默 fallback（`docs/003-plugin-abi.md:44`）。

决策模型：

- `Action` 携带 `kind`（`FsWrite` / `FsEdit` / `ShellRun` / `NetEgress` / `McpCall`）、规范化目标、发起 turn 与 tool_call id。
- `Decision{Kind: Allow | Deny(reason) | Ask(ticket, ttl)}`；`ask` 只阻塞，不排队执行，也不先写后问。
- 优先级归约单函数：`Deny > Ask > Allow`，与 grok 的 `Reject > Ask > Allow` 同构但额外固定「冲突时最严者胜」。
- `ask` 的执行路径：工具线程持有一个 `oneshot` 等待槽；前端通过 JSON-RPC / stdin 回答 `y` / `n`；run 取消时槽关闭并产出 `ToolResult` 错误（保证不产生 orphan call，`docs/002-architecture.md:76`）。
- 非 tty：`stdin` 不是终端、且无 `interop` 前端注册审批通道时，启用 `headless_default = deny`；只有 `[approval.allow]` 预设清单（精确 tool + 路径/命令 glob）命中才 `allow`。该判定是纯函数，可被 L1 单测穷举。
- 事件化：`ApprovalRequested` / `ApprovalResolved{answer}` / `ApprovalDenied` 作为 `CapabilityEvent` 发布，headless `stream-json` 可观察；事件不携带 secret。
- 错误码：`WF6001` 需要审批但无通道、`WF6002` 用户拒绝、`WF6003` 审批通道关闭/超时取消。全部走统一 retry 分类（不可重试）。

相对参考更强/更严：参考把「沙箱内自动放行」和「用户批准」混在同一条链里；我们把沙箱（`sandbox.default`，#0502）与审批拆成两个 seam：沙箱负责能力收窄，审批负责人的意志，`ask` 时两者都未放行则绝不执行。

## 4. 接口与契约

```go
// wf-core/approval (sketch)
type Action struct {
	Kind       ActionKind // FsWrite | FsEdit | ShellRun | NetEgress | McpCall
	Target     string     // normalized path / command / server::tool
	TurnID     uint64
	ToolCallID string
}

type Decision struct {
	Kind   DecisionKind // Allow | Deny | Ask
	Reason string       // set when Kind == Deny
	Ticket uint64       // set when Kind == Ask
}

type ApprovalPolicy interface {
	Plugin
	Decide(action *Action, cx *ApprovalCtx) Decision // pure function
	OnAnswer(ctx context.Context, ticket uint64, answer Answer) error
}

type ApprovalCtx struct {
	HasTTY  bool
	Channel *ApprovalChannel
}
```

不变量：
1. `decide` 必须是纯函数；相同 `(action, ctx)` 永远返回相同 `Decision`。
2. `ask` 返回后工具不得触达 `CapabilityHandle`，直到 `on_answer(..., Yes)`。
3. `No` / 通道关闭 → 必须写一条 `ToolResult{is_error:true}`。
4. 事件只在决策落定时发一次，ticket 在同一 run 内单调递增。

```toml
[plugins]
enable = ["approval.ask", "sandbox.default"]

[approval]
mode = "ask"                # yolo | ask
headless_default = "deny"   # deny | allow（allow 需显式写明，CI 禁用）

[approval.allow]
tools = ["tool.todo"]
paths = ["/tmp/wf-scratch/**"]
commands = ["git status"]
```

事件 schema（`wf.event.v1` 的 `CapabilityEvent` 子类型）：

```json
{"type":"capability","seam":"approval/decide","action":"shell/run","decision":"ask","ticket":7}
```

## 5. 验证方法

证明四件事：（1）优先级归约对任意规则组合取最严；（2）`ask` 期间目标文件字节不变、shell 未启动；（3）非 tty 无白名单时 100% 拒绝，且与是否安装交互前端无关；（4）每次决策恰好一条事件、ticket 单调。用 L2 conformance 覆盖（1），L3 假 provider 脚本驱动一次带 `edit_file` + `run_shell` 的 turn 覆盖（2）（4），L4 真二进制 + PTY/非 PTY 双跑覆盖（3），L7 proptest 随机规则集覆盖归约结合律。

## 6. 测试方案

- **L1 单测**：`TestDecisionRankDenyOverAskOverAllow`、`TestHeadlessDefaultDenyPureFunction`、`TestTicketMonotonic`、`TestAllowlistMatches`。
- **L2 一致性**（`ApprovalPolicy` conformance）：`TestConformanceAskBlocksUntilYes`、`TestConformanceDenyClosesToolResult`、`TestHeadlessDeniesWriteEditShell`。
- **L3 集成（注册表级）**：`TestApprovalEventsPairWithToolCalls`、`TestHeadlessAllowlistExecutes`。
- **L4 真二进制 e2e**：`TestE2ETtyYesExecutes`、`TestE2ENoTtyDeniesWithoutAllowlist`、`TestE2ENoTtyAllowlistExecutes`。
- **L5 确定性**：`TestTicketMonotonic`（ticket 严格递增）、`TestApprovalEventsPairWithToolCalls`（每个决定恰好一条终结事件）。
- **L6 故障注入**：`TestApprovalChannelDropsBeforeAnswer`（通道关闭 → `WF6003`，工具不执行）。
- **L7 property**：`TestProptestCombineIsAssociativeAndStrictest`（500 组随机三元组）。
- **L8 benchmark**：`BenchmarkDecide` 4.5 ns/op（目标 < 10 µs）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | `Decision` 优先级对任意规则组合取最严且结合律成立；`ask` 期间工具未被调用（目标文件 hash 不变、shell 未启动） | `TestDecisionRankDenyOverAskOverAllow`、`TestProptestCombineIsAssociativeAndStrictest`、`TestConformanceAskBlocksUntilYes` | ✅ |
| AC-02 | 回答 `y` 后工具才执行；回答 `n` / 通道关闭后产生一条 `is_error=true` 的 `ToolResult`，工具调用无 orphan | `TestE2ETtyYesExecutes`、`TestConformanceDenyClosesToolResult`、`TestApprovalChannelDropsBeforeAnswer` | ✅ |
| AC-03 | 非 tty、白名单为空时 `write`/`edit`/`run_shell` 全部 `WF6002`，退出码稳定；白名单命中才放行 | `TestE2ENoTtyDeniesWithoutAllowlist`、`TestHeadlessDeniesWriteEditShell`、`TestE2ENoTtyAllowlistExecutes`、`TestHeadlessAllowlistExecutes` | ✅ |
| AC-04 | 每次决策恰好一条终结事件，ticket 在 run 内严格递增 | `TestTicketMonotonic`、`TestApprovalEventsPairWithToolCalls` | ✅ |
| AC-05 | 判定开销 < 10 µs | `BenchmarkDecide`（4.5 ns/op） | ✅ |
| AC-06 | 无 tty 时 JSON-RPC/ACP 前端可经 `ApprovalSink` 收到 ticket，`session/approval_resolve` 驱动 `Broker.Resolve`：allow 放行、deny 以 `WF6001` 拒绝 | `TestFrontendHookAllowsWithoutTTY`、`TestFrontendHookDenyBlocksTool`、`TestNoFrontendHookKeepsHeadlessDeny`、`TestApprovalRoundTrip`、`TestAcpCLIApprovalRoundTrip`、`TestRunApprovalSinkAllowsWrite`、`TestRunApprovalSinkDeniesWrite` | ✅ |

## 8. 为什么这是 SOTA

| 轴 | grok-build | claude-code-analysis | wonderful（本 issue） |
|---|---|---|---|
| 决策模型 | 枚举 + 来源级归约（`types.rs:29`、`policy.rs:57`） | `allow`/`deny`/`ask` 在 PreToolUse 汇总（`04b:308`） | 同样严格，且归约是 conformance 契约 |
| 无交互面 | 未规定 | 依赖 UI 弹窗 | 确定默认拒绝 + 预设白名单，可断言 |
| 可观察性 | 无 headless 事件契约 | 无 | 事件化，纳入 replay |

对应 `docs/006-sota-scorecard.md:81` 的 D6.2：目标「ask blocks write/shell until answered」由 AC-01/02 机械验证，而非声明。与 #0502 组合后，我们同时满足 D6.1 与 D6.2，两个 seam 互不绕过——这是参考实现里看不到的解耦。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-permission-rules/src/types.rs:29` — `Decision` 枚举含 `Allow`/`Ask`/`Reject`/`PolicyDeny`。
- `refs/grok-build/crates/codegen/xai-grok-permission-rules/src/types.rs:91` — 默认 `PromptPolicy::Ask`。
- `refs/grok-build/crates/codegen/xai-grok-permission-rules/src/policy.rs:25` — gate 决策带 `AskRuleMatch` / `AskFailClosed` 来源。
- `refs/grok-build/crates/codegen/xai-grok-permission-rules/src/policy.rs:57` — 优先级 `Reject > Ask > fail-closed Ask`。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:530` — auto-allow 需要三重条件。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:560` — 先检查显式 deny。
- `refs/claude-code-analysis/analysis/04e-sandbox-implementation.md:570` — compound command 逐 subcommand 检查。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:308` — PreToolUse 汇总三种决策。
- `refs/pi/packages/coding-agent/src/core/project-trust.ts:26` — 首次项目信任确认文案（本地先验，非按 action 审批）。
- `docs/006-sota-scorecard.md:81` — D6.2 基线与目标。
- [unverified] grok 在无 tty 的 headless 模式下审批的确切退化行为：源码快照只给出 gate 决策，未给出无交互通道时的最终落点；本文按 scorecard 基线「Grok Build approvals」描述，未据此推断其具体默认值。

## 10. 风险与回滚

- **死锁**：`ask` 等待槽若无取消路径会挂死 run；缓解：ttl + run cancellation token 都关闭槽，并强制产出 `ToolResult`（AC-02）。
- **白名单过宽**：`headless_default=allow` 会绕过默认拒绝；缓解：CI 配置 lint 拒绝该值，托管层（#0602）可钉死 `deny`。
- **事件破坏下游**：新增 `CapabilityEvent` 子类型需要 `wf.event.v1` schema 版本评审；消费者按未知类型忽略，严格消费者在 CI 校验 schema。
- **回滚**：配置切到 `approval.yolo` 可立即恢复非阻塞路径；再不行物理禁用插件（注册表会拒绝启用依赖它的 shell 工具，须同时切换 preset）。遗留项：审批答案是否跨 session 持久化留到 #0602 的托管策略决策。

## 11. 实现差异与遗留

1. **一个插件 id、两种模式**：落地为 `approval.policy` + `[approval] mode = "ask" | "yolo"`，而不是两个插件 id。注册表允许多个同 kind 插件，但两条 guard 同时存在会让 `yolo allow` 与 `ask deny` 的组合语义变得难以解释；单插件 + 显式模式是确定的。顺带修掉了 `ci`/`coding` preset 里指向不存在的 `approval.ask` 的引用。
2. **`Decide` 是纯函数，ticket 由执行层分配**：`Decide` 只看 `(action, ctx)`，返回 `allow`/`deny`/`ask`，不分配 ticket、不阻塞。guard 在收到 `ask` 后才开 ticket、发事件、等待答案。这样"纯函数"与"必须阻塞"两个要求不再冲突。
3. **三类 action 的映射**：`write`→`fs_write`、`edit`→`fs_edit`、`run_shell`→`shell_run`、`web_fetch`/`web_search`→`net_egress`、`mcp__*`→`mcp_call`；其余工具（读、todo、ask_user 等）不进入审批，也不产生事件。
4. **三个错误码分工**：`WF6002` = 无交互通道（headless 默认 deny），`WF6001` = 人明确拒绝，`WF6003` = 通道关闭/取消。三者都不可重试。
5. **事件语义**：每次决策恰好一条终结事件——允许是 `ApprovalResolved{Decision:allow}`，拒绝是 `ApprovalDenied`，ask 在答案落定时发 `ApprovalResolved{Ticket, Decision, Answer}`；`ApprovalRequested` 只在 ask 时、阻塞前发出，用来给前端提示。ticket 在同一进程内严格递增。
6. **guard 必须组合而不是替换**：`wfplan` 之前用 `SetWriteGuard` 会清掉别的 guard。落地时 `tool.todo` 改用 `AddWriteGuard`，审批与 plan gate 同时生效——这个 bug 是 e2e 测试发现的（headless preset 含 `tool.todo`，它的 Init 在审批之后执行，把审批 guard 覆盖了）。
7. **白名单用 doublestar**：`paths`/`commands` 支持 `**`，`tools` 是精确工具名。命令按原始字符串匹配（不做 shell 解析）。
8. **交互答案器：stdin 与 JSON-RPC/ACP 前端**：当 stdin 是 tty（或 `WF_APPROVAL_TTY=1`）时，插件启动一个 goroutine 读 `y`/`n`。无 tty 时，in-process 前端可通过 `wfapproval.SetFrontendHook`（由 `wfrun.Run` 的 `ApprovalSink` 安装）接收 `ApprovalRequested` 的 ticket 并回答；`wf acp` 把它映射为 `session/approval` 通知与 `session/approval_resolve` 方法（BF-0501-FRONTEND）。策略本身不变，仍经 `Broker.Resolve` / `ApprovalPolicy.OnAnswer` 落答案。
9. **`yolo` 永不默认**：默认是 `ask` + `headless_default=deny`。托管层（#0602）可以把 `[approval] mode` 与 `headless_default` 锁死，这样项目配置无法把 deny 改成 allow。
10. **遗留**：审批答案不跨 session 持久化（issue §10 已把这条留给 #0602）；`readOnlyHint` 之类的工具注解未参与判定（审批只看 action kind）。
