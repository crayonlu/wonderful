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
| BF-0103-LIVE13 | per-family fake fixture + canonical/usage assertion for the wire families（adapter 接线已在 0106 落地：31 个 kind 全部可构造） | implementation | 0106（provider wire adapters） | 0106 AC-2 | 每 family 一条 fake fixture + canonical 请求断言 |
| BF-0106-EXOTIC | `google-interactions` 与 `pi-messages` wire family 仍无适配器；`third_party/goai` 本地 fork 已就绪，缺的是精确 wire 形状（`google-interactions` 的 `Interactions.Step[]` 类型来自未 vendored 的 `@google/genai`；`pi-messages` 的 `Context` 块结构来自 pi `types.ts`） | implementation | 上述 SDK 类型可获取，或拿到真实 gateway 录制 | 出现真实需求或可录制流量 | 两个 family 各一条构造 + fixture 测试 |
| BF-0103-CATALOG | full model catalog (only qiniu/conatus-free today) | data | 0002 config + provider catalog source | config issue done | catalog golden with dates/retirement; `wf models --json` covers all configured providers |
| BF-1002-05 | every D5 beat cites an existing benchmark result | verification | D5.3, D5.4, D5.5 evidence | D5 measurements complete | `bench::test_scorecard_beats_cite_results` green |
| BF-D1.4 | compaction retained-fact recall ≥ reference（`TestLiveProbeRecallAfterCompaction` 已就绪，默认 skip；free 模型 `length` 截断 + 限流阻塞） | benchmark | 稳定 provider 额度 + pi-go 同场景 | 有可用额度 | 探针题召回记录 + pi-go 对比 |
| BF-D5.3 | token overhead (system + tool schema) ≤ reference：已具备 grok 对比通道（`scripts/compare-grok-wf.sh`），首条记录 wf 5603 input (+2784 cached) vs grok 5586 input + 36352 cache read；两侧 prompt/模型不同，尚不能据此判定达标 | benchmark | 多场景跑同脚本 + pi 参考 | BF-REF-BIN | ≥3 个场景的并排 token 计数与汇总判定 |
| BF-0201-COST | 成本账（`cost_micros`）恒为 missing：goai 不返回成本，`max_spend_usd` 无数据时 fail-closed 为 `WF4112` | data | provider 成本字段或本地价格表 | 需要按模型定价或 provider 上报 | `cost_micros` 非空、`partial=false`；spend cap 用例 |
| BF-D5.4 | 50-turn peak RSS ≤ reference | benchmark | 0102/0105 + 1002 | engine/session done | RSS result JSON |
| BF-D8.5 | host Claude/Codex/Grok as subagents（Grok Build 已真机验证：WF_LIVE_SUBAGENT=1 下 Runtime 拉起真实 `grok -p` 并返回模型输出；Claude/Codex 适配器已写，但本机没有这两个二进制） | external evidence | 安装 Claude Code / Codex CLI（或用户给定路径） | 二进制可用 | 三个真二进制各自通过 Runtime 跑通的 heterogeneous e2e |
| BF-D9.4 | reproducible signed release | implementation | 1001 | M6 | release evidence |
| BF-1101-ACTIVATION | `search_tools` activation is per-process: a resumed session re-folds tools the model had already retrieved, costing one extra search per tool | implementation | — | a resumed run is observed paying repeated searches | activation ids persisted in a `wf.tools` document and replayed into the registry |
| BF-1101-TOOL-DESC | built-in tool descriptions live in `wfprovider`'s map, not on the tools, so `ToolDoc.Description` is empty for built-ins (wire output is unaffected; it falls back to that map) | implementation | — | `wf plugins manifest` or search needs built-in descriptions | `Description()` on the built-in tools, map deleted |

