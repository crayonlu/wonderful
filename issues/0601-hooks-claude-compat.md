# 0601 — hooks.claude-compat: Claude 兼容生命周期 hooks

| 字段 | 值 |
|---|---|
| ID | 0601 |
| 插件 id | `hooks.claude-compat` |
| 插件类型 (PluginKind) | Hook |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | #0102, #0301 |
| blocks | — |
| labels | `area:extensibility`, `type:plugin`, `sota:D7.4` |

## 1. 背景与目标

用户已有 Claude Code 风格的 `~/.claude/settings.json` hooks（PreToolUse 校验、PostToolUse 反馈、Stop 验证）；要求 wonderful 能直接消费这些配置，而不是让用户重写一套。同时 headless 下 hook 出错不能把 run 拖死：必须 fail-open，只有「健康的 deny」才阻断。

本 issue 交付 `hooks.claude-compat`：支持 Claude 13 个经典事件（`refs/claude-code-analysis/src/utils/settings/settings.ts:595`），并扩展 `PreModelRequest` / `PostModelResponse` / `Interrupt` / `SubagentStart` / `SubagentStop` 等生命周期；`PreToolUse` 是唯一可阻断的工具事件（exit 2）；错误 fail-open；同一事件的多个 hook 链式传递 `updatedInput`；兼容 Grok 的 camelCase 事件名别名（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:69`）。对应 D7.4（`docs/006-sota-scorecard.md:96`；该行的 issue 列写 `0601/0602`，本 issue 承担 hooks 一半，config layering 在 #0602）。

## 2. 参考实现剖析

- **claude-code-analysis**：经典 hook 事件集合是 `PreToolUse` / `PostToolUse` / `Notification` / `UserPromptSubmit` / `SessionStart` / `SessionEnd` / `Stop` / `SubagentStop` / `PreCompact` / `PostCompact` / `TeammateIdle` / `TaskCreated` / `TaskCompleted`，正好 13 项（`refs/claude-code-analysis/src/utils/settings/settings.ts:595`）；SDK schema 的全集更宽（21 项，含 `PostToolUseFailure`、`PermissionRequest` 等，`refs/claude-code-analysis/src/entrypoints/sdk/coreSchemas.ts:355`）。`runPreToolUseHooks()` 按顺序触发前置拦截并可改写 input（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:298`），`allow`/`deny`/`ask` 在这一步汇总（`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:308`）。命令 hook 的 `asyncRewake` 明确「exit code 2 唤醒模型（阻断错误）」（`refs/claude-code-analysis/src/schemas/hooks.ts:63`）。
- **grok-build**：事件名同时接受 PascalCase / snake_case / camelCase 及别名（`beforeShellExecution` 等），未知事件报错里明确提示 camelCase 可用（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:69`）；事件枚举含 `UserPromptSubmit`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:84`）、`SubagentStart`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:149`）、`SubagentStop`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:154`）。`PreToolUseResult` 携带 `updated_input`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/dispatcher.rs:70`），并明确「hook 出错 fail open，只有健康 deny 才阻断」（`refs/grok-build/crates/codegen/xai-grok-hooks/src/dispatcher.rs:92`）。gate 退出码常量为 `2`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/runner/command.rs:37`），用户指南写明 `0`=放行、`2`=拒绝/阻断、其他=fail-open（`refs/grok-build/crates/codegen/xai-grok-hooks/examples/README.md:151`）。配置支持 TOML/JSON 两种写法（`refs/grok-build/crates/codegen/xai-grok-hooks/src/config.rs:824`、`refs/grok-build/crates/codegen/xai-grok-hooks/src/config.rs:934`）。
- **pi**：extension runner 把 `tool_call` / `tool_result` 前置与后置钩子装到 Agent 上（`refs/pi/packages/coding-agent/src/core/agent-session.ts:740`），失败时抛错阻断执行（`refs/pi/packages/coding-agent/src/core/agent-session.ts:795`）——可参考其安装点，但不可参考其「异常即阻断」（我们要 fail-open）。
- **deepseek-harness**：权限/信任先于资源加载（`refs/deepseek-harness/packages/credentials/README.md:12` 的「配置只含名字」原则同样适用于 hook 配置：只给命令引用，不内联密钥）。
- **本机 pi-go（本地先验）**：`~/Code/pi-go/docs/16-sota-acceptance.md:56` 的 AC-B6 覆盖 `PreModelRequest` / `PostModelResponse` / `PreCompact` 拒绝不放 `PostCompact` / `Stop` 最多三次续跑；其方法复用，代码不复用。

