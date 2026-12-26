# 1002 — bench: 基准与对比 harness

| 字段 | 值 |
|---|---|
| ID | 1002 |
| 插件 id | `bench` |
| 插件类型 (PluginKind) | Tooling (benchmark harness) |
| 里程碑 | M6 |
| 优先级 | P0 |
| 状态 | in-progress |
| SOTA level | SOTA-design (verification: BACKFILL.md BF-1002-04 / BF-1002-05) |
| depends-on | #0901 |
| blocks | — |
| labels | `area:quality`, `type:meta`, `d5` |

## 1. 背景与目标

"wonderful 更快/更省"若没有公开、可复现的对比数据，就只是断言。`docs/006-sota-scorecard.md` 规定：D5 的每条"beats"都必须由一份 checked-in 的 `benchmarks/results/*.json` 背书，否则该维度不得判绿（`docs/006-sota-scorecard.md:124`）。因此需要一个基准 harness：对 `wf`（release）与参考实现跑**完全相同的脚本化场景**，产出带机器信息的结构化结果，供 scorecard 直接引用。

目标：`scripts/bench.sh` 对 `wf(rel)` 与 grok-build（源/二进制）、pi、claude、codex 跑同一脚本场景；采集指标（冷启动 / TTFT / token 开销 / 50 回合峰值 RSS / 并发退化）；结果存 `benchmarks/results/<date>-<sha>.json`（含机器信息）；scorecard 的 beats 行引用该文件。

## 2. 参考实现剖析

- **本文档 `docs/005-testing-and-verification.md`**：明确了对比方案——`scripts/bench.sh` 对 `wf`、`refs/grok-build`（源码或发布二进制）、`refs/pi`/Claude Code/Codex 跑相同脚本场景（`docs/005-testing-and-verification.md:76`）；指标是冷启动、TTFT、token 开销（system prompt + tool schema）、压缩后 retained-fact recall、最大并发子代理数、峰值 RSS（`:80`）；结果 checked into `benchmarks/results/<date>-<sha>.json` 并附机器描述（`:82`）。且规定"没有 results 就不许声称 faster/better/more reliable"（同段）。
- **scorecard D5**：把指标量化为门槛——冷启动 < 100 ms（`docs/006-sota-scorecard.md:67`）、TTFT overhead < 30 ms、token overhead ≤ reference、50 回合峰值 RSS ≤ reference、并发子代理 ≥ 8 前不退化（同表）。评分规则要求 beats 由 `benchmarks/results/*.json` 背书（`docs/006-sota-scorecard.md:124`）。
- **本机先验（pi-go，`~/Code/pi-go/docs/11-e2e-testing.md`，本地先验）**：benchmark 与 soak 放独立门禁——`bench_test.go` 同 `e2e` tag、`-bench` 显式触发；覆盖 100 MB 级事件日志投影、10 万条消息压缩、8 并发子 agent、启动耗时；内存用 `ProcessState.SysUsage().Maxrss`（本地先验 `:23`）；且"不在共享 CI runner 上卡绝对毫秒，只记录趋势与宽松上限"（同段）——这对我们的"机器信息 + 相对比较"设计是重要约束。
- **本机先验（pi-go，`~/Code/pi-go/docs/16-sota-acceptance.md`，本地先验）**：AC-E2 用 `BenchmarkTranscriptWindow100k < 4ms` 把一条性能上限做成被测断言（本地先验 `:92`），示范"把性能门槛写进可执行测试"的方法。
- **grok-build**：其 `benchmarks/` 与 `xai-grok-pager-pty-harness` 提供了 Rust 侧测量启动/PTY 的脚手架（`refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/lib.rs:1`）；pi 的 `vitest.bench.config.ts` 表明其为 bench 维护独立配置。可作为"如何在同一 harness 里同时跑多目标"的工程参照。

小结：`docs/005` 已给出方案骨架与指标清单，pi-go（本地先验）补足了"独立门禁 + Maxrss + 记录趋势而非硬卡绝对毫秒"的落地经验。wonderful 把它们落成 `scripts/bench.sh` + 结构化结果文件，并强制 scorecard 引用。

