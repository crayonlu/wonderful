# 0901 — testkit: 测试基座（假 provider SSE / PTY e2e / 故障注入 / replay）

| 字段 | 值 |
|---|---|
| ID | 0901 |
| 插件 id | `testkit` |
| 插件类型 (PluginKind) | Tooling (test harness) |
| 里程碑 | M1 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | — |
| blocks | #1002 |
| labels | `area:quality`, `type:meta`, `d9` |

> **Reuse-first (2026-12-20)**: 用 `httptest`、`os/exec`、`testing`、`go-cmp`、`rapid`、`go-snaps`，基准用 `testing.B`，不造测试框架。见 `docs/012-library-decisions.md`。

## 1. 背景与目标

wonderful 宣称的每一项"SOTA"都由测试背书（`docs/005-testing-and-verification.md`）。若测试基座不先落地，后面所有 AC 都无从机械核对。测试基座要解决的核心问题是：**在没有真实模型的前提下，能否确定性地复现一次 agent run，并对"引擎实际发出的请求"做断言**——这是上下文正确性（compaction/replay/prefix 稳定）的唯一可靠判据。

目标：提供 (1) 本地假 OpenAI chat-completions 与假 Anthropic Messages 的 SSE 服务器，脚本化请求/响应（含工具调用、坏 JSON、半包、429/5xx、断流）；(2) 真实 `wf` 二进制的 e2e harness（`os/exec` + PTY）；(3) 故障注入矩阵；(4) 存于 `testdata/` 的 replay fixtures。

## 2. 参考实现剖析

- **本机先验（pi-go，`~/Code/pi-go/docs/11-e2e-testing.md`，本地先验）**：给出了最完整的"自写假 OpenAI SSE 服务器"方案——端点 `POST /chat/completions`、每脚本一份 `fake/script.json` 响应队列、`testdata/sse/*.sse` 原始夹具；支持 `fixture`（按空行切事件并 `Flush`）、`status/headers/body`（429/503/400）、`cut_after_bytes`（`Hijacker` 提前断连模拟半帧）、`chunk_delay_ms`、`repeat_last`（本地先验 `:14`、`:453`）。场景清单覆盖正常文本、并行 tool_calls、增量拼接、缺 finish_reason、空响应、usage 尾块、429 限流/配额、5xx、流中断、context overflow、非法 JSON 参数（本地先验 `:500`）。确定性要求：零延迟零抖动、重试参数可配、`Retry-After: 0`、时间戳/ID 用固定值（本地先验 `:519`）。benchmark 放在同 `e2e` tag 的 `bench_test.go`，峰值内存用 `Maxrss`（本地先验 `:23`）。
- **本机先验（pi-go，`~/Code/pi-go/docs/16-sota-acceptance.md`，本地先验）**：AC-A2 用"严格 400 网关（对已裁剪/超预算请求返回 400）"来证明压缩后请求不超窗（本地先验 `:39`）；最终门禁要求 `-race`、`-tags e2e`、`-count=1` 连续通过（本地先验 `:156`）。这套"用会 400 的网关倒逼实现正确"的思路，直接移植为 wonderful 的 strict-gateway 夹具。
- **grok-build**：有独立的 `xai-grok-test-support`（含 `headless.rs`：spawn 真实二进制、读 stdout、断言 `ExitStatus`，`refs/grok-build/crates/codegen/xai-grok-test-support/src/headless.rs:1`），以及成熟的 PTY 测试栈 `xai-grok-pager-pty-harness`（`refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/lib.rs:1`，tests 下有 `pty_e2e/`、`leader_pty_e2e/`、`scenarios/`）。
- **pi**：`packages/*/test` 与 `vitest` 分层，可作为"TS 侧 fake provider 的思路"横向佐证，但其 e2e 不覆盖进程级 PTY 的字节级断言（弱于 pi-go 的 cvt/pty 方案）。
- **deepseek-harness**：其 `benchmarks/` 目录（如 `active-stream-reconnect`）展示了"可复现的流重连基准"思路，可借鉴其场景化组织。

小结/取舍：pi-go 的假 SSE + strict-gateway + 故障场景清单是经过验证的最佳蓝本（本地先验，非本仓库源码）；grok 提供 Rust 侧真实二进制/PTY harness 的工程范式。我们把两者合成 `wf-testkit`：假 provider 与故障注入用纯 Go 标准库 `net/http`/`httptest` 实现（对齐 `docs/005` 的"本地 SSE 服务器"），二进制 e2e 用 `os/exec` + PTY。**引用纪律**：凡标"本地先验"的结论来自 `~/Code/pi-go/docs/`，落地时须逐条在 `wf-testkit` 里重新实现并测试，不作为本仓库源码证据。

## 3. wonderful 的 SOTA 设计

