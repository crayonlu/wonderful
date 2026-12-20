# 0601 — hooks.claude-compat: Claude 兼容生命周期 hooks

| 字段 | 值 |
|---|---|
| ID | 0601 |
| 插件 id | `hooks.claude-compat` |
| 插件类型 (PluginKind) | Hook |
| 里程碑 | M5 |
| 优先级 | P1 |
| 状态 | proposed |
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

- **L1 单测**：`test::event_name_aliases_resolve`、`test::exit_code_two_blocks_pre_tool`、`test::chain_updated_input_order`。
- **L2 一致性**（`Hook` conformance）：`test::conformance_only_pre_tool_can_deny`、`test::conformance_error_fails_open`、`test::conformance_all_events_fire_in_order`。
- **L3 假 provider 集成**：`test::scripted_pre_compact_deny_skips_post_compact`、`test::scripted_updated_input_reaches_tool`、`test::scripted_stop_hook_blocks_three_times`。
- **L4 二进制 e2e**：`test::e2e_claude_json_hook_loaded`、`test::e2e_toml_hook_loaded`、`test::e2e_camelcase_alias_works`。
- **L5 golden/replay**：`test::replay_hook_events_deterministic`。
- **L6 故障注入**：`test::hook_crash_fails_open`、`test::hook_timeout_WF6401`、`test::invalid_json_fails_open`、`test::merge_conflict_WF6402`。
- **L7 property**：`test::proptest_chain_order_invariant`、`test::proptest_alias_bijection`。
- **L8 benchmark**：`test::bench_hook_dispatch_ms`（单次 dispatch < 2 ms 目标）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-01 | 13 经典事件 + 扩展事件按序触发；`PreCompact` 拒绝时无 `PostCompact` 且未压缩 | `test::conformance_all_events_fire_in_order`、`test::scripted_pre_compact_deny_skips_post_compact` | ⬜ |
| AC-02 | 仅 `PreToolUse` 的 exit 2 / deny JSON 阻止工具；其他事件的 deny 只转 `additional_context` | `test::exit_code_two_blocks_pre_tool`、`test::conformance_only_pre_tool_can_deny`、`test::e2e_claude_json_hook_loaded` | ⬜ |
| AC-03 | hook 崩溃/超时/非法 JSON 均产生 `HookFailed` 并放行；无 run 级错误 | `test::hook_crash_fails_open`、`test::hook_timeout_WF6401`、`test::invalid_json_fails_open` | ⬜ |
| AC-04 | 链式 `updatedInput` 按顺序累积并到达工具 schema；camelCase 别名与 PascalCase 等价；重放一致 | `test::chain_updated_input_order`、`test::scripted_updated_input_reaches_tool`、`test::e2e_camelcase_alias_works`、`test::replay_hook_events_deterministic` | ⬜ |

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
- **链式改写破坏 schema**：多个 hook 叠加把参数改成非法；缓解：最终值再过 #0301 校验，失败回退原参数并记 `WF6402`。
- **回滚**：配置禁用 `hooks.claude-compat` 后所有事件变 observe-only；项目级 hook 若因信任失败未加载，报 `WF1xxx`/信任错误而非静默执行。遗留项：`CwdChanged` 一类无生产者的事件不实现（与本地先验 `~/Code/pi-go/docs/16-sota-acceptance.md:30` 的裁决一致）。
