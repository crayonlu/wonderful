# 0303 — tool.shell: Shell 执行与后台任务

| 字段 | 值 |
|---|---|
| ID | 0303 |
| 插件 id | `tool.shell` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P0 |
| 状态 | done |
| SOTA level | SOTA-verified for D3.2 (AC-303-01..07 tests) |
| depends-on | #0301, #0502 |
| blocks | #0401 |
| labels | `area:tools`, `type:plugin`, `D3.2` |

> **Reuse-first (2026-12-20)**: 用标准库 `os/exec` + `golang.org/x/sys/unix`（进程组/信号），不手写进程管理。见 `docs/012-library-decisions.md`。

## 1. 背景与目标

shell 是 harness 里最危险、也最容易挂死的工具：前台命令跑 5 分钟把 turn 卡住；`kill` 只杀 shell 自己的 pid，子进程成为孤儿继续占端口；`subprocess` 的 pipe 被后台子进程继承导致 `wait` 永不返回；输出 100MB 把上下文冲爆；命令以 `&` 结尾和内置后台机制并存产生两套任务模型；重定向/管道下的进程组边界不清。本 issue 定义 `tool.shell` 插件：前台 60s 自动转后台并返回 job id；强制进程组 kill（先 SIGTERM，宽限后 SIGKILL，配合 `WaitDelay` 防 pipe 挂死）；显式硬超时；24KB 头尾截断+落盘；有界 job 表（满时只淘汰已完成 job，绝不丢运行中 job）；`wait_job`/`stop_job` 控制工具；`cwd`/`env` 契约。目标维度：D3.2。

## 2. 参考实现剖析

- **pi**：`bash-executor.ts` 对输出做 `sanitizeBinaryOutput(stripAnsi(rawText)).replace(/\r/g,"")`（`refs/pi/packages/coding-agent/src/core/bash-executor.ts:81`），用 `splitIncompleteAnsiSuffix` 处理跨 chunk 的截断转义序列（`refs/pi/packages/coding-agent/src/core/bash-executor.ts:113`）；内存中只保留有界尾部，超限才开临时文件，结果超过 `maxBytes` 时保留头尾各半并插入省略标记（`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:122`）；落盘文件在 ANSI/CR 剥离**之前**的原始字节上打开（`refs/pi/packages/coding-agent/src/core/bash-executor.ts:156`）。`bash` 工具 schema 是 `command` + `timeout`（秒，默认无超时），`timeout=0` 拒绝（`refs/pi/packages/coding-agent/src/core/tools/bash.ts:35`）；工具结果区分模型可见的 truncated 输出与给脚本的 `structuredContent`（`refs/pi/packages/coding-agent/src/core/tools/bash.ts:52`）。进程树清理由 `killProcessTree` 先 SIGSTOP 冻结再 SIGKILL 进程组（`refs/pi/packages/coding-agent/src/utils/shell.ts:334`、`refs/pi/packages/coding-agent/src/utils/shell.ts:341`）。缺口：**无**内置前台→后台自动提升与 job 表（`bash` 只有 `run_in_background` 之外的扩展），且 `bash-executor` 的 `killProcessTree` 是尽力而为的自述（`refs/pi/packages/coding-agent/src/utils/shell.ts:330`）。
- **grok-build**：`bash` 工具以 `block_until_ms` 为单一前台等待旋钮（默认 30s，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/editor_infra/mod.rs:6`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:157`）；前台等待到期自动转后台并返回 task id（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:453`）。超时语义：Unix 杀进程组，SIGTERM → ~1s 宽限 → SIGKILL，`setsid`/`nohup` 脱离者也一并被杀（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:1529`）；前台默认 300s、绝对上限 36,000,000ms（10h）（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:427`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:428`）；后台最长 10h（`refs/grok-build/crates/codegen/xai-grok-tools/src/computer/local/terminal.rs:46`）。输出超限截中间保头尾并附完整日志路径（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:5358`）。控制工具为 `get_task_output`/`kill_task`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/task_output/mod.rs:1`）。缺口：job 表满的淘汰策略与 job 生命周期持久化未见集中定义。
- **claude-code-analysis**：`BashTool` 有 `timeout` 默认 120s/最大 600s（`refs/claude-code-analysis/src/utils/timeouts.ts:2`、`refs/claude-code-analysis/src/utils/timeouts.ts:3`），`run_in_background` 参数与 `backgroundTaskId` 结果；assistant 模式下阻塞命令超过 15s 自动转后台，`sleep` 等命令禁止自动后台（`refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:56`、`refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:220`）。
- **deepseek-harness**：shell 是 capability seam（`ctx.shell`），`ShellExecRequest` 把 `workdir/timeoutMs` 标为可选，由 `resolve()` 填充为完整的 `ShellExecSpec`（`refs/deepseek-harness/docs/subsystems/shell.md:17`）；job 是独立的 `ctx.jobs` 子域，状态 `running/stopping/completed/killed/failed`，并发布 `job/registered`/`job/settled` 日志事件；turn 结束不代表所有 job 停止（`refs/deepseek-harness/docs/subsystems/jobs.md:18`）。
- **pi-go 先验**：24KB 上限、头 6KB+尾 18KB、`WaitDelay = 2s`、SIGTERM→SIGKILL、job 表满 64 只淘汰已完成（`~/Code/pi-go/internal/tools/registry.go:661`）；它把“运行中 job 绝不淘汰”写成 AC（`~/Code/pi-go/docs/16-sota-acceptance.md:66`）。[unverified] 24KB 头 6/尾 18 的具体数值未在 refs 找到同类实现，仅 pi-go 自述。

