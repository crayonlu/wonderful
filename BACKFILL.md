# BACKFILL — deferred verification / dependency work

Purpose: record work that is **not buildable now** because an upstream issue is not implemented, and
the exact trigger that brings it back. Design-level gaps are stated explicitly here; they are not a
reason to call a completed design "not SOTA".

Rules:

- Every entry has an ID, a blocker, a **callback trigger**, and the evidence that closes it.
- When the blocking issue is marked `done`, the entry is executed in the same or immediately next
  part and removed/marked done here.
- A part may be `SOTA-design` while a BF entry is open; it becomes `SOTA-verified` only when the
  evidence lands.
- This file is read in `AGENTS.md` and updated in the same commit as the part that creates/retires
  an entry.

## Open entries

| ID | Gap | Type | Blocked by | Callback trigger | Evidence to close |
|---|---|---|---|---|---|
| BF-0103-LIVE13 | live proof for all 13 wire families (only qiniu/conatus-free today) | external evidence | provider keys (Anthropic/Google/Bedrock/…) or per-family fake SSE fixtures | fixture work or keys available | one fake/live decode test per family; same canonical request assertion |
| BF-0103-CATALOG | full model catalog (only qiniu/conatus-free today) | data | 0002 config + provider catalog source | config issue done | catalog golden with dates/retirement; `wf models --json` covers all configured providers |
| BF-0103-RETRY | retry latency budget assertion (typed policy landed in `provider.goai`; jitter/distribution not measured) | verification | 1002 provider benchmark | 1002 D5.3/5.4 available | recorded latency distribution + retry-after behavior |
| BF-1002-04 | 50-turn peak RSS and 1→N subagent concurrency degradation | verification | 0102/0105/0401 done; 缺 50 回合真实会话 | `wf run` 接 provider 图 | `TestPeakRSSAndConcurrency` on a real 50-turn session |
| BF-1002-05 | every D5 beat cites an existing benchmark result | verification | D5.3, D5.4, D5.5 evidence | D5 measurements complete | `bench::test_scorecard_beats_cite_results` green |
| BF-D1.1 | `replay(log).messages == recorded_requests` **byte-for-byte**（canonical 级等价已由 `TestReplayEqualsRecordedRequest` 证明；字节级由 goai 序列化，未断言） | verification | goai 序列化契约 | 需要 wire 级 codec | 录制请求字节与重建字节逐字节相等 |
| BF-D1.4 | compaction retained-fact recall ≥ reference（`TestLiveProbeRecallAfterCompaction` 已就绪，默认 skip；free 模型 `length` 截断 + 限流阻塞） | benchmark | 稳定 provider 额度 + pi-go 同场景 | 有可用额度 | 探针题召回记录 + pi-go 对比 |
| BF-D4.1 | retry latency budget (classification itself is now covered by `TestFaultMatrix`) | verification | 1002 / 0103 retry | same as BF-0103-RETRY | latency distribution result |
| BF-D4.2 | crash-safe resume at arbitrary byte boundary（`wf run` 已可被外部 kill；缺 SIGKILL 用例） | verification | 0105 + 0901 harness | 随时可做 | 外部 SIGKILL 后重开，请求仍合法 |
| BF-D5.3 | token overhead (system + tool schema) ≤ reference（0201 校准 meter 与 `tests/wftokens` 已交付；缺与参考二进制同场景计数） | benchmark | BF-REF-BIN + 1002 | 参考二进制可用 | 每个场景的 token 计数与参考对比 |
| BF-0201-COST | 成本账（`cost_micros`）恒为 missing：goai 不返回成本，`max_spend_usd` 无数据时 fail-closed 为 `WF4112` | data | provider 成本字段或本地价格表 | 需要按模型定价或 provider 上报 | `cost_micros` 非空、`partial=false`；spend cap 用例 |
| BF-D5.4 | 50-turn peak RSS ≤ reference | benchmark | 0102/0105 + 1002 | engine/session done | RSS result JSON |
| BF-D5.5 | ≥8 concurrent in-proc subagents before 2× p95（已有吞吐基准：`benchmarks/results/2026-12-21-subagent.json`，per-subagent ~2.5µs→~2.0µs；缺 p95 采样） | benchmark | 0401 done | p95 harness | 8 并发 p95 与 1 并发 p95 比值 < 2 |
| BF-D6.1 | sandbox Seatbelt/Landlock/bwrap | implementation | 0502 | 0501/0502 done | sandbox e2e |
| BF-D6.2 | approvals yolo/ask | implementation | 0501 | 0301 done | approval policy tests |
| BF-D6.3 | secret redaction at one choke point | implementation | 0504 | 0301/0308 done | redaction fault tests |
| BF-D6.4 | credentials write-only / 0600 / never logged | implementation | 0505 | 0002 done | credential file tests |
| BF-D6.5 | audited built-in plugin set | implementation | all capability plugins | M3/M4 plugins landed | inventory audit + signatures |
| BF-D7.1 | every capability is toggleable built-in | implementation | capability issues | plugins exist | registry/conformance matrix |
| BF-D7.3 | env→user→project→managed layering | implementation | 0002/0602 | 0002 done | four-layer merge tests |
| BF-D7.4 | Claude-compatible hooks | implementation | 0601 | 0102/0301 done | hook parity tests |
| BF-D8.3 | MCP client | implementation | 0603 | 0301 done | MCP stdio/http tests |
| BF-D8.4 | ACP + JSON-RPC SDK | implementation | 0702 | 0102/0701 done | ACP conformance |
| BF-D8.5 | host Claude/Codex/Grok as subagents（`subagent.inproc` 已交付；真实 ACP/SDK 启动器未接） | implementation | 0702 + 0401 increment | 0702 done | heterogeneous e2e |
| BF-D8.6 | `wf.control.v1` typed ops | implementation | 0004 | 0102/0105 done | `wf op list --json` + AC-0004 |
| BF-D9.1 | every AC has a named passing test | verification | all issues | each issue done | CI AC lint |
| BF-D9.2 | `wf-core` coverage ≥85% | verification | 0101/0105 | more core code lands | coverage report |
| BF-D9.4 | reproducible signed release | implementation | 1001 | M6 | release evidence |
| BF-D9.5 | public benchmark on every release | verification | 1002 full + release | M6 | release result JSON |
| BF-0105-MIGRATE | 迁移链 v0→vN 与旧代不可变 | implementation | 0105 迁移器 | 首个 schema 破坏性变更 | `TestMigrationChainV0ToVN` + 旧代字节不变 |
| BF-0207-TUI | TUI 对 live/resumed 附件渲染占位行（headless 契约与文本占位已实现） | implementation | 0801（deferred UI） | 0801 落地 | PTY 断言两种路径的占位行 |
| BF-0504-ENTROPY | high-entropy 检测器（当前为正则 + env 精确值；漏检无固定前缀的随机密钥） | implementation | 熵阈值与误报评测 | 出现无前缀密钥泄漏案例 | 熵检测器 + 误报率 + 幂等仍成立 |
| BF-0504-CROSSPROC | 跨进程 Restore（占位符映射当前在进程内，未知占位符 fail-closed WF6202） | implementation | 持久 vault 映射 | 需要跨进程写回 | 占位符持久化 + 冲突检测 |
| BF-0504-HOOKS | hook 载荷/错误串脱敏（0601 未实现；接入时复用同一 redactor） | implementation | 0601 hooks | 0601 落地 | hook 错误与载荷不含明文 |
| BF-0404-WIRE | 会话日志/文档到 `View` 的提取与真实 provider 注入（当前 resolver 读取 host 提供的 View） | implementation | 0105/0202 接线 | 需要端到端 `/continue` | 真会话 dry-run + 注入 e2e |
| BF-0404-RESEND | tier-0 原样重发接上 provider（当前只做快照校验并返回 body） | implementation | provider 请求快照存储 | 需要无进展重发 | 真 provider 断言请求字节一致 |
| BF-0404-CLI | `wf continue` / slash 命令解析（当前插件只注册 SkillSource） | implementation | wfcli | 需要 CLI 入口 | 二进制 dry-run/explain/exit codes |
| BF-0402-CLI | `wf workflow validate/run/resume` 子命令（引擎与插件已可用；当前通过 Go API/测试驱动） | implementation | CLI 需求 | 需要脚本化工作流 | 子命令 + 退出码 + JSON 状态 |
| BF-0404-WIRE | 会话日志/文档到 `View` 的提取与真实 provider 注入（当前 resolver 读取 host 提供的 View） | implementation | 0105/0202 接线 | 需要端到端 `/continue` | 真会话 dry-run + 注入 e2e |
| BF-0404-RESEND | tier-0 原样重发接上 provider（当前只做快照校验并返回 body） | implementation | provider 请求快照存储 | 需要无进展重发 | 真 provider 断言请求字节一致 |
| BF-0404-CLI | `wf continue` / slash 命令解析（当前插件只注册 SkillSource） | implementation | wfcli | 需要 CLI 入口 | 二进制 dry-run/explain/exit codes |
| BF-0402-CLI | 工作流真实 `subagent.inproc` 适配器与 `wf workflow run` 二进制入口（当前通过 `Agent` 函数注入，测试用假 agent） | implementation | 0401 runtime 接线 | 需要 CLI 跑 workflow | 真二进制 + 假 provider 的分层运行 |
| BF-0403-DAEMON | cron 常驻 tick 循环与后台作业执行（当前 `DeliverDue` 由调用方驱动） | implementation | 0102/0303 接线 | 需要进程内调度 | 常驻 tick + 作业 kill + 重启恢复 |
| BF-0405-DURABLE | 任务板接入 0105 durable 日志与 `team_task_*` 工具面（当前 `Replay` 从内存事件重建） | implementation | 0105 事件钩子 + wftool | 团队模式启用 | 日志回放重建 + 工具 e2e |
| BF-0204-VECTOR | 向量检索适配器（当前只有 FTS5 + CJK LIKE 回退，默认无向量表） | implementation | embedding provider + 检索评测 | 需要向量召回时 | 适配器接口 + 召回对比 + 默认关闭仍成立 |
| BF-0204-PUSH | 事件驱动的会话索引更新（当前 `wf search` 先做增量 reconcile：一次 stat/会话；push 钩子可省掉扫描） | implementation | 0105 事件钩子 | 会话数量大到扫描成为瓶颈 | 事件触发单会话更新 + 与 reconcile 等价 |
| BF-0201-COUNTTOKENS-LIVE | 真实 Anthropic `count_tokens` 端点验证（当前用假 SSE/HTTP 服务器覆盖协议） | external evidence | Anthropic key（BF-0103-LIVE13） | 有 Anthropic 额度 | 真实请求返回 input_tokens 且与 usage 同量级 |
| BF-0206-REF | 技能摘要 token 开销与参考基线对比（已记录 18 技能 849 tokens） | benchmark | 参考二进制 | BF-REF-BIN closed | 同场景技能目录 token 对比 |
| BF-0205-REF | 前缀 token 开销与参考基线对比（本地无 pi-go 二进制；已记录 1069 / 6870 bytes） | benchmark | 参考二进制 | BF-REF-BIN closed | 同场景前缀 token 对比 |
| BF-REF-BIN | pi/claude/codex reference binaries | external | build/obtain binaries | available | same-scenario comparison in results |
| BF-REF-KEYS | real provider keys beyond qiniu | external | user-supplied keys | available | live per-family tests (or keep fake fixtures) |