- `wf-testkit` 是一个独立 package（`type:meta`，仅测试依赖 dev-dependency），不进生产二进制。
- 假 provider：单进程内起 `127.0.0.1` 随机端口，同时实现 OpenAI chat-completions 与 Anthropic Messages 两种线格式；请求按脚本队列消费，每次请求原文落盘供字段断言（不整段字节 golden）。
- 脚本化能力：`fixture`（.sse）、`status/body/headers`、`cut_after_bytes`（半帧断流）、`repeat_last`、按 `model` 路由（并发子代理用）。
- strict-gateway 夹具：一个会校验 token 预算、对"未裁剪历史/超窗请求"返回 400 的网关变体，用于 compaction/resume 的正确性倒逼。
- 二进制 e2e：`os/exec` 起真实 `wf`，`pty` 驱动交互；统一 env 白名单（临时 `HOME`/`XDG`、`TZ=UTC`、`LANG=C.UTF-8`）、`-count=1` 禁缓存、条件轮询带 deadline（禁裸 `sleep`）。
- 故障注入矩阵：429(rate_limit/quota)、5xx、timeout、truncated args、invalid utf8、stream death、tool panic、disk full——每格一个测试。
- replay fixtures 存 `testdata/replays/`，`E2E_UPDATE=1` 更新 golden。

## 4. 接口与契约

```go
// package testkit (wf-testkit)
type FakeProvider struct { /* addr, script []Step */ }
type Step struct {
	Fixture       *string
	Status        int
	Body          *string
	CutAfterBytes *int
	RepeatLast    bool
}

// StartFakeProvider 启动本地 httptest 假 provider；ctx 取消时关闭
func StartFakeProvider(ctx context.Context, script []Step) (*FakeProvider, error)
func (p *FakeProvider) BaseURL() string
func (p *FakeProvider) Requests() []json.RawMessage // 引擎实际发出的请求原文

type PtyHarness struct { /* spawn real wf binary under a pty */ }
func RunBinary(ctx context.Context, args []string, env map[string]string) (*exec.Cmd, error)
```

```text
testdata/
  sse/        text-basic.sse  tools-parallel-split.sse  tool-args-invalid.sse
              no-finish-reason.sse  empty.sse  usage-tail.sse  keepalive.sse
  fake/       text-basic.json  retry-429-then-ok.json  fail-429-quota.json
              retry-503-then-ok.json  cut-stream-then-ok.json  empty-x3.json
  replays/    <scenario>/session.jsonl  requests.json  events.ndjson
```

不变量：e2e 只连 loopback、零外网、零 `$HOME` 外写入；每条重试用例把退避压到毫秒级但仍保留一个断言默认值的单测。

## 5. 验证方法

用假 provider 的 `requests()` 断言"引擎实际发了什么"，这是上下文正确性的 ground truth：给定脚本化对话，断言请求条数、请求体关键字段、tool_call/result 配对；用 strict-gateway 断言压缩/resume 后请求不超窗、不含已裁剪中段。故障矩阵每一格断言"被正确分类并重试/失败"，且不 panic、不卡死。二进制 e2e 断言退出码、stdout/stderr 分行、NDJSON 合法性（复用 #0701）。

## 6. 测试方案

- L3 集成（假 provider）：`fake_openai_text_basic`、`fake_openai_tool_call_split`、`fake_openai_bad_json_repair`、`fake_openai_partial_frame_cut`、`fake_429_rate_limit_retries`、`fake_429_quota_no_retry`、`fake_5xx_backoff_then_ok`、`fake_stream_cut_retry`、`strict_gateway_rejects_overbudget`。
- L4 二进制 e2e：`e2e_binary_stream_json_exit`、`e2e_signals_sigint_130`、`pty_alt_screen_raw_bytes`、`pty_no_color_keeps_bold_dim`。
- L5 golden-replay：`replay_fixture_byte_equal`（归一化会话 id/耗时后逐字节）。
- L6 故障注入：`fault_matrix_all_scenarios_pass`（矩阵全覆盖）。
- L7 property：`proptest_sse_parser_never_panics`（对随机字节切分不 panic）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0901-1 | 假 provider 同时支持 OpenAI chat-completions 与 Anthropic Messages 的 SSE | `TestFakeProviderServesBothWireFormats`、`TestSSEFixturesFromDisk` | ✅ |
| AC-0901-2 | 脚本化覆盖工具调用/坏 JSON/半包/429/5xx/断流六类，逐条断言 | `TestFaultMatrix`（9 格）、`TestOpenAIToolCallSplitAcrossDeltas` | ✅ |
| AC-0901-3 | 429 限流重试、429 配额不重试，请求计数符合约定 | `TestFaultMatrix/429_rate_limit_retries_then_ok`、`TestFaultMatrix/429_quota_fails_fast` | ✅ |
| AC-0901-4 | `cut_after_bytes` 制造半帧断流：未产出内容时重试，已产出内容时不重放 | `TestFaultMatrix/stream_death_retries_then_ok`、`TestFaultMatrix/stream_death_after_output_is_not_replayed` | ✅ |
| AC-0901-5 | 真实 `wf` 二进制 e2e 可用 `os/exec` + PTY 启动并断言退出码/输出 | `TestBinaryRunsUnderSandbox`、`TestBinaryReportsTypedError`、`TestBinaryUnderPTY` | ✅ |
| AC-0901-6 | replay fixture 归一化后逐字节一致 | `TestReplayFixtureIsByteEqual`、`TestReplayNormalizesTempPaths`（golden `tests/testdata/replays/basic/session.ndjson`） | ✅ |
| AC-0901-7 | 故障注入矩阵全格通过，且无外网访问、无 `$HOME` 外写入 | `TestFaultMatrix`、`TestStrictGatewayRejectsContractViolations`、`TestBinaryRunsUnderSandbox`（HOME/XDG/TMPDIR 沙箱 + proxy 变量清除 + `$HOME` 无写入） | ✅ |