小结：grok 的 `block_until_ms` 自动转后台 + 进程组 SIGTERM→SIGKILL + 截中间保头尾是最完整的工程；pi 的原始字节落盘与 `OutputAccumulator` 有界内存值得复用；dsh 的 job 状态机与日志事件值得借鉴；但都没有把“job 表满只淘汰已完成”与“进程组 kill 后 pipe 不挂死”做成一等 AC。wonderful 把这两条纳入 shell conformance 套件。

## 3. wonderful 的 SOTA 设计

- 请求解析：`timeout_s`（硬超时，可选；`0` 仅允许后台）、`background bool`、`block_until_ms uint64`（前台等待，默认 `shell.foreground_budget_ms = 60_000`，`0` 立即后台）。前台等待到期**不杀**，改为后台并返回 `job id` 与 `JobBackgrounded` 事件；硬超时到期才杀进程组。模型无需写 `&`；带 `&` 结尾的命令在 `enabled_background` 下被拒绝并提示移除（对齐 grok `background_operator_validation_message`，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:1567`）。
- 进程组：子进程 `setpgid(0,0)` 成为组长；kill 序列 = `killpg(pgid, SIGTERM)` → 宽限 `grace_ms=1000` → `killpg(pgid, SIGKILL)`；使用 `exec.CommandContext` 并在 `cmd.Cancel` 中走该 kill 序列、设 `cmd.WaitDelay = 2s`（`wait_delay=2s`）：主进程退出后若 pipe 仍被后台子进程持有，超时后强制关闭 pipe 并报告“子进程仍在写”。
- 输出整形：合并 stdout+stderr 为一条流；内存有界保留尾部（`tail_ring ≤ 2×max_output`）；超过 `max_output_bytes=24_576` 时落盘到 spill 文件（7 天 / 256MB 最旧优先清理，由 #0308 的 spill store 提供），模型看到头 `head 6_144 + 尾部 + 一行省略标记 + 绝对路径`（`head 6KB / tail 18KB`）。
- job 表：`JobID` 单调序列；状态 `Running/Stopping/Done/Failed/Killed`；表超过 `max_jobs=64` 时只淘汰 `Done/Failed/Killed` 中最旧的，全是运行中则表可暂超 64（**运行中 job 永不淘汰**）。`wait_job(id, timeout_ms)` 阻塞等待并返回截断输出；`stop_job(id)` 走 kill 序列并回报 `Stopping→Killed`。
- cwd/env：`cwd` 必须解析为 #0502 沙箱根内的规范路径；`env` 只合并白名单增量，注入 `WF_*` 只读运行时事实（session id、job id）；子进程环境不继承 harness 的 secret 环境变量（由 #0504 控制点剥离）。
- 错误码：`WF3301 CommandFailed{exit_code}`、`WF3302 TimedOut{timeout_s}`、`WF3303 JobNotFound`、`WF3304 BackgroundDisabled`、`WF3305 CwdOutsideWorkspace`、`WF3306 OutputSpillFailed`。
- **更强点**：pi 无自动转后台/job 表；grok 有自动转后台与进程组但无 job 表满淘汰 AC；dsh job 状态机完整但 shell 与 job 两个 seam 分开、未见运行中不淘汰的硬约束；pi-go 有但仅自测。wonderful 把“头尾截断 + 运行中 job 不淘汰 + 进程组 kill 后不挂死”合并为同一 conformance 套件。

## 4. 接口与契约

```go
// wf-core/shell (sketch)
type ShellReq struct {
	Command      string
	Cwd          *string // nil => workspace root
	Env          map[string]string
	TimeoutS     *uint64 // 硬超时 kill
	BlockUntilMs *uint64 // 前台等待，超时转后台
	Background   bool
}