小结：Claude 给出事件全集与 exit 2 语义，grok 给出 fail-open + updatedInput + camelCase 兼容的实际实现。我们合并两者，并把「唯一可阻断」写成 interface 契约。

## 3. wonderful 的 SOTA 设计

`Hook` 是内核 interface；`hooks.claude-compat` 是内置实现，位于编排层与工具管线之间，只消费 `CapabilityEvent`/`AgentEvent`，不 import engine（`docs/002-architecture.md:131`）。

1. **事件集**：13 个经典事件照 Claude 命名（`settings.ts:595`），另加 `PreModelRequest` / `PostModelResponse` / `Interrupt` / `SubagentStart` / `SubagentStop`。别名解析接受 PascalCase / snake_case / camelCase，与 grok 一致（`event.rs:54`）。
2. **唯一阻断**：只有 `PreToolUse` 的 exit 2 / JSON `decision:"deny"` 能阻止工具执行；`PostToolUse` 只能改模型可见反馈，`Stop` 的 block 会让 agent 再跑一轮（上限 3，照本地先验 `~/Code/pi-go/docs/16-sota-acceptance.md:56`）。`PreCompact` 拒绝时不压缩也不发 `PostCompact`。
3. **fail-open**：hook 进程失败、启动失败、超时、非法 JSON 一律记录 `HookFailed` 事件后放行；唯一例外是显式决策（deny/block），与 grok 的安全注释一致（`dispatcher.rs:92`）。这避免 CI 中一个坏 hook 让整个 run 挂掉。
4. **链式 updatedInput**：同一事件按注册顺序串行执行；第 n 个 hook 的 `updatedInput` 成为第 n+1 个的输入，最终值写回工具调用参数（CamelCase 字段 `updatedInput` 兼容）。`PostToolUse` 的 `updatedToolOutput` 只影响模型可见文本。
5. **配置兼容**：既读 Claude 风格 JSON（`{"hooks":{"PreToolUse":[...]}}`，`refs/grok-build/crates/codegen/xai-grok-hooks/src/config.rs:934` 展示同构形态），也读 wonderful 的 TOML（`[[hooks.PreToolUse]]` 形态见 `refs/grok-build/crates/codegen/xai-grok-hooks/src/config.rs:865`）；项目级 hooks 必须先通过项目信任（#0602），否则不加载。
6. **错误码**：`WF6400` 事件名非法、`WF6401` hook 超时（fail-open 事件）、`WF6402` 链式输入不可合并（fail-open 并告警）。

相对参考更强/更严：Claude 侧 fail-open 只在部分路径明确，grok 有统一注释但事件名别名与 JSON 字段兼容仍分散；我们用单一 dispatcher 保证「唯一阻断 + fail-open + 链式改写」三件事不可绕过，且 conformance 覆盖。

## 4. 接口与契约

```go
// wf-core/hook (sketch)
type HookEventName string

const (
	PreToolUse         HookEventName = "PreToolUse"
	PostToolUse        HookEventName = "PostToolUse"
	PostToolUseFailure HookEventName = "PostToolUseFailure"
	UserPromptSubmit   HookEventName = "UserPromptSubmit"
	SessionStart       HookEventName = "SessionStart"
	SessionEnd         HookEventName = "SessionEnd"
	Stop               HookEventName = "Stop"
	PreCompact         HookEventName = "PreCompact"
	PostCompact        HookEventName = "PostCompact"
	PreModelRequest    HookEventName = "PreModelRequest"
	PostModelResponse  HookEventName = "PostModelResponse"
	SubagentStart      HookEventName = "SubagentStart"
	SubagentStop       HookEventName = "SubagentStop"
	Interrupt          HookEventName = "Interrupt"
	// + Claude 13 全集
)

type HookOutcome struct {
	Decision          Decision        // Allow | Deny(reason) | Block(reason)
	UpdatedInput      json.RawMessage // chained across hooks; nil when absent
	AdditionalContext []string
}

type Hook interface {
	Plugin
	On(ctx context.Context, ev *HookEvent, cx *HookCtx) (HookOutcome, error) // sync gate; fail-open on error
}
```

