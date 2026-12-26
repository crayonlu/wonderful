# 0818 — server.daemon-lifecycle: 守护进程启停、空闲卸载与优雅升级

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0818 |
| 插件 id | `server.daemon-lifecycle` |
| 插件类型 (PluginKind) | Daemon Lifecycle & Upgrade Coordinator |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0811, 0813 |
| blocks | 0833 |
| labels | `type:plugin`, `area:server`, `priority:P1` |
| 复用 (reuse) | 标准库 `os/exec`、`os/signal`、syscall（SIGTERM/定时器）；不引外部守护进程框架 |

## 1. 背景与目标

一个常驻 session server 在长期使用中必须处理：TUI 启动时 server 还没跑（自动拉起）、僵尸进程占着锁但 socket 连不上、
长时间不用 session 白白吃掉内存、以及升级二进制时不能粗暴杀掉用户正在跑的 turn。本 issue 定义这套生命周期策略。

## 2. 参考实现剖析

- **grok-build**：leader 的单机管理非常成熟，多处常量与规则可直接借鉴：
  - `ZOMBIE_EVICT_DEADLINE = 30s`：同一个持锁 leader 超过 30 秒无法连接才被当作僵尸驱逐（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:102`）；
  - `should_evict`：只有当 leader 版本是可解析 semver 且**严格旧于**客户端版本时才驱逐，客户端永不替换比它新的 server（`mod.rs:105`–`:110`）；
  - `RelaunchForUpdate`：升级时 leader **先停止接纳新 turn，给在跑 turn 一段有限 grace period，flush session 状态后退出**，客户端重连到新二进制并恢复会话（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:388`–`:390`）；
  - 启动参数 `--relay-on-demand` 区分「外部监督的常驻 daemon（永不 reclaim）」和「按需拉起的 server」；启动等待超时 10s、轮询 100ms（`mod.rs` `SPAWN_WAIT_TIMEOUT` / `SPAWN_POLL_INTERVAL`）；
  - 重连退避有基础延迟、最大延迟与有界重试次数（`mod.rs:120`–`:125`），并用 watch `generation` 让观察者识别重连（`mod.rs:896` 注释）。
- **pi**：session 持久化在磁盘文件，进程退出不丢上下文；无内建常驻多客户端 daemon。
- **claude-code-analysis**：会话恢复依赖 session 持久化目录。
- **deepseek-harness**：`session/close` 幂等释放资源（ACP 官方规则，见 0813 引用），升级或关闭都不应丢 durable 状态。

小结：启停与升级的核心原则是**先落盘（durable flush）、再退出；永不替换更新版本的 server；僵尸判定必须区分「正在启动中」与「真死锁」**。

## 3. wonderful 的 SOTA 设计

1. **Connect-or-Spawn（按需拉起）**：客户端（`wf-tui` 或 `wf server` 连接命令）连接默认 socket 失败（ECONNREFUSED / ENOENT）时：
   - 执行 `connect_or_spawn`：先尝试获取启动锁（flock）成为「拉起者」，spawn `wf-server --socket <path>` 子进程（stdin/stdout 脱离终端，stderr 写 `~/.wonderful/server/server.log`），其余竞争者等待；
   - 在最多 10 秒（可配）内每 100ms 探测 socket 连通与 `initialize` 握手成功（server 进入「可服务」状态后关闭 ready 文件锁）；
   - 若 10 秒后仍失败，报错并附带 `server.log` 末尾 4 KB 诊断（复用有界尾部缓冲思路），不无限死等。
2. **空闲会话卸载（Idle Reap）**：server 记录每个 Runtime 的最后活跃时间（无 turn、无 pending 审批/ask、无后台 job 运行）：
   - 默认闲置超过 `idle_timeout`（如 30 分钟，配置项 `server.idle_session_timeout`）后执行优雅 `Close`（取消无内容工作、关闭插件图与 DB），session 在 roster 中从 `idle` 变为 `inactive`（`resident:false`）；
   - `pinned` 的 session 或 `idle` 不足阈值的不卸载；有后台 job 或 pending 交互的 session **绝不卸载**。
   - 进程退出模式：若为 `--relay-on-demand` 按需拉起且所有会话均 `inactive` 且无任何客户端连接持续 5 分钟，server 自动干净退出（外部监督启动的常驻 server 永不自动退出）。
3. **版本握手与优雅升级**：
   - `initialize` 返回 `serverProtocolVersion` 与 `binaryVersion`。客户端若遇到 `serverProtocolVersion` 比自身支持的**更高**或**主版本不兼容**：不自动杀 server，而是提示「server 版本更新，请重启客户端」，防止旧客户端强杀新服务。
   - 显式升级命令 `_com.wonderful/server/relaunch` `{toVersion}`：
     1. 校验 `toVersion` 严格新于当前版本（`semver` 比较或简化版本比较，非严格更新直接拒绝）；
     2. 进入 draining：新 `session/prompt` 返回明确 `server_draining` 错误，roster 状态照常可查；
     3. 给在跑 turn 最多 `drain_timeout`（默认 30s）完成，未完成的发 `session/cancel` 并 flush durable log（SQLite WAL checkpoint / close）；
     4. 广播 `server_shutting_down {reason: "update"}`，关闭监听并释放 flock 退出，由客户端重连拉起新版本并 `session/resume` 恢复。
   - 僵尸判定：仅当持锁 PID 存活但 30 秒内始终无法完成握手（且不在启动前 10 秒窗口内）才视为僵尸，且**只有版本严格更旧的新客户端**才触发清理替换；外部监督的 server（命令行无 `--relay-on-demand`）永不自动被 reclaim（沿用 Grok 标志语义）。