| BF-D9.5 | public benchmark on every release | verification | 1002 full + release | M6 | release result JSON |
| BF-0207-TUI | TUI 对 live/resumed 附件渲染占位行（headless 契约与文本占位已实现） | implementation | 0801（deferred UI） | 0801 落地 | PTY 断言两种路径的占位行 |
| BF-0702-WFRUN | ACP server 的 `Prompter` 尚未接到真实 engine（无 `wf acp` 子命令） | implementation | 无 | 需要编辑器直连时 | 新增 `wf acp` 入口并用 fake provider 跑通 session/new→prompt |
| BF-0004-SEAMS | 0004 中依赖运行态 seam 的 op（turn/plan/memory/schedule/workflow/skill/usage/context.compact）未挂载时返回 WF8103 | implementation | 无 | 接入真实 runtime 时 | 每个 op 一条真执行测试 |
| BF-0502-LANDLOCK | Linux 沙箱只有 bwrap，没有按设计叠加 Landlock 第二层（AC-01 文字已改为 bwrap） | implementation | 无（本可在受限子进程 exec 前施加） | 需要内核级纵深防御时 | Landlock 规则 + 受限子进程探针测试 |
| BF-0502-NET-PERHOST | Linux bwrap 无法按主机过滤网络；配置了 `net.allow` 时拒绝执行 | implementation | 无（需代理或 cgroup/eBPF） | 需要 Linux 细粒度网络放行 | per-host allowlist 通过、allow 外被拒 |
| BF-0501-FRONTEND | 审批的交互答案器只有 stdin；没有 JSON-RPC/ACP 前端驱动 `Broker.Resolve` | implementation | 无 | 需要前端审批通道时 | 前端接 `ApprovalPolicy.OnAnswer` 的端到端测试 |
| BF-0604-CLI | 没有 `wf mcp auth <server>` 子命令：交互式授权目前只能借 `wf run` 所在终端完成，且未从 401 的 `WWW-Authenticate` 反推 metadata | implementation | 无 | 需要独立授权流程时 | CLI 完成 `wf mcp auth` 并把 token 写入凭据库 |
| BF-0404-SNAPSHOT | `wf.continue` 快照必须保存原始出站请求字节才能原样重发，因此绕过脱敏（`PutDocumentRaw`，0600 会话库） | implementation | 无 | 需要加密或按引用存储时 | 快照改为凭据引用 + 重建 |
| BF-0203-REDACT | `memory` 的 `inbox.jsonl` 与 topic 文件按设计保存用户要求记住的原文，模型写入的提案若含密钥会落盘；脱敏会破坏用户知识 | implementation | 无 | 出现真实泄漏场景 | 提案落盘前脱敏，或 accept 时提示 |
| BF-0003-SCHEMA | AC-9 的属性键 property 测试未做（当前用 `allowedAttrs` 白名单丢弃未知键） | implementation | 无 | 事件种类继续增加时 | 随机事件生成 + 键集合等于 schema 的 property 测试 |
| BF-0003-RETENTION | retention 只按库文件 mtime 删除，没有逐行 TTL | implementation | 无 | 单库长期累积时 | 按 ts 删除旧行并断言行数 |
| BF-0603-INSPECT | 没有 `wf mcp list`：原始 server/tool 名只在 `McpServerReady` 事件里 | implementation | 无 | 需要人工排查 server 工具时 | CLI 列出 server/协议版本/工具原名 |
| BF-0601-EVENTS | `Notification`/`PostToolUseFailure`/`TeammateIdle`/`TaskCreated`/`TaskCompleted`/`SubagentStart`/`SubagentStop` 已在事件集内可派发，但上游生产点未接 | implementation | 通知 sink / 团队板 / subagent 运行时 | 生产点落地 | 每个事件一条端到端断言 |
| BF-0204-VECTOR | 向量检索适配器（当前只有 FTS5 + CJK LIKE 回退，默认无向量表） | implementation | embedding provider + 检索评测 | 需要向量召回时 | 适配器接口 + 召回对比 + 默认关闭仍成立 |
| BF-0201-COUNTTOKENS-LIVE | 真实 Anthropic `count_tokens` 端点验证（当前用假 SSE/HTTP 服务器覆盖协议） | external evidence | Anthropic key（BF-0103-LIVE13） | 有 Anthropic 额度 | 真实请求返回 input_tokens 且与 usage 同量级 |
| BF-0206-REF | 技能摘要 token 开销与参考基线对比（已记录 18 技能 849 tokens） | benchmark | 参考二进制 | BF-REF-BIN closed | 同场景技能目录 token 对比 |
| BF-0205-REF | 前缀 token 开销与参考基线对比（本地无 pi-go 二进制；已记录 1069 / 6870 bytes） | benchmark | 参考二进制 | BF-REF-BIN closed | 同场景前缀 token 对比 |
| BF-REF-BIN | reference binaries for same-scenario comparison：`grok` CLI 已可用并接入 `scripts/compare-grok-wf.sh`（首个同场景记录 `benchmarks/results/2026-12-25-grok-vs-wf.json`）；pi / claude 二进制仍缺 | external | 获取 pi/claude 二进制 | 二进制可用 | 同场景（同一 workspace/prompt）结果并排记录，至少一条 wf 与每条参考的对比 |
| BF-REF-KEYS | real provider keys beyond qiniu | external | user-supplied keys | available | live per-family tests (or keep fake fixtures) |
| BF-0205-DATE-ROLLOVER | Date inside `<runtime-context>` only refreshes when a new run appends a block; grok uses one-shot rollover `<system-reminder>` after midnight | prompt | 0205 | When a session spans local midnight | Test with injected clock crossing midnight emits exactly one rollover reminder and keeps prefix digest unchanged || BF-0205-REMINDER-KIND | Synthetic user messages identified by ad-hoc `ID` checks instead of a `SyntheticReason` tag (`SystemReminder`/`RuntimeContext`/`Compaction`) | durable/prompt | 0105 | When adding further reminder producers | All injected non-task user items carry typed reason; `wfcontinue` and compaction skip by reason || BF-0205-TODO-GATE | Turn stops on plain text even with pending todos (grok TodoGate nudges and forces another turn, capped per prompt) | engine/plan | 0305, 0102 | When todo gate flag/config is designed | Pure gate unit tests + engine stop-loop e2e proving nudge then stop and cap behaviour |
## Closed entries