```toml
[plugins]
enable = ["hooks.claude-compat"]

[[hooks.PreToolUse]]
matcher = "Bash"
command = "bin/check.sh"
timeout_ms = 2000
[[hooks.PostToolUse]]
matcher = "Edit"
command = "bin/notify.sh"
```

不变量：
1. 只有 `PreToolUse` 能返回 `Deny` 并阻止工具；其他事件的 `Deny` 降级为 `additional_context`。
2. 任何 hook 错误/超时 ⇒ `HookFailed` 事件 + `Allow`，不得把 run 变成错误。
3. 链式 `updatedInput` 单调递增（每个 hook 看到前一个的输出），最终参数必须仍通过 #0301 的 schema 校验。
4. camelCase / snake_case / PascalCase 三种写法落到同一 `HookEventName`（`refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:69`）。

## 5. 验证方法

证明：（1）13 事件 + 扩展事件全部按序触发，拒绝 `PreCompact` 不触发 `PostCompact`；（2）只有 `PreToolUse` exit 2 能阻断；（3）错误注入下 fail-open 且 `HookFailed` 可观察；（4）链式 `updatedInput` 最终到达工具且通过 schema。L3 假 provider 脚本驱动完整 turn 并断言事件序列，L4 真二进制加载 Claude 风格 JSON 与 TOML，L6 注入 hook 崩溃/超时/非法 JSON，L7 随机 hook 顺序验证链式等价性。

## 6. 测试方案

- **L1 单测**：`TestEventNameAliasesResolve`、`TestExitCodeTwoBlocksPreTool`、`TestChainUpdatedInputOrder`。
- **L2 一致性**（`Hook` conformance）：`TestConformanceOnlyPreToolCanDeny`、`TestConformanceErrorFailsOpen`、`TestConformanceAllEventsFireInOrder`。
- **L3 引擎/工具集成**：`TestEnginePreCompactRefusalSkipsPostCompact`、`TestEngineAllowedCompactionFiresPostCompact`、`TestEngineModelHookBracketsRequests`、`TestE2EUpdatedInputReachesTool`。
- **L4 二进制 e2e**：`TestE2EPreToolUseDenyBlocksWrite`、`TestE2ETOMLHookLoaded`、`TestE2EHookCrashFailsOpen`、`TestE2EHookReasonIsRedacted`。
- **L4 事件生产点 e2e**：`TestE2EPostToolUseFailureFires`、`TestE2ENotificationFiresOnAskUser`、`TestE2ETeamBoardHooksFire`、`TestE2ESubagentHooksFire`。
- **L5 确定性**：`TestConformanceAllEventsFireInOrder`（同一事件内按注册顺序，payload 的 `hook_event_name` 稳定）。
- **L6 故障注入**：`TestHookCrashFailsOpen`、`TestHookTimeoutWF6401`、`TestInvalidJSONFailsOpen`。
- **L7 property**：`TestProptestAliasBijection`、`TestMatcherFiltersTools`。
- **L8 benchmark**：`BenchmarkDispatch`（2.19 µs，目标 < 2 ms）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 18 个事件（Claude 13 + 扩展 5）按注册顺序触发；`PreCompact` 拒绝时无 `PostCompact` 且压缩器未被调用 | `TestConformanceAllEventsFireInOrder`、`TestEnginePreCompactRefusalSkipsPostCompact`、`TestEngineAllowedCompactionFiresPostCompact` | ✅ |
| AC-02 | 仅 `PreToolUse` 的 exit 2 / deny JSON 阻止工具；其他事件的 deny 只转 `additional_context`（`PreCompact`/`Stop` 保留控制流决定） | `TestExitCodeTwoBlocksPreTool`、`TestConformanceOnlyPreToolCanDeny`、`TestE2EPreToolUseDenyBlocksWrite` | ✅ |
| AC-03 | hook 崩溃/超时/非法 JSON 均产生 `HookFailed` 并放行；无 run 级错误；拒绝理由经脱敏后才进模型 | `TestConformanceErrorFailsOpen`、`TestHookCrashFailsOpen`、`TestHookTimeoutWF6401`、`TestInvalidJSONFailsOpen`、`TestE2EHookCrashFailsOpen`、`TestE2EHookReasonIsRedacted` | ✅ |
| AC-04 | 链式 `updatedInput` 按顺序累积并通过工具 schema；camelCase/PascalCase/snake 等价；Claude JSON 与 TOML 两种配置都能加载 | `TestChainUpdatedInputOrder`、`TestE2EUpdatedInputReachesTool`、`TestEventNameAliasesResolve`、`TestProptestAliasBijection`、`TestLoadClaudeJSONAndTOML`、`TestE2ETOMLHookLoaded` | ✅ |
| AC-05 | 单次 dispatch < 2 ms；无 hook 时零额外工作 | `BenchmarkDispatch`（2.19 µs） | ✅ |
| AC-06 | 七类原缺生产点的事件由真实上游触发：`PostToolUseFailure`（失败工具）、`Notification`（ask_user）、`TaskCreated`/`TaskCompleted`/`TeammateIdle`（团队板）、`SubagentStart`/`SubagentStop`（subagent 运行时） | `TestE2EPostToolUseFailureFires`、`TestE2ENotificationFiresOnAskUser`、`TestE2ETeamBoardHooksFire`、`TestE2ESubagentHooksFire` | ✅ |

