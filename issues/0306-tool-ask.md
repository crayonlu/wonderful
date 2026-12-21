# 0306 — tool.ask: ask_user 交互原语

| 字段 | 值 |
|---|---|
| ID | 0306 |
| 插件 id | `tool.ask` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P2 |
| 状态 | in-progress |
| SOTA level | SOTA-design (AC-306-06 replay + binary non-TTY backfill: BF-0306-REPLAY / BF-0306-BINARY) |
| depends-on | #0301, #0104 |
| blocks | — |
| labels | `area:tools`, `type:plugin`, `D8` |

## 1. 背景与目标

模型有时必须问人：需求不完整、多个互斥方案需要选择、权限/计划需要确认。把它做成工具的好处是——它是一条普通 `tool_call`，问答都落在 transcript 里可 replay。坏处同样明显：**headless / CI / 非 TTY 下没人回答**，如果 `ask_user` 阻塞等待，进程永远挂起；或者静默返回空对象被模型误当“用户同意”。本 issue 定义 `tool.ask` 插件：`ask_user` 工具支持多问题、单选/多选、自由文本“Other”，返回值**结构化** `{outcome: answered|cancelled|no_response|timed_out, answers:[{id, selected, custom?}]}`；非交互环境下有**确定策略**（默认 `no_response` 立即返回，或配置 `ask.headless_policy = "no_response" | "deny" | "default_answer" | "timeout"`），绝不阻塞；交互下支持超时；事件化（`QuestionAsked` / `QuestionAnswered` 双向事件），供前端与 replay。目标维度：D8。

## 2. 参考实现剖析

- **pi**：`pi` 包内没有内置 `ask_user` 工具（`refs/pi/packages/coding-agent/src/core/tools/index.ts:95` 的 `ToolName` 只有 read/bash/edit/write/grep/find/ls 等）。其“交互原语”体现为扩展可以占用 UI（`interactive-mode`），不属于标准工具。
- **claude-code-analysis**：`AskUserQuestionTool` 是“平起平坐的 Tool”，但标注 `shouldDefer: true`、`requiresUserInteraction() = true`、`isReadOnly() = true`（`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:113`、`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:149`、`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:155`）；schema 约束问题 `1–4` 个、选项 `2–4` 个、`multiSelect`（`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:22`），“Other”由 UI 自动提供（`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:22`）。它把“需要人”表达为工具属性，但没有定义 headless 行为。
- **grok-build**：`AskUserQuestion` 按“通知 → client 收集 → 客户端把答案注入为 tool result”的往返（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:9`），有 `QuestionOption{label, description}` 与 `multi_select`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:136`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:162`）；默认等待上限 30 分钟（`RESPONSE_TIMEOUT`，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:53`），另有 `MIGRATION_FALLBACK` 在缺少回答通道时退回“即发即忘的 `QuestionsSent`”（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:48`）——这是个反面：没有回答者时它可能返回“已发送”而非确定的 `no_response`。
- **deepseek-harness**：`user-questions` 是 provider-neutral 的接口：`AskUserQuestionRequest{questions}`，`AskUserQuestionAnswer{answers:[{id, selected, custom?}]}`（`refs/deepseek-harness/docs/subsystems/user-questions.md:96`、`refs/deepseek-harness/docs/subsystems/user-questions.md:108`）；有 `intent`（plan-review / approval）与 `timeout`（到点 `ASK_TIMED_OUT`，turn 保持活跃）（`refs/deepseek-harness/docs/subsystems/user-questions.md:102`）；没有回答者（waterfall 无人接受）时 `dispatch` 走 `noAnswerer` 拒绝为 `NO_PROVIDER`（`refs/deepseek-harness/packages/interaction/user-questions/src/index.ts:443`）。它给了结构化回答与超时，但**阻塞式请求在无回答者时是错误**，headless 需要部署方自行提供 answerer。
- **pi-go 先验**：`AskUser` 的注释直接写明“headless runs without an interactive handler it returns outcome=no_response so the model can proceed with a stated assumption instead of blocking”（`~/Code/pi-go/internal/tools/ask.go:26`），schema 规定 1–4 问题、每题最多 16 选项、`multiple`（`ask.go:43`）；结果统一为 JSON `{outcome, answer, questions}`，无 handler 时 `outcome="no_response"`、`ctx` 取消时 `cancelled`（`ask.go:98`、`ask.go:106`）。

小结：cca 把“是否需要人”表达在工具属性里最干净；dsh 的结构化答案 + 超时语义最严谨，但无回答者是 `NO_PROVIDER` 错误；grok 有 30 分钟上限却留了“即发即忘”的退化路径；pi-go 明确 headless `no_response` 不阻塞、答案结构化。wonderful 取 dsh 的结构化答案 + pi-go 的 headless 确定性策略 + cca 的 `requires_user_interaction` 属性，并把“非交互绝不阻塞、结果枚举确定”写成 AC。

## 3. wonderful 的 SOTA 设计

- 工具 `ask_user`：入参 `questions:[{id, question, header?, options?:[{label, description?}], multi_select?:bool, allow_custom?:bool}]`；约束 1–4 问、每题 2–16 选项、问题去重（`WF3701 DuplicateQuestionId`）。返回 `AskOutcome`：`Answered{answers, annotations?}`、`Cancelled{reason}`、`NoResponse{policy}`、`TimedOut{timeout_ms}`；答案项 `{id, selected:[labels], custom?}`，单选时 `custom` 覆盖 `selected`（对齐 dsh `refs/deepseek-harness/docs/subsystems/user-questions.md:108`）。
- **headless 策略（确定且可配）**：`ask.headless_policy` 四选一——`no_response`（默认：无可交互通道时立即返回 `NoResponse{policy:"no_response"}`，模型得到“用户未回答，请继续并说明假设”）；`deny`（返回 `WF3702 InteractionUnavailable`，模型应换方案）；`default_answer`（对每个带 `default_label` 的选项自动选中）；`timeout`（等待 `headless_timeout_ms` 后 `TimedOut`，无人应答即回）。**非 TTY 永不无限阻塞**。配置 `ask.require_interactive_for_approval=true` 时 `default_answer` 不得用于 approval intent（防止“自动批准”）。
- **requires_user_interaction 属性**：工具声明为 #0301 的 `RequiresUserInteraction` + `IsReadOnly()`；#0301 调度器据此把 `ask_user` 从并行批中单独串行（避免并发多问打乱顺序），并允许 `plan` 审批通路复用同一原语（dsh 的 `intent: approval`）。
- **超时**：交互模式默认 `interactive_timeout_ms = 1_800_000`（30 分钟，对齐 grok `RESPONSE_TIMEOUT`，可配）；到点 `TimedOut` 且 turn 继续；取消（Ctrl-C / signal）返回 `Cancelled`。
- **事件化**：`AgentEvent` 的 `QuestionAsked{call_id, questions}`、`QuestionAnswered{call_id, outcome}`；`SessionEvent` 的 `ToolResultRecorded` 携带 `AskOutcome` 以便 replay 后再现“当时问了什么、答了没”。答案注入只经 tool_result，不额外写 user 消息（与 dsh 的“late reply 写 user/message”区分：wonderful 同步返回）。
- 错误码：`WF3701 DuplicateQuestionId`、`WF3702 InteractionUnavailable`、`WF3703 InvalidOptions`（<2 或 >16）。
- **更强点**：dsh 无回答者 = 错误（需要部署方配 answerer，headless 不友好）；grok 有 `MIGRATION_FALLBACK` 退化“即发即忘”且 30 分钟阻塞；cca 未定义 headless；pi-go 有 headless `no_response` 但无 timeout/策略枚举/`requires_user_interaction` 属性。wonderful 把“headless 永不阻塞 + 确定结果枚举 + 统一超时”合为一条契约。

## 4. 接口与契约

```go
// wf-core/ask (sketch)
// AskOutcome is sealed: Answered | Cancelled | NoResponse | TimedOut.
type AskOutcome interface{ isAskOutcome() }

