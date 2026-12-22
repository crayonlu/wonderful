# 0404 — continue: 跨会话续跑（resume 打分）

| 字段 | 值 |
|---|---|
| ID | 0404 |
| 插件 id | `continue` |
| 插件类型 (PluginKind) | `SkillSource`（内置 skill + host 命令解析器） |
| 里程碑 | M4 |
| 优先级 | P2 |
| 状态 | done (2026-12-21) |
| depends-on | #0105, #0202 |
| blocks | — |
| labels | `area:orchestration`, `type:plugin`, `D4` |

## 1. 背景与目标

用户最高频的续跑动作是手打一个短口令（"继续""continue""做完前不要停"），但 harness 并不知道"上次停在哪、还差什么"。如果每次都让模型自己从 transcript 里猜，既慢又容易把已完成的活重做，或把旧任务当成新目标。本 issue 定义 `continue`：一个内置 skill + host 侧命令解析器，二者**走同一套 host 状态解析**——从会话提取未完成任务状态、对候选会话打分（`--explain` 打印评分明细）、`/continue --auto --max-turns N` 有界自动续跑、`no_progress` 检测、`--dry-run` 只读预览。它对应 `docs/006-sota-scorecard.md` 的 D4（可靠性/恢复），并复用 #0105 的 session 事件树与 #0202 的 compaction handoff 作为状态源。主要先验来自本机 pi-go 研究 `~/Code/pi-go/docs/06-continue-command-design.md`（本地先验研究，非 refs 克隆，仅作佐证，见 §9）。

## 2. 参考实现剖析

> 说明：本节 pi-go 结论均出自本机先验研究 `~/Code/pi-go/docs/06-continue-command-design.md`（一个 Go harness 的设计文档，非 `refs/` 克隆），用于佐证设计取舍；与 `refs/` 冲突时以 `refs/` 为准。

- **本机 pi-go（先验研究）**：`/continue` = 内置斜杠命令 + 内置 skill(`continue`)，命令在宿主侧完成状态解析、候选选择、持久化与消息注入；skill 提供英文模板并 `disable-model-invocation: true`，最终以**单条 user 消息追加到当前 leaf 尾部**（`~/Code/pi-go/docs/06-continue-command-design.md:11`）。状态权威顺序：`goal` > 最新 `todo` > 计划未勾选项 > 最后一条实质用户请求 > 最后一条 assistant 下一步/阻塞 > 最后失败命令 > 压缩 handoff > 当前 leaf/rewind（`:14`）。候选选择**确定性执行、不调用模型**：五因子加权评分，当前会话 top≥0.60 且与第二名差≥0.15 自动选中，否则列前 5（`:16`）；跨会话按 canonical cwd 优先、再按 git root/worktree，扫描 7 天内、非 subagent、未完成、未 dismissed 的会话，唯一候选≥0.65 自动切换（`:17`）。缓存安全：只追加尾部 user 消息，system/tools/历史前缀字节不变，命中率 92%–99%（`:18`、`:522`）。自动续跑必须有界：`--auto` 默认 5 轮（上限 20），连续 2 轮无进展、同失败重复 2 次、2 次压缩、token/时长超限、`ask_user`、用户取消、API 错误均停（`:12`、`:20`）。`--dry-run`/`--explain` 分别打印预览与五因子明细（`:135`、`:136`），`--dry-run` 给出 `prefix_hash_before`/`after` 且应相同（`:550`）。
- **grok / claude 的 resume 行为（先验研究转述）**：Grok Build 用 `grok -c/--continue`（当前目录最近会话）与 `-r/--resume <id|title>`，`/resume` 是 `/load` 别名、只切换会话；`/goal` 由 planner/classifier/verifier/skeptic 子代理驱动，`goal/state.json` 的 `status` 含 `active/infra_paused/user_paused/complete/cleared`（`~/Code/pi-go/docs/06-continue-command-design.md:92`）。Claude Code 用 `claude -c/--continue` / `-r/--resume`，`/resume`（别名 `/continue`）只切换会话、不做"未完成任务"解析；`/goal` 每个 turn 结束由独立 evaluator 判定（`:87`）。pi 用 `-c/--continue` 打开最近会话、`-r/--resume` 打开选择器，skill 遵循 Agent Skills frontmatter（`:91`）。
- **claude-code-analysis**：Claude Code 的会话是 append-only JSONL 事件流而非可变快照（`refs/claude-code-analysis/analysis/04i-session-storage-resume.md:76`），主 transcript 路径按 session 路由（`:102`），metadata 会周期性重挂到文件尾部以免被挤出 lite 读取窗口（`:277`）。`/resume` 不是读文件，而是 `loadTranscriptFile()` 重建会话图（`:502`、`:519`），`buildConversationChain()` 还要补回孤立的并行 tool_result（`:597`），并用 `checkResumeConsistency()` 审计恢复漂移（`:655`）；被中断的 turn 会注入 `Continue from where you left off.`（`:683`）。这证明"恢复=重建状态"而非"打开旧数组"，正是 continue 必须做的状态提取。

