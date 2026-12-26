# 0832 — bench.cs: Server 与 TUI 性能预算与基准证据门禁

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0832 |
| 插件 id | `bench.cs` |
| 插件类型 (PluginKind) | Benchmarks & Performance Gate |
| 里程碑 | M7 |
| 优先级 | P2 |
| 状态 | proposed |
| depends-on | 0831, 0821, 0810, 0813 |
| blocks | 0833 |
| labels | `type:meta`, `area:server`, `priority:P2` |
| 复用 (reuse) | 复用 `testing.B` 与 `benchmarks/results/*.json` 格式（`git_sha` + `host` 机器描述，沿用 1002 规则） |

## 1. 背景与目标

用户此前选择 C/S 架构 + TUI，性能是这类系统最容易在功能堆叠后悄悄劣化的维度（session 开多了变卡、打字到屏幕出字有延迟、后台 100 个 session 空转 CPU、内存爆涨）。
本 issue 为 C/S server 与 TUI 定下**明确数值预算**和可自动生成的基准证据产物，达到「SOTA-verified」而不是只声称「设计快」。

## 2. 参考实现剖析

- **grok-build**：pager 架构文档强调单行状态 key 在单帧内重算对「single-digit agent counts」足够便宜（dashboard `mod.rs` 模块布局注释中的性能说明），但这种每帧全量重建在多会话上百个时不一定扛得住。
- **pi**：`pi-tui` 把差分渲染与同步输出作为核心性能卖点（`refs/pi/packages/tui/README.md:3`、`:8`），只更新变化行来降低终端负载。
- **claude-code-analysis**：快速命令通过避免加载 Ink/React 来保持启动快（`refs/claude-code-analysis/analysis/01-architecture-overview.md:108`），证明团队把冷启动毫秒数当成硬指标。
- **deepseek-harness**：SDK 区分 prompt 排队回执与真正完成（`refs/deepseek-harness/packages/sdk/protocol/README.md:65`），性能测量必须明确测量的是哪一段（连接建立？首帧渲染？turn 完成？）。

小结：基准必须**拆开测各阶段时延**（握手耗时、attach 回放耗时、UI 单帧渲染耗时、事件吞吐与 CPU 占用），全部记录到带 `host` 描述的 JSON 文件，不在无证据时喊「快」。

## 3. wonderful 的 SOTA 设计

预算指标（数值门槛在 CI 硬件或固定基准机上校准一次后写死为 AC；首版给定合理起始预算并允许用基准产物做趋势对照）：

| 指标 | 测量定义 | 预算目标 |
|---|---|---|
| Server 本地 socket 握手 | 从 `Dial("unix")` 到收到 `initialize` 响应（不含进程拉起） | P95 < 20 ms |
| TUI connect-or-spawn 拉起 | server 未运行时 TUI 到可用首帧就绪 | < 1,500 ms（不含模型调用） |
| 100 会话 roster 扇出帧耗时 | server `BuildSnapshot`/发 100 条 roster 变更广播给 10 个订阅者的服务端 CPU 时间 | P95 < 5 ms |
| 高频流式 delta 吞吐 | fake provider 以 5,000 deltas/s 推文本，客户端收到并更新 reducer 的吞吐 | 无丢字节；UI 渲染节流 ≤ 60 FPS；延迟 < 100 ms |
| 10,000 条目视口渲染 | `RenderDetail` 在 10,000 条历史模型上的单帧耗时（缓存已热） | P95 < 5 ms / 帧 |
| 100 个 inactive + 20 个 idle 驻留 session 空载开销 | server 在 20 个 idle Runtime 无 turn 时的 CPU 占用与增量内存 | 无 turn 时 CPU 近 0（< 1% 单核）；RSS 记录基线并设不超限阈值（按实测设预算） |
| 进程崩溃恢复时延 | server SIGKILL 重启后恢复 100 个 session 到 `session/list` 可查 | < 2,000 ms |

**SOTA-verified 声明纪律**：只有上述基准测试全部达到预算且 JSON 文件提交进 `benchmarks/results/` 后，M7 相关文档才可标「SOTA-verified」；未测时只准写「SOTA-design（性能预算见 0832）」。