## 3. wonderful 的 SOTA 设计

- 统一场景：一组 `benchmarks/scenarios/*.json`（单轮问答、10 工具调用、50 回合长会话、8 并发子代理），每目标用同一输入脚本。
- 目标适配器：`wf`（release 静态二进制）、`grok-build`（源码构建或发布二进制）、`pi`、`claude`、`codex`——每个用其 headless 入口（grok `-p --output-format json`、pi `-p / rpc`、其它按可用）。缺失目标记为 `skipped` 而非失败。
- 指标采集：进程 wall-clock 冷启动（spawn→首字节）、TTFT（请求到首 token）、token 开销（system prompt + tool schema token 数，用 provider 记账）、50 回合峰值 RSS（`getrusage`/`maxrss`）、并发退化（1→N 子代理时 p95 延迟倍率）。
- 结果 schema：`benchmarks/results/<date>-<sha>.json` 含 `git_sha`、`host{os,cpu,mem,go_version}`、每 `target × scenario × metric` 的数值与单位、`skipped` 原因；同一 sha 可在不同机器复跑并保留多份。
- scorecard 联动：D5 的 beats 行格式 `…（见 benchmarks/results/<file>.json）`；缺文件即 CI 失败。
- 相对参考更强：参考均未公开发布统一对比；wonderful 要求"结论必须指向结果文件 + 机器信息"，把"更快"从营销词变成可复算数据。

## 4. 接口与契约

```sh
# scripts/bench.sh [--targets wf,grok,pi,claude,codex] [--scenario all]
#   产出 benchmarks/results/<YYYY-MM-DD>-<sha>.json
```

```json
{
  "date": "2026-12-20",
  "git_sha": "abc1234",
  "host": {"os": "macOS 15", "cpu": "Apple M3", "mem_gb": 24, "go_version": "go1.27"},
  "targets": {
    "wf":     {"cold_start_ms": 42, "ttft_overhead_ms": 12, "token_overhead": 1800,
               "peak_rss_50turn_mb": 88, "concurrency_deg2x_at": 9},
    "grok":   {"cold_start_ms": 71, "...": "..."},
    "pi":     {"skipped": "pi binary not built"}
  },
  "scenarios": ["qa", "tools10", "long50", "concurrent8"]
}
```

不变量：结果文件必须含 `git_sha` 与 `host`；`skipped` 目标必须写明原因；scorecard 的每条 D5 beat 必须能解析到一个存在的 results 文件。

## 5. 验证方法

对结果 schema 做校验（必填字段齐全）；对 scorecard 做"引用完整性"检查（每个 `benchmarks/results/*.json` 引用存在）；在 CI 上跑一次 `wf` 自比（同机两次）断言冷启动/TTFT 在宽松上限内且结果稳定；对比目标缺失时记为 skipped 并断言不使脚本失败。绝对毫秒只做宽松上限与趋势记录（对齐本地先验的 CI 经验）。

## 6. 测试方案