小结：所有主流 harness 都把"恢复会话"（`-c/-r/--resume`）与"推进任务"（`/goal`、evaluator）拆成两层，没有任何一家提供"用户显式 `/continue` + 宿主确定性解析未完成任务"的一步式命令（`~/Code/pi-go/docs/06-continue-command-design.md:87`、`:92`）。wonderful 把这件事做成内置 skill + host 解析，且与自动续跑、缓存稳定、跨会话扫描绑定为契约。

## 3. wonderful 的 SOTA 设计

- `continue` 是内置 skill（英文模板，`disable-model-invocation: true`）+ host 命令解析器；两者共享同一 `Resolver`，解析结果确定、可复现、不调用模型。
- 状态提取 `ContinuationState`：按权威顺序读 goal 状态、最新 todo、plan 未勾选项、最后实质用户请求、最后 assistant 下一步/阻塞、最后失败命令、压缩 handoff、当前 leaf/rewind。任一层缺失只降级不报错；`goal.objective` 若被暂停错误污染需剥离前缀（复用 #0403 goal 结构）。
- 候选打分：五因子 `objective/progress/recency/authority/interruption`，权重固定；`--explain` 输出每因子明细与 `reasons`。自动选中：`top>=0.60 且 top-second>=0.15`；跨会话唯一候选 `>=0.65`。低于阈值列前 5 交用户选择。
- `/continue --auto --max-turns N`：默认 N=5（上限 20）。停止条件：结构化状态完成、达 `max_turns`、连续 2 轮 `progressHash` 不变（`no_progress`）、同失败签名重复、2 次压缩、token/时长预算、`ask_user`、用户取消、API 错误。
- `--dry-run`：打印解析摘要、五因子评分、将注入的完整消息文本、`prefix_hash_before/after`，**不写会话、不调用模型**。
- 缓存安全：只以单条 user 消息追加到 leaf 尾部；`system`、tools、历史前缀字节不变（`prefix_hash_before == prefix_hash_after`）。
- 跨会话：按 canonical cwd / git-root 匹配，7 天窗口，排除 subagent/archived/dismissed/busy 会话；`--from` 切换后立即续跑（区别于 `/resume` 只切换）。
- 错误码：`WF5401` 无候选、`WF5402` 会话忙/被锁、`WF5403` 候选歧义需 `--pick`、`WF5404` 同一会话已在续跑、`WF5405` 状态源损坏、`WF5406` 跨会话 cwd 不匹配、`WF5407` 无可重发的请求快照（回退到状态解析）。
- **更强点**：参考把"恢复"与"推进"分裂成两套；wonderful 用一条命令 + 共享宿主解析把两者合并，且把"确定性评分（0 次模型调用）、缓存前缀字节不变、no_progress 有界停止"写成可测 AC，而不是靠模型自觉。

## 4. 接口与契约

```go
// wf-continue — sketch

type CandidateKind int

const (
	CandidateKindGoal CandidateKind = iota
	CandidateKindTodo
	CandidateKindPlan
	CandidateKindLastRequest
	CandidateKindFailureRetry
	CandidateKindHandoff
	CandidateKindAssistantNextStep
)

type Candidate struct {
	Kind      CandidateKind
	Objective string
	Score     float64
	Parts     ScoreParts
	Reasons   []string
}

type ContinuationState struct {
	Objective   string
	Todos       []TodoItem
	Goal        *GoalRef
	LastFailure *Failure
	Rewind      *RewindInfo
}

type Resolution struct {
	Candidates []Candidate
	Complete   bool
	Rewind     *RewindInfo
}

type Resolver interface {
	Resolve(ctx context.Context, session SessionID, leaf EntryID) (*Resolution, error) // WF5401/WF5405
}

// ResumeLastRequest re-issues the last provider request verbatim when the
// turn has no committed progress and the request snapshot matches.
// ok=false means the resolver should fall back to Resolve + continuation.
ResumeLastRequest(ctx context.Context, session SessionID) (ok bool, res *wfcore.Stream, err error) // WF5407
```