### 实现差异（deltas from spec）

1. **重试归属从 goai 移到 `provider.goai`。** 矩阵暴露两个真实缺陷：goai 对 429 一律重试（配额也会重试，浪费 3 次退避），且流中途断连（`unexpected EOF`）从不重试、却报 `WF2002 retries exhausted`。现在 provider 用 `WithMaxRetries(0)` 关掉 goai 的重试，自己执行类型化策略：配额不重试（`WF2001`）、429 限流/5xx/传输错误重试、已产出 delta 的断流不重放。错误码不变。
2. **工具调用的 finish reason 之前会丢。** goai 在 `ChunkStepFinish` 上给终止原因，末尾 `ChunkFinish` 常为空；旧代码只看 `ChunkFinish`，于是 `tool_use` 被报成 `end_turn`。已改为记录 step finish 并在收尾时使用。
3. **上下文取消要显式上报。** goai 在 ctx 取消时只是关闭 chunk 通道、不设 `Err()`，旧代码会把它当成正常结束；现在收尾检查 `ctx.Err()`。
4. **二进制 e2e 用 `plugins list` / `run --output-format` 覆盖**；`wf run` 接上 provider 图后，stream-json 的二进制端到端在 `tests/wfrun`（`TestBinaryAskNonTTYDoesNotBlock`）。
5. **"无外网" 的判据**是：所有 fake 只绑 loopback、子进程不继承 `HTTP(S)_PROXY`、`HOME/XDG/TMPDIR` 指向沙箱且运行后 `$HOME` 无写入；进程级系统调用层面的出网拦截不在本 issue 范围（属 0502）。

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D9.1（每个 AC 有具名测试）与 D4.4（故障注入矩阵 100% 通过）。参考里只有 pi-go（本地先验）系统化实现了"假 SSE + strict-gateway + 故障矩阵 + PTY"，而这正是本仓库 SOTA 方法论的来源；grok 有 PTY harness 但缺"用 400 网关倒逼上下文正确性"。wonderful 把二者合并成单一 `wf-testkit`，使"上下文正确 / 可靠性"从断言变成可复现实验，这是 D1/D4 全绿的地基。

## 9. 溯源

- `~/Code/pi-go/docs/11-e2e-testing.md:14`（本地先验）— 自写假 OpenAI SSE 服务器与夹具。
- `~/Code/pi-go/docs/11-e2e-testing.md:453`（本地先验）— `fake/script.json` 与 `cut_after_bytes`/`repeat_last`。
- `~/Code/pi-go/docs/11-e2e-testing.md:500`（本地先验）— 故障/协议场景清单。
- `~/Code/pi-go/docs/11-e2e-testing.md:519`（本地先验）— 确定性（零延迟、可配 retry、固定 ID）。
- `~/Code/pi-go/docs/11-e2e-testing.md:23`（本地先验）— benchmark 与 `Maxrss`。
- `~/Code/pi-go/docs/16-sota-acceptance.md:39`（本地先验）— strict 400 网关证前后缀/预算。
- `~/Code/pi-go/docs/16-sota-acceptance.md:156`（本地先验）— `-race`/`-tags e2e`/`-count=1` 门禁。
- `refs/grok-build/crates/codegen/xai-grok-test-support/src/headless.rs:1` — spawn 真实二进制的 headless 测试 runner。
- `refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/lib.rs:1` — PTY 测试栈。
- `refs/deepseek-harness/benchmarks/active-stream-reconnect/` — 场景化流重连基准的组织思路。
- `docs/005-testing-and-verification.md:22` — 假 provider 作为 headless 测试基础。
- `docs/005-testing-and-verification.md:34` — 用脚本 harness 断言真实请求。

## 10. 风险与回滚

- 风险：假 provider 与真实 wire 格式漂移，导致"测试通过但线上失败"。缓解：假 provider 的夹具直接取自真实 provider 抓包的脱敏样本，且 `Provider` 一致性套件（#0103）对两种实现跑同一组用例。
- 风险：PTY e2e 在 CI 上不稳定。缓解：Unix-only 门控、带 deadline 的条件轮询、失败上传 `$WORK`/`requests/`/`events.ndjson` 证据。
- 回滚：`testkit` 是 dev-only 依赖，移除不影响生产二进制；某格故障用例若长期 flaky，可先 `t.Skip` 并开 issue，不阻塞主线。后续项：`live`（真实模型/toolhome）测试放显式 build tag，不进默认 CI。