// ShellOut is sealed: Completed | Backgrounded | TimedOut.
type ShellOut interface{ isShellOut() }

type Completed struct {
	ExitCode int32
	Output   ShapedOutput
	WallMs   uint64
}

type Backgrounded struct {
	JobID  JobID
	Output ShapedOutput
}

type TimedOut struct {
	TimeoutS uint64
	Output   ShapedOutput
}

type JobHandle struct {
	ID    JobID
	PID   int32
	PGID  int32
	State JobState
}
```

```toml
[plugins.tool.shell]
max_output_bytes = 24576
head_bytes = 6144          # 头 6KB / 尾余下
foreground_budget_ms = 60000
grace_ms = 1000
wait_delay_ms = 2000
max_jobs = 64
background_cap_ms = 36000000
```

不变量：运行中 job 永不因表满被淘汰；kill 先 SIGTERM 后 SIGKILL 且只作用于自己进程组；输出超限时模型文本 ≤ `max_output_bytes` 且必含完整输出绝对路径；命令失败（非零退出）仍产出 `ToolResult`（`IsError` 按 #0301 约定）。

## 5. 验证方法

L1 截断函数（头尾比例、UTF-8 边界、空输出）；L2 conformance 断言“kill 序列只杀本组”“job 表满只淘汰完成态”；L3 fake provider 脚本：前台 `sleep 2` 配小 `foreground_budget_ms` 断言收到 `Backgrounded` 且随后 `wait_job` 成功；L4 真实二进制 + 脚本 `sh -c 'sleep 300 & exit 0'` 断言 `wall_ms` 远小于 300s（WaitDelay 生效）；L6 注入超时、子进程忽略 SIGTERM、磁盘满；L7 随机 job 创建/完成序列断言淘汰不变式；L8 吞吐。

## 6. 测试方案

- L1：`test_shell_head_tail_truncation_utf8_boundary`、`test_shell_empty_output`。
- L2：`test_shell_kill_sigterm_then_sigkill_process_group`、`test_shell_job_table_evicts_only_done`、`test_shell_running_job_never_evicted`。
- L3：`test_fake_provider_shell_auto_background_then_wait_job`、`test_shell_stop_job_marks_killed`。
- L4：`test_binary_shell_background_pipe_not_hang`、`test_binary_shell_timeout_wf3302`、`test_shell_spill_path_absolute_and_readable`。
- L6：`test_shell_ignores_sigterm_escalates_sigkill`、`test_shell_disk_full_spill_failed_wf3306`、`test_shell_cwd_outside_workspace_wf3305`。
- L7：`proptest_job_table_never_evicts_running`。
- L8：`bench_shell_stream_overhead`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-303-01 | 前台等待到期自动转后台并返回 `job_id`，命令不被杀 | `test_fake_provider_shell_auto_background_then_wait_job` | ✅ |
| AC-303-02 | kill/stop 先 SIGTERM 后 SIGKILL，只作用于子进程组 | `test_shell_kill_sigterm_then_sigkill_process_group` | ✅ |
| AC-303-03 | 背景子进程持有 pipe 时 `wait` 不挂死（`wait_delay` 生效） | `test_binary_shell_background_pipe_not_hang` | ✅ |
| AC-303-04 | 显式 `timeout_s` 到期杀进程组并返回 `WF3302` | `test_binary_shell_timeout_wf3302` | ✅ |
| AC-303-05 | 输出超 24KB 时模型只见头尾+绝对路径，落盘文件完整 | `test_shell_head_tail_truncation_utf8_boundary`、`test_shell_spill_path_absolute_and_readable` | ✅ |
| AC-303-06 | job 表满 64 只淘汰已结束 job，运行中 job 永远保留 | `test_shell_job_table_evicts_only_done`、`proptest_job_table_never_evicts_running` | ✅ |
| AC-303-07 | `cwd` 越出工作区返回 `WF3305`；无背景能力返回 `WF3304` | `test_shell_cwd_outside_workspace_wf3305` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D3.2 前台→后台 / 进程组 / 截断 | grok 自动转后台 + 进程组 SIGTERM→SIGKILL + 截中间（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:453`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:1530`）；pi 无 job 表（`refs/pi/packages/coding-agent/src/core/bash-executor.ts:141`）；cca 15s 自动后台但无淘汰表（`refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:56`） | 自动转后台 + 进程组 kill + `wait_delay` + job 淘汰不变式均有 AC |

## 9. 溯源

- `refs/pi/packages/coding-agent/src/core/bash-executor.ts:81`、`refs/pi/packages/coding-agent/src/core/bash-executor.ts:113`、`refs/pi/packages/coding-agent/src/core/bash-executor.ts:141`、`refs/pi/packages/coding-agent/src/core/bash-executor.ts:156` — 去 ANSI、跨 chunk 转义、尾部截断、原始字节落盘。
- `refs/pi/packages/coding-agent/src/core/tools/bash.ts:35`、`refs/pi/packages/coding-agent/src/core/tools/bash.ts:52` — timeout 校验与输出 schema。
- `refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:122` — 头尾各半省略。
- `refs/pi/packages/coding-agent/src/utils/shell.ts:330`、`refs/pi/packages/coding-agent/src/utils/shell.ts:334`、`refs/pi/packages/coding-agent/src/utils/shell.ts:341` — 尽力而为的进程树 kill。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/editor_infra/mod.rs:6` — 默认 `block_until_ms` 30s。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:157`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:453`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:465`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:1530`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:427`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:428`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/bash/mod.rs:5358` — 前台等待、自动转后台、`&` 拒绝、进程组 kill、超时上限、截中间。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/computer/local/terminal.rs:46` — 后台 10h。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/task_output/mod.rs:1` — 任务输出/等待工具。
- `refs/claude-code-analysis/src/utils/timeouts.ts:2`、`refs/claude-code-analysis/src/utils/timeouts.ts:3` — 默认/最大超时。
- `refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:56`、`refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:220` — 15s 自动后台与禁止列表。
- `refs/deepseek-harness/docs/subsystems/shell.md:17` — request 与 resolved spec 分离。
- `refs/deepseek-harness/docs/subsystems/jobs.md:18` — job 状态机与 `job/settled`。
- `~/Code/pi-go/internal/tools/registry.go:661`、`~/Code/pi-go/docs/16-sota-acceptance.md:66` — 本地先验（job 淘汰、WaitDelay）。
- [unverified] 24KB = 头 6KB + 尾 18KB 的具体切分仅见 pi-go 设计文档，未在 refs 找到等价实现；本 issue 采用该值作为默认并允许配置覆盖。

## 10. 风险与回滚

风险：`WaitDelay` 强制关 pipe 会丢失仍写输出的后台子进程尾部，需在结果里显式声明“子进程仍在写”；进程组 kill 在复用 pid 场景需用 pgid 且确认组长仍在。回滚：禁用 `tool.shell` 后 #0401 subagent（依赖 shell 进行 git worktree 操作）与 #0403 scheduler 的 shell 触发显式不可用；保留 `tool.fs`/`tool.search` 纯只读能力不受影响。后续项：`SIGSTOP→SIGKILL` 冻结杀（pi 风格）、后台完成后主动通知（`JobCompleted` 事件推送）。