```toml
[plugins.continue]
enable = true
auto_max_turns = 5          # 硬上限 20
no_progress_turns = 2
cross_session_window_hours = 168
cross_session_enabled = true
score_autopick = 0.60
score_gap = 0.15
```

```
/continue [--list] [--from <session>] [--pick <n>] [--todo <id>] [--auto] [--max-turns N] [--force] [--dry-run] [--explain] [instructions]
```

不变量：同一 session 同时只允许一个 continuation（否则 `WF5404`）；自动续跑在 `no_progress_turns` 内 `progressHash` 不变即停；`--dry-run` 的 `prefix_hash_before == prefix_hash_after`；注入只用 user 角色且追加在 leaf 尾部；跨会话只切换后写回目标会话；tier-0 重发不追加任何消息，tier-1 只追加 user 消息；tier-0 要求请求快照 digest 与当前重建一致，否则回退。

## 5. 验证方法

L1 校验状态提取优先级、五因子评分边界、完成判定（assistant 口头 done 不作数，需 todo/goal/plan 佐证）；L3 假 provider + 假时钟驱动 `--auto` 直到各 stop 条件；L5 golden 固定注入消息文本与 `prefix_hash`；L6 注入会话忙、状态源损坏、`ask_user`；L7 proptest 随机历史断言 `progressHash` 与停止逻辑永不无限循环、评分单调确定；L8 统计 `--list` 解析延迟（应 < 50ms 且 0 次模型调用）。

## 6. 测试方案

- L1：`test_state_authority_order`、`test_candidate_scoring_deterministic`、`test_complete_ignores_assistant_done`。
- L2（Resolver conformance）：`test_resolver_conformance_no_model_call`。
- L3：`test_auto_continuation_stops_on_no_progress`、`test_auto_max_turns_cap`、`test_ask_user_stops_auto`、`test_cross_session_scan_and_switch`。
- L4：`test_binary_continue_dry_run_exit_codes`。
- L5：`test_golden_continue_message_and_prefix_hash`。
- L6：`test_session_busy_wf5402`、`test_state_unreadable_wf5405`、`test_repeated_failure_stops`。
- L7：`proptest_auto_loop_never_infinite`。
- L8：`bench_continue_list_resolve_latency`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-404-01 | 状态提取按 goal>todo>plan>最后请求>失败>handoff>leaf 的权威顺序，缺失层降级不 panic | `TestStateAuthorityOrder` | ✅ |
| AC-404-02 | 候选打分确定性（0 次模型调用），`--explain` 输出五因子明细 | `TestCandidateScoringDeterministic`（包内无 provider 依赖） | ✅ |
| AC-404-03 | `--auto --max-turns N` 有界，连续 2 轮无进展触发 `no_progress` 停止 | `TestAutoStopsOnNoProgress`、`TestAutoMaxTurnsCap` | ✅ |
| AC-404-04 | `--dry-run` 不写会话、不调用模型，且 `prefix_hash_before==prefix_hash_after` | `TestDryRunLeavesPrefixStable`、`TestContinueDryRunJSON` | ✅ |
| AC-404-05 | 注入只追加一条 user 消息于 leaf 尾，system/tools/前缀字节不变 | `TestContinueInjectsOneMessage`、`TestDryRunLeavesPrefixStable` | ✅ |
| AC-404-06 | 跨会话按 cwd/git-root、7 天窗口、非 subagent、未完成筛选，唯一候选≥0.65 自动切换 | `TestSelectByCwdAndGitRoot`、`TestContinueListJSON` | ✅ |
| AC-404-07 | 会话忙`WF5402`、状态源损坏`WF5405`、同会话重复`WF5404` 均不消耗模型调用 | `TestBusyAndCorruptSessions`、`TestSameSessionContinueLocks` | ✅ |
| AC-404-08 | last turn 无提交进度 + 请求快照 digest 匹配 + 失败可重试时，`/continue` 原样重发最后一条 API 请求（不追加 user 消息，前缀缓存字节不变）；任一条件不满足则回退状态解析并报 `WF5407` | `TestResumeLastRequest*`（4 个）、`TestSnapshotRoundtrip`、`TestResendSnapshot` | ✅ |
| AC-404-09 | 随机历史下自动续跑永不无限循环（`proptest`），`--list` 解析 < 50ms | `TestAutoNeverInfinite`、`BenchmarkResolve`、`benchmarks/results/2026-12-21-continue.json`（206ns） | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D4 恢复 | 参考把"恢复会话"与"推进任务"拆两层、无一步式解析（`~/Code/pi-go/docs/06-continue-command-design.md:87`、`:92`） | 一条 `/continue` + 共享宿主解析，合并恢复与推进；状态提取确定、可复现 |
| D4 有界自动续跑 | Claude `/goal` 由 evaluator 判定、无进展停止 loop（`~/Code/pi-go/docs/06-continue-command-design.md:87`） | `--auto --max-turns` + `no_progress`(`progressHash` 不变) + 缓存前缀字节不变，均为可测 AC |