## 8. 为什么这是 SOTA

| 轴 | claude-code-analysis | grok-build | wonderful（本 issue） |
|---|---|---|---|
| 事件面 | 13 经典 + 21 SDK 全集（`settings.ts:595`、`coreSchemas.ts:355`） | Pascal/snake/camel 别名（`event.rs:54`） | 两者合并 + `PreModelRequest`/`Interrupt` |
| 阻断面 | exit 2 唤醒（`hooks.ts:63`） | 仅 gate hook deny（`dispatcher.rs:92`） | 唯一 `PreToolUse` 可阻断，conformance 强制 |
| 鲁棒性 | 未统一 fail-open | 有 fail-open 注释（`dispatcher.rs:92`） | 全路径 fail-open + 可观察事件 |

对应 `docs/006-sota-scorecard.md:96` 的 D7.4：目标「parity + fail-open + chained updatedInput」由 AC-02/03/04 证明。与 #0602 组合后才构成完整的 D7（治理/扩展）维度。

## 9. 溯源

- `refs/claude-code-analysis/src/utils/settings/settings.ts:595` — Claude 13 个经典 hook 事件名。
- `refs/claude-code-analysis/src/entrypoints/sdk/coreSchemas.ts:355` — 21 项 SDK hook 事件全集。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:298` — `runPreToolUseHooks()` 顺序触发并改写 input。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:308` — `allow`/`deny`/`ask` 在 PreToolUse 汇总。
- `refs/claude-code-analysis/src/schemas/hooks.ts:63` — exit code 2 为阻断错误并唤醒模型。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:69` — camelCase / 别名解析。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/event.rs:84` — `UserPromptSubmit` 事件。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/dispatcher.rs:70` — `updated_input` 字段。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/dispatcher.rs:92` — hook 错误 fail-open。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/runner/command.rs:37` — gate 退出码 2。
- `refs/grok-build/crates/codegen/xai-grok-hooks/examples/README.md:151` — 退出码 0/2/其他语义。
- `refs/grok-build/crates/codegen/xai-grok-hooks/src/config.rs:865` — TOML `[[hooks.PreToolUse]]` 配置形态。
- `refs/pi/packages/coding-agent/src/core/agent-session.ts:740` — pi 在 Agent 上安装 tool_call/tool_result hook。
- `~/Code/pi-go/docs/16-sota-acceptance.md:56` — 本地先验：AC-B6 全生命周期与续跑上限。
- [unverified] Claude Code 是否在 `PostToolUse` 上严格禁止阻断：快照只给出其 `updatedToolOutput` 语义与 exit 2 反馈（`hooks.ts:63`、`README.md:151` 类比），未找到明文禁令；本文按「唯一可阻断」作为我们的设计选择而非对 Claude 的事实陈述。

## 10. 风险与回滚

- **兼容性漂移**：Claude 全集随版本增长；缓解：别名解析 + 未知事件 warn 而非 hard error，CI 用固定快照锁定 13/21 项。
- **fail-open 误判**：hook 故意返回非 2 错误想阻断却放行；缓解：文档明确 exit 2 / JSON deny 是唯一阻断语法，L6 覆盖。
- **链式改写破坏 schema**：多个 hook 叠加把参数改成非法；缓解：最终值在 `PreTool` 之后仍过 #0301 校验，非法即 `WF3001` 且工具不执行（fail-closed，不回退原参数）。
- **回滚**：配置禁用 `hooks.claude-compat` 后所有事件变 observe-only；项目级 hook 在未信任时不加载，`wf run` 会在 stderr 打出 `WF6503` 信任提示。遗留项：`CwdChanged` 一类无生产者的事件不实现（与本地先验 `~/Code/pi-go/docs/16-sota-acceptance.md:30` 的裁决一致）。

## 11. 实现差异与遗留

1. **可改变控制流的事件有三个**：`PreToolUse`（阻止工具）、`PreCompact`（跳过压缩）、`Stop`（再跑一轮）。原设计的「唯一阻断」指 *工具* 阻断，这一点没变；但 `PreCompact`/`Stop` 若把 deny 降级成 context，AC-01 就不可满足，因此 `EventName.Gating()` 明确列出这三个，其余 15 个事件只贡献 `additional_context`。
2. **`PreModelRequest`/`PostModelResponse` 只做通知**：它们的决定不改变控制流（唯一例外是工具），因此 `ModelHook.PreModelRequest` 恒返回 nil；payload 带 `model` 与 `messages` 计数。
3. **`PreToolUse` 在 repair/validate 之前执行**：`updatedInput` 必须仍通过 `0301` 的 schema 校验，所以 hook 运行在新增的 `PreTool` 接缝上，而不是 guard；链式改写后的参数同时用于并行安全分类。
4. **`PostToolUse` 看到的是脱敏且整形后的文本**：hook 在 `invokeOne` 的 redaction/shaping 之后运行，其追加内容会再次脱敏，因此 hook 无法把密钥重新带回模型（`TestE2EHookReasonIsRedacted`）。
5. **插件默认不在 `headless` preset 里**：从 `~/.claude/settings.json` 加载 hook 等于执行任意命令，默认开启会让 `wf run` 在用户不知情时跑别人的脚本。`coding` preset 含它，或显式 `enable = ["hooks.claude-compat"]`。
6. **项目级 hooks 需要信任**：`<cwd>/.claude/settings.json` 只在 `WF_TRUST_PROJECT=1` 时加载（`wf run --trust-project` 设置并恢复该变量），与 `0602` 的信任范围一致。
7. **`Stop` 续跑上限 3 次**：由 `wf run` 的循环执行，超限即停；每次续跑追加一条 `[hook] <reason>` 用户消息并累加 usage。
8. **七个事件的生产点（BF-0601-EVENTS 已关闭）**：`PostToolUseFailure` 由 hooks 插件自身的 post-tool 接缝在 `ToolResult.IsError` 时触发（成功仍走 `PostToolUse`）；`Notification` 由 `wfask.Service` 的 notifier 在 `ask_user` 提问时触发（`kind=question`）；`TaskCreated`/`TaskCompleted`/`TeammateIdle` 由团队板 `wfteam.Board` 的 lifecycle observer 触发（`TeammateIdle` 语义：非 lead 成员在一次变更后名下不再有 `in_progress` 任务）；`SubagentStart`/`SubagentStop` 由 `wfsubagent.Runtime` 的 sink 在准入/结算时触发。`wfrun.wireHookEvents` 在编排层把这些通用回调接到 `wfhooks.Engine`，插件之间不互相 import。

## 12. Dogfooding 修正（真实 Claude 配置）

用户的 `~/.claude/settings.json` 含 `StopFailure`，旧实现直接 `WF1006 plugin_init_failed` 让整次运行失败——与 §10 风险缓解里写的“未知事件 warn 而非 hard error”相反。现在：`StopFailure` 进入事件集；未知事件跳过并通过 `HookFailed{Event, Reason:"unknown event ignored"}` 上报，加载器返回 `skipped` 列表。`TestLoadClaudeJSONAndTOML` 覆盖跳过与 `StopFailure` 接受。