## 4. 接口与契约

产物 JSON 格式（沿用 `benchmarks/results/` 结构）：
```json
{
  "date": "YYYY-MM-DD", "git_sha": "...", "host": {"os":"...","cpu":"...","mem_gb":0,"go_version":"..."},
  "suite": "cs-server-tui-bench",
  "metrics": {"handshake_p95_ms": 0, "spawn_ready_ms": 0, "render_10k_p95_ms": 0, "throttle_fps_max": 0}
}
```
基准脚本 `scripts/bench-server-tui.sh`（可执行）编译三个 module 的测试二进制并写出上述文件；`check-file-size.sh` 不涉及脚本行数但脚本保持简短。

## 5. 验证方法

1. 运行 `go test -bench=. -benchtime=2s ./...`（各 module 性能包）记录耗时分布并断言不超过阈值（非严格 CI 抖动机器上用 `-benchtime=3s` 减少方差，阈值比目标留 30% 余量作为门禁、预算值作为宣传指标）。
2. 高频 delta 测试：模拟 provider 发 50,000 个 5 字节 delta，断言拼出的字符串长度恰好 `50,000 * 5`（无丢字节）且 reducer 处理速率达标。
3. 空载 CPU 测试：20 个 idle Runtime 运行 5 秒，测量进程 `rusage` CPU 时间增量，断言 CPU 时间 < 0.5s（即 < 10% 单核平均值，排除 GC 偶发开销，目标 <1%）。
4. 运行 `scripts/bench-server-tui.sh` 产出 JSON 并校验 `git_sha`/`host`/`metrics` 字段非空。

## 6. 测试方案

- **L8 Benchmark**：`BenchmarkHandshakeAndInitialize`、`BenchmarkRenderDetail10kEntries`、`BenchmarkRosterBroadcast100Sessions`。
- **L8 门禁测试**：`TestPerfBudgetsMet`（包内跑有界子基准断言阈值）、`TestHighThroughputDeltaLossless`。
- **L4 产物测试**：`TestBenchScriptProducesValidResultJSON`（检查 JSON schema/必填字段）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0832-1 | 握手 P95、10k 条目热缓存渲染耗时、roster 扇出耗时均低于预算阈值 | `BenchmarkHandshakeAndInitialize`、`BenchmarkRenderDetail10kEntries`、`TestPerfBudgetsMet` | ⬜ |
| AC-0832-2 | 高频 delta 吞吐下字节零丢失且 UI 更新节流上限生效 | `TestHighThroughputDeltaLossless` | ⬜ |
| AC-0832-3 | 空载驻留 session 无 turn 时 CPU 占用低于阈值，无忙轮询 | `TestIdleSessionsNoBusyLoop` | ⬜ |
| AC-0832-4 | `scripts/bench-server-tui.sh` 生成带 `git_sha`、`host` 与指标数值的结果 JSON | `TestBenchScriptProducesValidResultJSON` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 口头宣称快 | wonderful（本 issue） |
|---|---|---|
| 指标粒度 | 只看体感 | 拆握手/拉起/扇出/渲染/空载五段分别量化 |
| 证据格式 | 聊天截图 | 带 host/go_version/git_sha 的 JSON 提交进仓库（与 1002 规范一致） |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/mod.rs:1` — Grok 关于每帧重算行对单进程 agent 数量假设的注释背景。
- `refs/pi/packages/tui/README.md:3` — 差分渲染与同步输出目标。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:108` — 启动耗时与 UI 加载权衡。
- `docs/005-testing-and-verification.md` — 「无 `benchmarks/results/*.json` 不声称更快」规则。

## 10. 风险与回滚

- 风险：CI 共享 runner 抖动导致耗时阈值偶发失败 → CI 门禁断言宽阈值（预算的 1.5 倍）防退化，精确 P95 值由发布基准产物记录（沿用 1002 的做法）。
- 回滚：性能门禁不阻塞 core SOTA gate，仅阻塞 M7 门禁。