## 4. 接口与契约

```go
// 配置
// [server]
// idle_session_timeout = "30m"
// drain_timeout = "30s"
// auto_spawn = true

// 控制方法（扩展方法，符合 0803 规范）
// _com.wonderful/server/info     -> {pid, serverProtocolVersion, binaryVersion, activeRuntimes, draining}
// _com.wonderful/server/drain    -> 手动触发 drain（测试/运维用）
// _com.wonderful/server/relaunch -> {toVersion}，触发非破坏升级退出流程
```

不变量：(1) 非 `--relay-on-demand` 进程永不被客户端自动 reclaim/kill；(2) draining 状态 `activeTurnCount` 归零或超时前绝不释放 flock；
(3) SIGKILL 之后 durable session 可从 SQLite 恢复（依赖 0105 的 recover 能力），重启后 roster 无丢失的磁盘会话。

## 5. 验证方法

1. 自动拉起测试：临时 socket 目录下无任何进程，客户端调用 `ConnectOrSpawn` → server 自动起来、握手成功、关掉最后一个客户端后（配置短 idle）在超时内自动干净退出。
2. 优雅升级 drain 测试：启动 server 并让 session A 正在跑一个 2 秒的任务；调用 `relaunch` 到更高版本，立刻发第二个 `prompt`（断言被拒为 draining）；在 turn 完成后断言 server 先广播 `server_shutting_down` 再退出，session A 的结果已写入 durable 库，随后重连 `resume` 能读到该结果。
3. 版本保护测试：模拟 `toVersion` 比当前旧或相等 → `relaunch` 被拒绝且 server 继续正常运行。
4. SIGKILL 恢复测试：session 有持久历史后 `SIGKILL` server 进程 → 新 server 启动（flock 自动释放、陈旧 socket 清理）→ `session/list`/`resume` 恢复全部会话且历史条数一致。

## 6. 测试方案

- **L1 单测**：`TestRelaunchVersionComparisonNeverDowngrades`。
- **L4 进程 e2e**：`TestConnectOrSpawnBringsUpServerAndAutoExits`、`TestRelaunchDrainsInFlightTurnAndPersistsBeforeExit`、`TestSIGKILLServerRestartRecoversSessions`。
- **L6 故障注入**：`TestZombieLeaderRequiresStrictlyOlderVersionBeforeReclaim`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0818-1 | 无 server 时客户端 `ConnectOrSpawn` 在 10s 内拉起 server 并成功握手；按需模式空闲超时干净退出 | `TestConnectOrSpawnBringsUpServerAndAutoExits` | ⬜ |
| AC-0818-2 | 升级 drain 停止接纳新 prompt、等待在跑 turn 完成并落盘后才释放锁退出 | `TestRelaunchDrainsInFlightTurnAndPersistsBeforeExit` | ⬜ |
| AC-0818-3 | 禁止降级/平级替换；非 `--relay-on-demand` 进程永不被自动 reclaim | `TestRelaunchVersionComparisonNeverDowngrades`、`TestZombieLeaderRequiresStrictlyOlderVersionBeforeReclaim` | ⬜ |
| AC-0818-4 | server 被 SIGKILL 后重启能恢复全部 durable session 且历史不丢失 | `TestSIGKILLServerRestartRecoversSessions` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader | wonderful（本 issue） |
|---|---|---|
| 优雅升级 | RelaunchForUpdate drain + grace + flush（`protocol.rs:388`） | 同等流程并细化为可断言的事件与状态测试 |
| 安全 reclaim | 僵尸 30s 截止 + 只替换更旧版本（`mod.rs:102`、`mod.rs:110`） | 完整复用并区分外部监督与按需拉起进程 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:102` — `ZOMBIE_EVICT_DEADLINE = 30s`。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:110` — `leader < baseline` 才替换的方向性原则。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:120` — 重连退避基础参数。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:388` — `RelaunchForUpdate` 的停止接纳新 turn、grace、flush 语义。
- 本仓库：`internal/wfdurable`（崩溃恢复与提交保证，issue 0105）。

## 10. 风险与回滚

- 风险：自动拉起 server 依赖二进制路径解析 → `ConnectOrSpawn` 查找顺序：同目录 `wf-server` → PATH 中 `wf-server`；找不到则明确报错提示安装路径。
- 风险：空闲自动退出误杀只有 TUI 短暂最小化（没连 socket）的用户会话 → 只有 `pinned=false` 且无 turn/后台 job/pending 交互才卸载，且 SQLite 已持久化，重开可秒级恢复。
- 回滚：设置 `auto_spawn = false` 与 `idle_session_timeout = 0` 即退回纯手动常驻服务模式。