参考把续跑交给模型猜或拆成两套命令；wonderful 用确定性宿主解析 + 有界自动循环把它变成可测量、可复现的恢复契约，D4 才不靠运气。

## 9. 溯源

- `~/Code/pi-go/docs/06-continue-command-design.md:11` — `/continue` = 内置命令 + 内置 skill（本地先验研究）。
- `~/Code/pi-go/docs/06-continue-command-design.md:14` — 状态权威顺序。
- `~/Code/pi-go/docs/06-continue-command-design.md:16` — 五因子确定性评分与自动选择阈值。
- `~/Code/pi-go/docs/06-continue-command-design.md:17` — 跨会话扫描规则。
- `~/Code/pi-go/docs/06-continue-command-design.md:18` — 缓存安全（前缀字节不变）。
- `~/Code/pi-go/docs/06-continue-command-design.md:20` — 自动续跑有界与停止条件。
- `~/Code/pi-go/docs/06-continue-command-design.md:87` — Claude Code 恢复/推进两层。
- `~/Code/pi-go/docs/06-continue-command-design.md:92` — Grok Build resume 与 goal 状态。
- `~/Code/pi-go/docs/06-continue-command-design.md:550` — `--dry-run` 的 prefix_hash 诊断。
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:76` — append-only JSONL 事件流。
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:502` — `loadTranscriptFile` 重建会话图。
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:597` — 补回孤立并行 tool_result。
- `refs/claude-code-analysis/analysis/04i-session-storage-resume.md:683` — 中断 turn 注入 continue 指令。
- [unverified] — `~/Code/pi-go/docs/06-continue-command-design.md` 为本地先验研究，非 pinned `refs/` 克隆；其关于 Grok/Claude 行为为转述，未在 `refs/grok-build`、`refs/claude-code-analysis` 中逐行复核。

## 10. 风险与回滚

风险：五因子评分可能误判"最后请求与旧 todo 是否同一目标"，导致续跑错任务——以 `--pick`/`--todo`/`--from` 显式覆盖，并把重叠判定做成确定性 bigram 阈值而非模型判断；自动续跑若无 `no_progress` 兜底会烧 token。回滚方式：`disable = ["continue"]`，用户改用 #0403 的 `/goal` 长跑或手工重述任务；不得以"让模型自由续跑"作为回滚。后续项：把 continue 的完成判定与 #0403 goal 的 verdict 对齐，使"active goal 时 `/continue` 委托 goal 子系统"成为单一代码路径；`--fork` 跨已删除 cwd 的会话复制前缀待 #0105 支持。


### 实现差异（2026-12-21）

- `ViewFromSession` 从 0105 会话日志与 `wf.plan`/`wf.todo` 文档提取 View；plan 未勾选项读取 plan 文件；handoff 取最近 compaction；`Inject` 只追加一条 user 消息。
- 评分五因子权重固定（0.35/0.25/0.20/0.15/0.05），recency 从 1h 线性衰减到 7d；`--explain` 由 `Candidate.Parts/Reasons` 提供。
- `Auto` 通过 `run func(ctx) StepResult` 注入，停止条件覆盖完成、轮次、无进展、重复失败、压缩、预算、ask_user、错误；`MaxTurns` 硬上限 20。
- 请求快照落在会话的 `wf.continue` 文档：引擎在每次 provider 请求前调用 `OnRequest` 记录 canonical body，turn 成功后标记 committed。`--resend` 直接重发该 body，不追加消息；重发产生 tool call 时回退 `WF5407`（需要完整 tool 循环）。
- `Locker` 提供同会话互斥（`WF5404`）；`continue` 插件注册内置 skill。`wf continue` 支持 `--list/--from/--pick/--auto/--resend/--max-turns/--dry-run/--explain/--json`；`--auto` 复用注入的 `HeadlessRun`，以会话条目数 + 最后 seq + done todo 数作为 progress hash。