- L1 schema：`bench_result_schema_valid`、`bench_result_has_host_info`。
- L4 构建/执行 e2e：`bench_wf_cold_start_under_100ms`（宽松上限）、`bench_wf_ttft_overhead_under_30ms`、`bench_token_overhead_measured`、`bench_peak_rss_50turns`、`bench_concurrency_degradation`。
- L2 联动：`bench_scorecard_beats_rows_cite_results`、`bench_missing_target_marks_skipped`。
- L8 定时：nightly 与 release 触发全量对比。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1002-1 | `scripts/bench.sh` 对 `wf` 与至少一个真实参考跑同一脚本场景并产出结果 | `TestRunWithEchoBinary`、`scripts/bench.sh` | ✅ |
| AC-1002-2 | 结果文件含 `git_sha`、`host`（os/cpu/mem/go_version）与各指标数值/单位 | `TestResultValidate` | ✅ |
| AC-1002-3 | `wf` 冷启动 < 100 ms、TTFT overhead < 30 ms（宽松上限，记录趋势） | `TestRunWithEchoBinary` + `benchmarks/results/2026-12-20-253d4e3.json`（4.18 ms / 0.10 ms） | ✅ |
| AC-1002-4 | 采集 50 回合峰值 RSS 与并发退化点（1→N 子代理 p95 倍率）；D5.4 的 RSS ≤ 参考值仍需参考 harness 二进制（用户已排除 claude/codex/pi-go 二进制，见 BF-D5.4） | `bench::test_peak_rss_and_concurrency`、`TestFiftyTurnMemoryBound`、`benchmarks/results/2026-12-21-p95.json` | ⬜ |
| AC-1002-5 | scorecard 每条 D5 beat 都引用一个存在的 `benchmarks/results/*.json`（D5.4 参考数缺失，见 BF-1002-05） | `bench::test_scorecard_beats_cite_results` | ⬜ |
| AC-1002-6 | 目标不可用时记 `skipped`+原因，不使脚本失败 | `TestRunWithEchoBinary`（缺失目标记 `skipped`） | ✅ |
| AC-1002-7 | 每次发布附带可复现基准结果并公开发布（工具链已就绪，公开发布需人工确认，见 BF-D9.5） | `scripts/release.sh`、`benchmarks/results/2026-12-27-7642b15.json` | ⬜ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D5（Performance & resources）与评分规则（`:124`）。四家参考均未公开"同场景、同机器、可复算"的横向对比；wonderful 要求每条性能主张都指向带机器信息的结果文件，并由 CI 校验引用完整性。这让 D5 从"我说我快"变成"任何人都能复算我快多少"，是唯一把基准做成发布门禁且反哺 scorecard 的实现。

## 9. 溯源

- `docs/005-testing-and-verification.md:76` — `scripts/bench.sh` 对 wf/grok/pi/claude/codex 跑同一场景。
- `docs/005-testing-and-verification.md:80` — 指标清单（冷启动/TTFT/token/recall/并发/RSS）。
- `docs/005-testing-and-verification.md:82` — 结果存 `benchmarks/results/<date>-<sha>.json` 并附机器描述。
- `docs/006-sota-scorecard.md:67` — D5.1 冷启动 < 100 ms 等门槛。
- `docs/006-sota-scorecard.md:70` — D5.4 50 回合峰值 RSS。
- `docs/006-sota-scorecard.md:124` — beats 须由 `benchmarks/results/*.json` 背书。
- `~/Code/pi-go/docs/11-e2e-testing.md:23`（本地先验）— 独立 bench 门禁、`Maxrss`、记录趋势而非硬卡绝对毫秒。
- `~/Code/pi-go/docs/16-sota-acceptance.md:92`（本地先验）— 把性能上限做成被测断言（`BenchmarkTranscriptWindow100k`）。
- `refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/lib.rs:1` — Rust 侧启动/PTY 测量脚手架。

## 10. 风险与回滚

- 风险：跨机绝对毫秒不可比，导致"beats"结论被质疑。缓解：结果文件带完整机器信息，scorecard 引用同机对比或明确标注跨机；绝对指标仅用宽松上限，趋势与相对倍率为准（对齐本地先验的 CI 经验）。
- 风险：参考目标（claude/codex）不可脚本化或被限流。缓解：`skipped` + 原因，不阻塞；能跑的目标即可构成对比矩阵。
- 进度（2026-12-20）：`scripts/bench.sh` + `cmd/wfbench` 已落地；结果 `benchmarks/results/2026-12-20-253d4e3.json`；wf cold_start=4.18ms / TTFT overhead=0.10ms，grok=7.23ms（同机同 `--version` 场景）。AC-01/02/03/06 ✅；AC-04（50 回合 RSS/并发）等 0102/0401，AC-05（D5 beats 引用）待补。
- 回滚：`bench` 是 CI/发布工具，不影响运行时；某指标若长期不稳定，降级为"记录不门禁"并开 issue 修场景。后续项：把压缩 retained-fact recall 的脚本化打分（`docs/005:80`）接入，覆盖 D1.4/D3.4 的量化对比。