| ID | Closed | Evidence |
|---|---|---|
| BF-0103-SSE-NOINDEX | 2026-12-25 | Forked goai at `third_party/goai`: `internal/openaicompat.ParseStream` now tracks a per-wire-index key map and starts a fresh call when a delta carries a new id or name, so gateways that omit/reuse `tool_calls[].index` yield distinct parallel calls. Tests: `TestParseStream_ParallelToolCallsOmittedIndex`, `TestParseStream_ParallelSameNameOmittedIndex`, `TestParseStream_ParallelToolCallsWithIndexes` (goai), `TestProviderParallelToolCallsWithoutSSEIndex` (repo). |
| BF-0603-STDERR | 2026-12-25 | MCP stdio keeps a bounded (4 KiB) stderr tail and includes it in transport failures, so `WF6604`/`WF6601` explain why a server died. Test: `TestStdioFailureCarriesServerStderr`. |
| BF-0505-LOCK | 2026-12-25 | Credential writes take an advisory `flock` and reload the file under the lock before mutating, so concurrent `wf credentials add` from two processes no longer loses an update. Tests: `TestConcurrentInsertMergesSiblingWrites`, `TestInsertWaitsForCrossProcessLock`. |
| BF-0003-DOCTOR | 2026-12-25 | `wf doctor [--json]` prints the telemetry ledger (`Summary()`). Test: `TestDoctorCLIReportsTelemetrySpans`. |
| BF-1101-MCP-PROMPT | 2026-12-26 | Tool catalogs fold behind `search_tools` once the externally-sourced tool count reaches `fold_threshold` (default 32), so an MCP setup with hundreds of tools no longer puts every schema on the wire. Built-ins are never folded; `fold_threshold = -1` disables it. Tests: `TestCatalogUnfoldedBelowThreshold`, `TestCatalogFoldsAboveThreshold`, `TestSearchToolsActivatesAndReturnsSchema`, `TestSearchToolsNoMatch`, `TestBuiltinsNeverFold`, `TestFoldDisabledByNegativeThreshold`, `TestAlwaysVisibleKeepsTool`, `TestFoldedCatalogShrinksRequestTools`, `TestUnfoldedCatalogSendsEveryTool`, `TestMcpToolsFoldBehindSearchInRealGraph`. |
| BF-0604-OAUTH | 2026-12-25 | `0604`: `internal/wfoauth` implements RFC 9728/8414 discovery (with origin fallback), RFC 7591 DCR (`token_endpoint_auth_method=none`, loopback redirect, client_id persisted), RFC 7636 PKCE S256 (rejects an AS without S256), a 127.0.0.1-only callback with state validation, RFC 6749 §6 refresh with re-authorization on failure, singleflight so 32 concurrent callers hit `/token` once, and a JSON token blob in `CredentialStore` via `wfcore.CredentialWriter`. `wfmcp.ServerSpec.SpecWithStore` wires it to `Spec.Auth`; `oauth = { credential = "..." }` and `bearer_env` are mutually exclusive. Errors carry only the stage and HTTP status. 11 tests incl. `TestOAuthAuthorizationCodeFlow`, `TestOAuthRefresh`, `TestOAuthConcurrentSingleFlight`, `TestOAuthErrorsDoNotLeakSecrets`, `TestMcpServerOAuthConfig`. |
| BF-0603-READONLY | 2026-12-25 | `wfmcp` parses `annotations.readOnlyHint`/`destructiveHint` into `wfcore.McpTool.ReadOnly`; only an explicit `readOnlyHint: true` without `destructiveHint` counts. `mcpTool.IsReadOnly` returns it, and `ParallelSafety` is now `ParallelUnsafe` for unannotated remote tools (it used to claim `ParallelSafe` for every MCP call, which could race two writes on one server). Test: `TestReadOnlyHintClassification` drives NewPool against a real HTTP server and checks all four cases. |
| BF-0603-HEADERS | 2026-12-24 | `0603` HTTP transport gained `Spec.Headers` (static non-secret values) and `Spec.HeaderEnv` (read per request, so a rotated token is picked up without rewriting config); `[[mcp.servers]] headers = { ... }` / `header_env = { ... }` parsed in `internal/wfmcp/config.go`; a missing variable fails with `WF6600` naming the variable instead of sending an empty `Authorization`. Tests: `TestHeaderEnvReachesServer`, `TestHeaderEnvRotatesPerRequest`, `TestHeaderEnvUnsetIsWF6600`, `TestStaticHeadersReachServer`, `TestServerSpecParsesHeaders`, `TestServerSpecRejectsNonStringHeader`. |
| BF-D8.4 | 2026-12-23 | `0702`：`internal/wfacp` ACP v1 server（initialize/session new/prompt/cancel/close，per-session 串行、generation gate 取消）与 `SDKServer`（op/list、op/call 走 `wfcontrol.Dispatch`）。字节级映射 golden（`internal/wfacp/map.golden`）。真实 engine 接线为 BF-0702-WFRUN。 Tests: `TestInitializeCapabilities`, `TestPromptStreamsOrderedUpdates`, `TestCancelDropsLateUpdates`, `TestJSONRPCErrorCodes`, `TestUpdateMappingGolden`, `TestSessionPromptsSerialize`, `TestSDKControlSharesDispatch`. |
| BF-D8.6 | 2026-12-23 | `0004`：`internal/wfcontrol` 41 op 目录、`ops.snapshot`、strict schema（`WF8102`）、未知 op（`WF8101`）、capability（`WF8104`）、未挂 seam 显式 `WF8103`、durable `control` 条目 + `ReplayState` 等价、`core.control` 插件（headless 不可 disable）、`wf op list/describe/call/serve` CLI。反 slash e2e `TestHeadlessSlashInputIsText`。 |
| BF-D6.1 | 2026-12-23 | `0502 sandbox.default`: macOS Seatbelt (sandbox-exec SBPL, roots canonicalized) and Linux bwrap (ro-bind /, rw bind roots, fresh tmpfs/dev/proc, --unshare-net); net deny verified with a real local listener; `run_shell` integration and `wf run` e2e verified on both macOS (local) and Linux (R9000P, kernel 7.0); fail-closed WF6102/WF6101 tested; `BenchmarkConfine` 17.7 µs (macOS) / 159 µs (Linux). CI `sandbox` matrix added. Landlock layering is not done → BF-0502-LANDLOCK. |
| BF-D6.2 | 2026-12-23 | `0501 approval.policy`: pure `Decide` with `deny > ask > allow`, ticket assigned by the guard, headless deny (`WF6002`) + allowlist (`doublestar`), stdin answerer on a tty, `WF6001/WF6003` for no/cancel, one terminal event per decision. 10 unit tests + 3 binary e2e (PTY yes, no-tty deny, allowlist) ; `BenchmarkDecide` 4.5 ns. Also fixed `wfplan` replacing the guard list. |
| BF-D8.3 | 2026-12-23 | `0603 mcp.client`: stdio NDJSON + Streamable HTTP，握手/能力协商，`mcp__<server>__<tool>` 命名（64 字符 + hash 后缀），可逆 pin id，指数退避重连（1s→30s，5 次），24 KB shaping 复用 registry choke point，每 server 并发预算。14 个测试含真进程 stdio 与 httptest HTTP；`BenchmarkToolInjection` 68.6 µs。 |
| BF-D7.4 | 2026-12-23 | `0601 hooks.claude-compat`: 18 事件 + 三种拼写别名，fail-open，链式 `updatedInput`，仅 `PreToolUse` 阻止工具（`PreCompact`/`Stop` 保留控制流），Claude JSON + TOML 配置。20 个测试覆盖 dispatcher/引擎/真二进制；`BenchmarkDispatch` 2.19 µs。 |
| BF-0504-HOOKS | 2026-12-23 | hook 拒绝理由经 `errResult` 的 `redactText` 出口，模型侧只见占位符：`TestE2EHookReasonIsRedacted`。 |
| BF-D7.3 | 2026-12-22 | `0602 core.policy`: managed `[requirements]` lock + forced values, strict WF6501 for any lower-layer write, project trust gate (read-only + WF6503), remote risk seam. 20 tests: `tests/wfpolicy` (incl. 200-case property), `tests/wfrun/policy_test.go` binary e2e, `tests/wfcli/policy_test.go`; `BenchmarkMerge` 60.7 µs. |
| BF-0002-PLUGINCFG | 2026-12-22 | `wfrun.applyPolicy` writes the merged four-layer table to a 0600 temp file and points `WF_CONFIG` at it for the graph, so every plugin reads user/project/managed options. `TestE2EMdmForcedValueWins` proves a model that exists only in the managed layer is used. |
| BF-D6.4 | 2026-12-21 | `0505 credentials.file`: 0600 恒等（读/写/启动三处断言）、sync/rename 失败回滚保持旧字节、`credential:` 值注册进 `redact.default` 后 spill 只含占位符、vault 只存 origin、`wf credentials` 仅从 stdin 收值。测试：`TestAtomicWriteRollbackKeeps0600`、`TestResolveRepairsLooseMode`、`TestStrictModeFailsClosedAtStartup`、`TestConfigContainsOnlyRefs`、`TestProptestNoSecretInSerializedConfig`、`TestTelemetryRecordsRefAndPresenceOnly`、`TestCredentialSecretRedactedBeforeSpill`、`TestVaultHoldsOriginNotSecret`、`TestE2ESecretNotInLogsOrSpillOrSession`、`TestCredentialsCLIAddListRemove`；`BenchmarkResolve` 1.29 µs/op。 |
| BF-0405-DURABLE | 2026-12-21 | `Durable` 将每次变更追加为 `team` entry；`LoadDurable` 从日志重放；`team_task_create/list/update` 工具经同一 Durable 写入。测试：`TestDurableBoardReplays`、`TestTeamToolsThroughRegistry`（含 WF5502 透传）。 |
| BF-D6.3 | 2026-12-21 | `0504 redact.default`: single choke point in `tool.registry`, stable `[REDACTED:kind:n]` placeholders, restore, counts-only telemetry; `tests/wfredact` 11 tests plus `tests/wftool` `TestShapingAndRedaction`. |
| BF-0204-PUSH | 2026-12-21 | `Index.ReindexSession` 在每次 `wf run` 成功后推送单会话索引；`TestReindexSessionPush` 覆盖更新与删除。 |
| BF-0403-DAEMON | 2026-12-21 | `wf schedule add|list|tick [--interval N --max-ticks M]` + `TestScheduleAddListTick`（到期只投递一次）。 |
| BF-0402-CLI | 2026-12-21 | `wf workflow validate|run --file` + `TestWorkflowValidateAndRun`/`TestWorkflowRejectsNonAST`；run 通过注入的 `HeadlessRun` 逐节点执行。 |
| BF-D4.2 | 2026-12-21 | `TestSIGKILLThenResume`：外部 SIGKILL 中断流式回合后，同 session 再次 `wf run` 退出 0，会话条目可读。 |
| BF-1002-04 | 2026-12-21 | `TestFiftyTurnMemoryBound`：50 次真实图运行后 heap 3.3MB / Sys 24MB（上限 512MB）；`benchmarks/results/2026-12-21-50turn.json`。RSS 参考对比仍为 BF-D5.4。 |
| BF-D1.1 | 2026-12-21 | `TestReplayRequestBytesEqual`（两次全新运行相等）之外，新增 `TestResumeAfterRestartWireBytesEqual`：turn 1 落盘后重建 session graph，从 durable log 恢复上下文发出的 goai HTTP body 与内存续接逐字节相等。 |
| BF-0105-MIGRATE | 2026-12-21 | `migrations` v0→v1 + `migrate` 事务；`TestMigrationChainV0ToV1` 证明旧库升级后条目字节不变，v2 库返回 WF7001。 |
| BF-0504-CROSSPROC | 2026-12-21 | 仅持久化占位符的 origin（如 `env:NAME`），不落 secret；`TestCrossProcessRestoreFromEnv` 证明新进程可恢复 env 来源，正则来源仍 fail-closed WF6202。 |
| BF-0504-ENTROPY | 2026-12-21 | `TestEntropyDetector`：Shannon ≥4.5 且长度 ≥32 的随机串被替换为 `[REDACTED:high_entropy:n]`；64 位 hex 与低熵词不误报；幂等 + restore。 |
| BF-D5.5 | 2026-12-21 | `TestP95ConcurrencyNoTwoX`：40 组样本，1 并发 p95=3.81ms、8 并发 p95=3.85ms，ratio 1.01 < 2；`benchmarks/results/2026-12-21-p95.json`。 |
| BF-D4.1 | 2026-12-21 | 同上；分类本身已由 `TestFaultMatrix` 覆盖，延迟预算由 `TestRetryHonorsRetryAfterBudget` 覆盖。 |
| BF-0103-RETRY | 2026-12-21 | `TestRetryHonorsRetryAfterBudget`：两次 429 + Retry-After: 1 后成功，断言 ≥1.8s 且 ≤6s；`benchmarks/results/2026-12-21-retry.json` 记录 2010ms/3 次尝试。 |
ok  	github.com/crayonlu/wonderful/tests/wfattach	0.939s	coverage: 5.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfaudit	0.092s	coverage: 3.2% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfbench	0.128s	coverage: 10.3% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfcli	0.112s	coverage: 36.4% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfcontext	0.068s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfcontinue	0.071s	coverage: 21.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfcore	0.038s	coverage: 61.4% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfcredentials	0.055s	coverage: 28.6% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfdurable	0.835s	coverage: 52.5% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfengine	0.083s	coverage: 35.2% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfevents	0.040s	coverage: 7.5% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wffs	1.791s	coverage: 28.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfheadless	0.041s	coverage: 3.7% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfmemory	1.768s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfmessage	0.084s	coverage: 18.8% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfoutput	0.254s	coverage: 29.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfplan	0.116s	coverage: 20.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfprompt	0.085s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfprovider	1.092s	coverage: 39.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfredact	0.056s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfrewind	0.484s	coverage: 23.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfrun	1.658s	coverage: 49.6% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfschedule	0.070s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfsearch	0.086s	coverage: 28.7% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfsessearch	0.529s	coverage: 22.0% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfsession	0.080s	coverage: 31.3% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfshell	2.444s	coverage: 28.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfskill	1.477s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfsubagent	0.093s	coverage: 11.5% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wftask	0.093s	coverage: 32.8% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfteam	0.039s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wftestkit	3.112s	coverage: 12.4% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wftokens	0.131s	coverage: 17.9% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wftool	0.169s	coverage: 2.1% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfweb	0.503s	coverage: 29.3% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/...
ok  	github.com/crayonlu/wonderful/tests/wfworkflow	0.179s	coverage: 1.4% of statements in ./internal/wfcore/..., ./internal/wfengine/..., ./internal/wfdurable/... = 85.3%（新增 storage/event/deferred 覆盖）。 |
| BF-D9.1 | 2026-12-21 | `scripts/check-ac-tests.py` 接入 check-issues：绿色 AC 的 `Test*`/`Benchmark*` 必须存在，CI 每次执行；并记录 `go test -coverpkg=./internal/wfcore/...,./internal/wfengine/...,./internal/wfdurable/... ./tests/...` = 85.3%（折入本行，原 BF-D9.2）。Test: `TestCheckACTestsRejectsMissingFunction` (`tests/wfcli`). |
| BF-D7.1 | 2026-12-21 | `TestPluginMetadataComplete`：每个已实现 kind 至少一个内置插件、ID 唯一、元数据完整；未知 enable 仍是 WF1001（已有测试）。未实现 kind（hook/sandbox/approval/mcp/telemetry/interop/control）按 open issue 白名单跳过。 |
| BF-D6.5 | 2026-12-21 | `tests/wfaudit` + `tests/testdata/plugins.golden`：26 个内置插件的 ID/kind/version/ABI/features/requires 清单，变更需同 commit 更新 golden。Tests: `TestBuiltinInventoryIsAudited`, `TestPluginMetadataComplete`. |
| BF-D1.5 | 2026-12-21 | 0503 `rewind.shadowgit`：shadow-git 快照/还原/undo、四类副作用结构化披露、追加式会话截断；`tests/wfrewind`（`TestRestoreRoundtripAndGitIsolation`, `TestDisclosureKinds`, `TestUndoIsExact`, `TestFailClosed`, `TestConversationRewindTruncates`, `TestCheckpointPersistence`, `TestCheckpointsAreSessionScoped`）+ `tests/wfrun` `TestRewindTruncatesNextRequest`（rewind 后下一请求不含被放弃回合）。 |
| BF-0203-INJECT | 2026-12-21 | 0205 的 dynamic 段落把 `Store.Entrypoints` 注入为第二条 user 消息；`TestPromptPrefixStableAcrossRuns` 断言它不进入冻结前缀。 |
| BF-0404-ASK | 2026-12-21 | `HeadlessResponse.AskedUser` 由会话中 `ask_user` 工具调用推导，`wf continue --auto` 据此停止；`TestAskUnderHeadlessRun` 断言。 |
| BF-0404-RESEND-TOOLS | 2026-12-21 | 重发产生 tool call 时执行工具批次并提交 assistant/tool_result（`TestResendExecutesToolBatch`），不再回退 WF5407。 |
| BF-0204-INCR | 2026-12-21 | `Reindex` 改为增量 reconcile：`mtime+size` 过滤、内容哈希确认、单会话 upsert、消失文件删行、`Rebuild` 全量路径；`tests/wfmemory` 覆盖重建/损坏恢复路径：`TestReindexRestoresHits`, `TestCorruptIndexIsRebuilt`。 |
| BF-0202-RECALL | 2026-12-21 | 0202 四层压缩落地：`tests/wfcontext` 覆盖切点/apply/6 级阶梯/预计算/熔断/取消/确定性/L0 spill（`TestCutPointNeverSplitsToolPair`, `TestApplyKeepsHeadSummaryTail`, `TestLadderLevels`, `TestPrecomputeSkipsSummaryCall`, `TestBreakerTripsAfterThreeFailures`, `TestCancelLeavesNoEvent`, `TestCompactionIsDeterministic`, `TestSpillOversizedResults`），`tests/wfrun` `TestRunCompactsAndKeepsPrefix` 端到端证明压缩后请求 `messages[0]` 逐字节不变、摘要进入请求、被裁前缀不泄漏。live 探针在 conatus free 模型上被 `length` 截断与限流阻塞，记 BF-D1.4。 |
| BF-0305-HEADLESS | 2026-12-21 | `wf run --plan`/`--approve`：未获批提交以 `plan_awaiting_approval` 结束（exit 0、`plan_approved=false`），获批后写操作放行；`TestBinaryRunPlanAwaitingApproval`、`TestBinaryRunPlanApproved`。 |
| BF-0701-BINARY | 2026-12-21 | `internal/wfrun` 接真实图；`tests/wfrun` 覆盖真实二进制的 stop/error/max_turns 退出码、`usage` 非零、ask 非 TTY 事件对：`TestBinaryRunJSONUsage`, `TestBinaryRunQuotaExitCode`, `TestBinaryRunMaxTurnsExit3`, `TestBinaryAskNonTTYDoesNotBlock`, `TestBinaryRunMissingPrompt`；live conatus 复测 `stop/exit 0/usage 76`。 |
| BF-0306-BINARY | 2026-12-21 | `TestBinaryAskNonTTYDoesNotBlock`：真实二进制非 TTY 下 `question_asked`/`question_answered{no_response}` 成对，进程不挂起。 |
| BF-D4.4 | 2026-12-21 | 0901 `wftestkit`: `TestFaultMatrix` 9 格（429 rate-limit/quota、5xx、流断、超时、非法 UTF-8、截断参数、工具 panic、落盘失败）+ strict gateway 三类拒绝；矩阵同时暴露并修掉 provider 的配额重试与 `tool_use` 终止原因丢失。 |
| BF-D8.1/8.2 | 2026-12-21 | 0701 契约落地：三格式 + 五值 `stop_reason` + 单点退出码映射；`tests/wfheadless`（`TestStopReasonExitCodeExhaustive`, `TestParseOutputFormatRejectsUnknown`, `TestFormatsAgreeOnTextAndUsage`, `TestStopReasonFromExit`）覆盖 seq/终态/退出码/格式一致性；`tests/wfrun` `TestBinaryRunJSONUsage` 覆盖真实二进制（stop/error/max_turns、非零 usage）。 |
| BF-D3 | 2026-12-21 | 0307 web_fetch + 0308 output shaping + 0309 web_search implemented; `tests/wfweb` (`TestFetchBlocksPrivateByDefault`, `TestWebSearchToolRegistration`) + `tests/wfoutput` (`TestShapeSpillsAndKeepsHeadTail`, `TestRecallOffsetLimitAndGrep`) cover SSRF, spill/recall, generic provider. |
| BF-0307-SHAPE | 2026-12-21 | oversized markdown now shaped/spilled by `tool.output`; AC-307-07 closed via `TestWebFetchOutputIsShapedAndSpilled`（fetch → registry shaping → 0600 spill）。 |
| BF-0105-CORE | 2026-12-21 | `internal/wfdurable`: atomic SQLite commit log + materialized entries/documents/submissions, deterministic context derivation, idempotent interrupted-turn recovery, idempotent requestID, `wf.agent` model/effort; engine commits each step before continuing. Tests: `TestSQLiteReopenPreservesContextAndDocs`, `TestContextSynthesizesMissingResultAndReset`, `TestRecoverClosesInterruptedTurnIdempotently`, `TestSubmissionRequestIDIdempotent`, `TestEngineCommitBeforeContinue`, `TestFollowUpsPersistWithResults`. |
| BF-0305-REPLAY | 2026-12-21 | `wfplan` op-transcript replay: Enter/Submit/Approve/Reject/Revise/Exit/Todo restore todo+plan state; JSON log form replays identically; write guard holds after unapproved replay. Property: no random transcript reaches Approved without Enter→Submit→Approve. Tests: `TestReplayRestoresTodoAndPlanState`, `TestReplayWriteGuardBlocksUnapproved`, `TestProptestPlanGateNeverReachesApprovedWithoutSubmitAndApprove`. |
| BF-0306-REPLAY | 2026-12-21 | `wfask` `Service.ReplayAsk` reproduces AskOutcome and QuestionAsked/Answered event pair from a `RecordedAsk` transcript; headless no-response path covered; property replays a 4-outcome sequence. Tests: `TestReplayRestoresQAAndOutcome`, `TestReplayHeadlessNoResponse`, `TestProptestAskTranscriptReplay`. |
| BF-0505-FILE | 2026-12-20 | `credentials.file` FileStore: 0600, atomic temp+fsync+rename, env fallback, Refresh, WF6301 repair; tests: `TestFileStore0600AtomicResolveRefresh`, `TestFileStoreRefreshSeesSiblingUpdate`, `TestResolveRepairsLooseMode`. Full 0505 telemetry/spill/session no-secret matrix remains BF-D6.4. |
| BF-D3.4 | 2026-12-20 | `tool.search` grep/glob/list_dir/fuzzy + stable ordering + gitignore closed. Tests: `TestGrepOutputModes`, `TestGrepContextAndStableOrder`, `TestGrepRespectsGitignoreAndExplicitPath`, `TestGrepHeadLimitNoticeAndGlob`, `TestListDirBudgetAndFuzzyDegraded`. |
| BF-D3.2 | 2026-12-20 | `tool.shell` auto-background/process-group/WaitDelay/job table closed; D3.2 green. Tests: `TestAutoBackgroundThenWaitJob`, `TestHardTimeoutKillsCommand`, `TestJobTableNeverEvictsRunning`, `TestWaitDelayPreventsPipeHang`, `TestStopJobKillsProcessGroup`. |
| BF-D3.1 | 2026-12-20 | `tool.fs` six-tier edit + path lock + freshness closed; D3.1 green. Tests: `TestEditTierLineNumberPrefix`, `TestEditTierUnicodeAndTrailing`, `TestPathLockCollapsesEquivalentPaths`, `TestFreshnessGuard`, `TestEditsAtomicOverlapAndNoChange`. |
| BF-D2 | 2026-12-20 | `engine.default` implemented + 5 AC tests in `tests/wfengine`; D2 green. Tests: `TestOneRunPerChain`, `TestFollowUpKeepsChain`, `TestInterruptClosesPendingToolCalls`, `TestGuardWarnThenPause`, `TestParallelToolsResultsInCallOrder`. |
| BF-0103-06 | 2026-12-20 | `wf config dump/validate` redaction; `CredentialStore` + `SecretHandle` (all fmt verbs redacted); literal api_key rejected WF6303; fake provider sees store key; tests: `TestSecretHandleNeverFormatsPlaintext`, `TestLiteralKeyInConfigIsWF6303`, `TestConfigDumpRedactsCredential`, `TestConfigValidateRejectsLiteralSecret`. File-store 0600/atomic remains 0505, not this BF. |

| BF-0401-WORKTREE | 2026-12-26 | 嵌套 subagent 的 `SpawnReq.Worktree` 目录现经运行时注入为 `req.Cwd` 并传给 Runner（内置/外部二进制均走 `cmd.Dir = req.Cwd` 优先于固定 `Dir`），子代理写入只落在该临时目录，运行结束后回收。Test: `TestWorktreeIsolatesParentWorkspace`。 |