## Closed entries

| ID | Closed | Evidence |
|---|---|---|
| BF-D1.5 | 2026-12-21 | 0503 `rewind.shadowgit`：shadow-git 快照/还原/undo、四类副作用结构化披露、追加式会话截断；`tests/wfrewind` + `tests/wfrun` e2e（rewind 后下一请求不含被放弃回合）。 |
| BF-0203-INJECT | 2026-12-21 | 0205 的 dynamic 段落把 `Store.Entrypoints` 注入为第二条 user 消息；`TestPromptPrefixStableAcrossRuns` 断言它不进入冻结前缀。 |
| BF-0204-INCR | 2026-12-21 | `Reindex` 改为增量 reconcile：`mtime+size` 过滤、内容哈希确认、单会话 upsert、消失文件删行、`Rebuild` 全量路径；`tests/wfsessearch` 四个用例覆盖跳过/单会话/删除/重建等价。 |
| BF-0202-RECALL | 2026-12-21 | 0202 四层压缩落地：`tests/wfcontext` 覆盖切点/apply/6 级阶梯/预计算/熔断/取消/确定性/L0 spill，`tests/wfrun` 端到端证明压缩后请求 `messages[0]` 逐字节不变、摘要进入请求、被裁前缀不泄漏。live 探针在 conatus free 模型上被 `length` 截断与限流阻塞，记 BF-D1.4。 |
| BF-0305-HEADLESS | 2026-12-21 | `wf run --plan`/`--approve`：未获批提交以 `plan_awaiting_approval` 结束（exit 0、`plan_approved=false`），获批后写操作放行；`TestBinaryRunPlanAwaitingApproval`、`TestBinaryRunPlanApproved`。 |
| BF-0701-BINARY | 2026-12-21 | `internal/wfrun` 接真实图；`tests/wfrun` 覆盖真实二进制的 stop/error/max_turns 退出码、`usage` 非零、ask 非 TTY 事件对；live conatus 复测 `stop/exit 0/usage 76`。 |
| BF-0306-BINARY | 2026-12-21 | `TestBinaryAskNonTTYDoesNotBlock`：真实二进制非 TTY 下 `question_asked`/`question_answered{no_response}` 成对，进程不挂起。 |
| BF-D4.4 | 2026-12-21 | 0901 `wftestkit`: `TestFaultMatrix` 9 格（429 rate-limit/quota、5xx、流断、超时、非法 UTF-8、截断参数、工具 panic、落盘失败）+ strict gateway 三类拒绝；矩阵同时暴露并修掉 provider 的配额重试与 `tool_use` 终止原因丢失。 |
| BF-D8.1/8.2 | 2026-12-21 | 0701 契约落地：三格式 + 五值 `stop_reason` + 单点退出码映射；`tests/wfheadless` + `tests/wfcli` 覆盖 seq/终态/退出码/格式一致性；`tests/wfrun` 覆盖真实二进制（stop/error/max_turns、非零 usage）。 |
| BF-D3 | 2026-12-21 | 0307 web_fetch + 0308 output shaping + 0309 web_search implemented; `tests/wfweb` + `tests/wfoutput` cover SSRF, spill/recall, generic provider. |
| BF-0307-SHAPE | 2026-12-21 | oversized markdown now shaped/spilled by `tool.output`; AC-307-07 closed via `TestWebFetchOutputIsShapedAndSpilled`（fetch → registry shaping → 0600 spill）。 |
| BF-0105-CORE | 2026-12-21 | `internal/wfdurable`: atomic SQLite commit log + materialized entries/documents/submissions, deterministic context derivation, idempotent interrupted-turn recovery, idempotent requestID, `wf.agent` model/effort; engine commits each step before continuing. Tests `tests/wfdurable` (6). |
| BF-0305-REPLAY | 2026-12-21 | `wfplan` op-transcript replay: Enter/Submit/Approve/Reject/Revise/Exit/Todo restore todo+plan state; JSON log form replays identically; write guard holds after unapproved replay. Property: no random transcript reaches Approved without Enter→Submit→Approve. Tests `tests/wfplan/replay_test.go` (8). |
| BF-0306-REPLAY | 2026-12-21 | `wfask` `Service.ReplayAsk` reproduces AskOutcome and QuestionAsked/Answered event pair from a `RecordedAsk` transcript; headless no-response path covered; property replays a 4-outcome sequence. Tests `tests/wfask/replay_test.go` (3). |
| BF-0505-FILE | 2026-12-20 | `credentials.file` FileStore: 0600, atomic temp+fsync+rename, env fallback, Refresh, WF6301 repair; tests in `tests/wfcredentials/file_test.go`. Full 0505 telemetry/spill/session no-secret matrix remains BF-D6.4. |
| BF-D3.4 | 2026-12-20 | `tool.search` grep/glob/list_dir/fuzzy + stable ordering + gitignore closed. |
| BF-D3.2 | 2026-12-20 | `tool.shell` auto-background/process-group/WaitDelay/job table closed; D3.2 green. |
| BF-D3.1 | 2026-12-20 | `tool.fs` six-tier edit + path lock + freshness closed; D3.1 green. |
| BF-D2 | 2026-12-20 | `engine.default` implemented + 5 AC tests in `tests/wfengine`; D2 green. |
| BF-0103-06 | 2026-12-20 | `wf config dump/validate` redaction; `CredentialStore` + `SecretHandle` (all fmt verbs redacted); literal api_key rejected WF6303; fake provider sees store key; tests in `tests/wfcredentials`, `tests/wfprovider/config_test.go`, `tests/wfcli/config_test.go`. File-store 0600/atomic remains 0505, not this BF. |