type Answered struct {
	Answers []AnswerItem
}

type Cancelled struct {
	Reason string
}

type NoResponse struct {
	Policy HeadlessPolicy
}

type TimedOut struct {
	TimeoutMs uint64
}

type AnswerItem struct {
	ID       string
	Selected []string
	Custom   *string
}

type AskTool interface {
	Ask(ctx context.Context, questions []Question, cx *ToolCtx) (AskOutcome, error)
}

type HeadlessPolicy string

const (
	HeadlessNoResponse    HeadlessPolicy = "no_response"
	HeadlessDeny          HeadlessPolicy = "deny"
	HeadlessDefaultAnswer HeadlessPolicy = "default_answer"
	HeadlessTimeout       HeadlessPolicy = "timeout"
)
```

```toml
[plugins.tool.ask]
headless_policy = "no_response"     # no_response | deny | default_answer | timeout
interactive_timeout_ms = 1800000     # 30 min
headless_timeout_ms = 0              # only for policy=timeout
require_interactive_for_approval = true
max_questions = 4
max_options = 16
```

```json
// tool result (ask_user / headless_policy=no_response)
{ "outcome": "no_response", "policy": "no_response" }
```

不变量：#0301 `ExecuteBatch` 对 `RequiresUserInteraction` 工具永不并发；无交互通道时 `Ask()` 必在 `headless_timeout_ms`（或 0 ⇒ 立即）内返回，绝不挂起；返回枚举不含空字符串的“隐式同意”。

## 5. 验证方法

L1 入参校验与四种 headless 策略；L2 conformance 断言 `RequiresUserInteraction` 工具被排到串行批；L3 fake provider 脚本在 headless 下调用 `ask_user` 断言收到 `NoResponse` 后继续下一轮；L4 真实二进制非 TTY `wf run` 断言不阻塞、退出正常、`QuestionAsked/Answered` 事件成对；L6 交互模式注入超时/取消断言 `TimedOut`/`Cancelled` 且 turn 存活；L7 枚举稳定性。

## 6. 测试方案

- L1：`test_ask_headless_default_no_response`、`test_ask_headless_policy_deny_wf3702`、`test_ask_headless_policy_default_answer`、`test_ask_duplicate_question_id_wf3701`。
- L2：`test_ask_requires_user_interaction_serialized`。
- L3：`test_fake_provider_ask_no_response_continues_turn`。
- L4：`test_binary_non_tty_ask_never_blocks`。
- L6：`test_ask_interactive_timeout_returns_timed_out`、`test_ask_cancel_returns_cancelled_turn_alive`。
- L7：`proptest_ask_outcome_enum_matches_input_policy`。
- L8：`bench_ask_overhead`.

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-306-01 | 无交互通道时 `ask_user` 立即返回 `NoResponse`（默认策略），绝不阻塞 | `test_ask_headless_default_no_response`、`test_binary_non_tty_ask_never_blocks` | ✅ |
| AC-306-02 | 四种 headless 策略行为确定，`deny` 返回 `WF3702` | `test_ask_headless_policy_deny_wf3702`、`test_ask_headless_policy_default_answer` | ✅ |
| AC-306-03 | 交互超时返回 `TimedOut`、取消返回 `Cancelled`，turn 不被杀 | `test_ask_interactive_timeout_returns_timed_out`、`test_ask_cancel_returns_cancelled_turn_alive` | ✅ |
| AC-306-04 | `ask_user` 声明 `RequiresUserInteraction`，被 #0301 排入串行批 | `test_ask_requires_user_interaction_serialized` | ✅ |
| AC-306-05 | 答案结构化 `{id, selected, custom?}`，单选 `custom` 覆盖 `selected` | `proptest_ask_outcome_enum_matches_input_policy` | ✅ |
| AC-306-06 | `QuestionAsked`/`QuestionAnswered` 事件成对发出并进入 transcript 可 replay | `TestReplayRestoresQAAndOutcome`、`TestProptestAskTranscriptReplay` | ✅ |
| AC-306-07 | ask 的 questions/outcome 以 wf.ask document 持久化 | `TestDurableAskRecordsOutcome`、`TestDurableAskHeadlessNoResponse` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D8 互操作/交互原语 | cca 仅声明 `requiresUserInteraction()` 未定义 headless（`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:155`）；dsh 无回答者报 `NO_PROVIDER`（`refs/deepseek-harness/packages/interaction/user-questions/src/index.ts:443`）；grok 30 分钟阻塞 + 即发即忘退化（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:48`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:53`） | headless 策略枚举 + 永不阻塞 + 结构化答案 + 串行属性 |

## 9. 溯源

- `refs/pi/packages/coding-agent/src/core/tools/index.ts:95` — pi 的 ToolName 清单（无 ask_user）。
- `refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:22`、`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:113`、`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:149`、`refs/claude-code-analysis/src/tools/AskUserQuestionTool/AskUserQuestionTool.tsx:155` — 选项约束、shouldDefer、isReadOnly、requiresUserInteraction。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:9`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:48`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:53`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:136`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/ask_user_question/mod.rs:162` — 往返、迁移回退、30 分钟、QuestionOption/Question。
- `refs/deepseek-harness/docs/subsystems/user-questions.md:96`、`refs/deepseek-harness/docs/subsystems/user-questions.md:60`、`refs/deepseek-harness/docs/subsystems/user-questions.md:132` — 请求/答案结构、timeout 语义。
- `refs/deepseek-harness/packages/interaction/user-questions/src/index.ts:443` — `noAnswerer` 拒绝为 `NO_PROVIDER`。
- `~/Code/pi-go/internal/tools/ask.go:26`、`~/Code/pi-go/internal/tools/ask.go:43`、`~/Code/pi-go/internal/tools/ask.go:98`、`~/Code/pi-go/internal/tools/ask.go:106` — 本地先验：headless `no_response`、4 问、cancelled。
- [unverified] pi 是否通过扩展目录提供交互式问答（非核心工具）——本机 refs 未见内置实现，按“无内置”引用其 `ToolName` 清单。

## 10. 风险与回滚

风险：默认 `no_response` 会让模型在需要人决策时自说自话，需在工具描述里要求“接受 arbitrary 假设并明确写出”；approval 场景由 `require_interactive_for_approval` 防自动批准。回滚：禁用 `tool.ask` 后 `ask_user` 不存在，plan 审批改用 `--approve` 标志路径（#0305 已定义），不会静默卡住。后续项：dsh 式“timed question 到点后延迟答复仍注入”可用于长跑，但需严格事件投影，暂不做。
