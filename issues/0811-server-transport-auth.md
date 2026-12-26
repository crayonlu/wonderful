# 0811 — server.transport: Unix socket 传输、单实例锁与连接鉴权

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0811 |
| 插件 id | `server.transport` |
| 插件类型 (PluginKind) | Server IPC Transport & Lifecycle Lock |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0803 |
| blocks | 0818 |
| labels | `type:plugin`, `area:server`, `priority:P0` |
| 复用 (reuse) | 标准库 `net`（`net.Listen('unix', ...)`）、`syscall.Flock`、`os.Chmod`；Linux `SO_PEERCRED` / macOS `LOCAL_PEERCRED` 用 `syscall` 系统调用，不引外部库 |

## 1. 背景与目标

server 跑在常驻进程里，监听本地 socket 并持有执行工具与读写凭据的能力。这带来三类必须解决的运维与安全问题：
(1) 两个 server 同时启动抢占同一个 socket，旧 socket 文件残留导致客户端连不上；
(2) 同机其他用户（或另一个不可信进程）连上 socket 驱动 agent 执行任意 shell；
(3) 多路 JSON-RPC 消息在流上粘包/半包。本 issue 把 Unix socket 传输、单实例 flock、权限与对端身份验证做成默认安全实现。

## 2. 参考实现剖析

- **grok-build**：leader 单实例靠 OS 文件锁 `flock` 实现，代码注释明确「single-leader invariant: a racing would-be leader that loses the flock must not touch the socket」
  （`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/lock.rs:106` 与 `:648`）；锁失败时区分正常竞争（`AcquireInProgress`）与卡死（同文件 `:595`）。
  socket 与锁路径支持按 workspace URL 哈希推导槽位（`mod.rs` `lock` 导出），默认 socket 在 `~/.grok/leader.sock`（`mod.rs:36` 架构图）。握手带 `ClientCapabilities` 与 `LEADER_PROTOCOL_VERSION`
  （`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:174`、`:179`）。
- **pi**：`rpc` 模式主要走 stdio 管道（`refs/pi/packages/coding-agent/src/modes/rpc/jsonl.ts:1`），stdin/stdout 天然属于父进程，没有多机/跨用户 socket 暴露面，但也因此无法多客户端共享同一后台 agent。
- **claude-code-analysis**：CLI 本地启动模型以进程为隔离单元，远端 MCP 通过 stdio 管道隔离。
- **deepseek-harness**：SDK server 明确传输边界与通知顺序（`refs/deepseek-harness/packages/sdk/protocol/README.md:63`），但默认不解决多客户端 socket 身份验证。

小结：多客户端共享 agent 必须用 socket；安全基线是「0700 目录 + 0600 socket + 同 UID 对端凭据校验 + flock 单实例 + 首帧协议握手」五件套。

## 3. wonderful 的 SOTA 设计

1. **socket 与锁布局**：默认目录 `$WF_HOME/server`（或 `~/.wonderful/server`），权限 `0700`；锁文件 `server.lock`、socket `server.sock`、能力元数据 `server.json`（含 `pid`、`serverProtocolVersion`、`binaryVersion`、`startedAt`）。
   支持环境变量 `WF_SERVER_SOCKET` 覆盖路径（测试隔离用）。
2. **flock 单实例与陈旧文件清理**：server 启动先对 `server.lock` 做排他非阻塞 `flock`；拿不到锁说明已有活跃实例 → 若 socket 可连通且握手成功则**直接退出或转为客户端 attach（按命令模式）**，绝不删除正被使用的 socket（严格对齐 Grok `lock.rs:648` 不变量）。
   拿到 flock 后，才检查并清理「残留的不可连接陈旧 socket 文件」，绑定 socket 后 `Chmod(0600)`。
3. **连接鉴权（双保险）**：每个新连接 accept 后读取对端进程 UID（Linux `SO_PEERCRED`、macOS `LOCAL_PEERCRED`），若对端 UID ≠ server 进程 UID → 立即关闭（不返回任何会话信息）。
   同时首帧必须是 `hello` / `initialize`：客户端需在 `_meta["com.wonderful/auth"]` 提供从 0600 权限 `auth-token` 文件读取的随机 token（`crypto/rand` 生成 32 字节），token 不匹配返回标准错误 `-32001` 并关闭连接。
4. **首帧握手与多路复用**：`initialize` 响应中返回 `protocolVersion`、`agentCapabilities`（含 `_meta["com.wonderful/server"]` 能力位，如 `multiClient`、`roster`、`eventSeq`）。
   传输帧编码严格遵循 0803 的长度前缀（或 `--stdio` NDJSON），单连接读写各一个 goroutine（写端单 writer goroutine + 队列，杜绝多 goroutine 交错写字节流）。

## 4. 接口与契约

```go
type ServerInfo struct {
    PID                  int    `json:"pid"`
    SocketPath           string `json:"socket_path"`
    ServerProtocolVersion int   `json:"server_protocol_version"`
    BinaryVersion        string `json:"binary_version"`
}
// 启动顺序：MkdirAll(0700) -> flock(LOCK_EX|LOCK_NB) -> 清理陈旧 socket -> Listen("unix") -> Chmod(0600)
//          -> 写 auth-token(0600) 与 server.json(0600)
```

不变量：(1) 无 flock 进程从不创建/删除/重连 bind 同一个 socket 路径；(2) socket 权限恒为 `0600`，父目录 `0700`；
(3) 跨 UID 连接或未在超时（5s）内完成 token 握手的连接被关闭且不能执行任何 op；(4) server 退出释放 flock 并删除自己创建的 socket 文件。

## 5. 验证方法

1. 权限与鉴权测试：检查目录/socket/token 权限位精确为 0700/0600；错误 token 连接调 `_com.wonderful/roster/list` 收到拒绝且 socket 关闭。
2. 单实例并发竞争测试：同时启动 10 个 server 实例指向同一 socket 目录，断言只有 1 个进入监听态，其余 9 个检测 flock 失败后不破坏 socket 文件（已有客户端请求仍成功）。
3. 陈旧 socket 测试：预先放一个假的 socket 文件（无监听），server 正常启动并绑定成功。
4. 多路复用写帧测试：10 个 goroutine 并发通过 `FrameWriter` 发不同大小消息，对端逐帧解析 JSON 成功（验证写串行无字节交错）。

## 6. 测试方案

- **L1 单测**：`TestSocketPermissionsAre0700And0600`、`TestTokenHandshakeRejectsInvalidToken`。
- **L4 进程级集成**：`TestSingleLeaderFlockNeverTouchesSocket`、`TestStaleSocketCleanedOnStartup`、`TestConcurrentFrameWritesNeverInterleave`。
- **L6 故障注入**：`TestServerCrashLeavesStaleLockRecoverable`（SIGKILL 子进程后新实例获取 flock 启动）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0811-1 | 父目录 0700、socket 0600、auth-token 0600，权限位错误即测试失败 | `TestSocketPermissionsAre0700And0600` | ⬜ |
| AC-0811-2 | 错误 token / 超时未握手连接被拒绝并关闭，正常 token 连接握手成功 | `TestTokenHandshakeRejectsInvalidToken` | ⬜ |
| AC-0811-3 | 10 个并发实例抢同一 socket 时 flock 失败者不触碰 socket，已有会话服务不中断 | `TestSingleLeaderFlockNeverTouchesSocket` | ⬜ |
| AC-0811-4 | 残留不可连接的 socket 文件在持锁后被安全清理；并发写帧无字节交错 | `TestStaleSocketCleanedOnStartup`、`TestConcurrentFrameWritesNeverInterleave` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok leader | wonderful（本 issue） |
|---|---|---|
| 单实例 | flock 失败不动 socket（`lock.rs:648`） | 复用同样严格不变量并加 10 进程并发验证 |
| 鉴权 | 依赖 socket 路径权限与握手能力 | 0700/0600 + peer UID 校验 + 0600 token 双重防护 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/lock.rs:106` — flock 单 leader 锁管理。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/lock.rs:648` — 锁失败者不得触碰 socket 的不变量。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/mod.rs:36` — leader.sock 默认路径示意。
- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:174` — 协议版本常量握手。
- `refs/pi/packages/coding-agent/src/modes/rpc/jsonl.ts:1` — pi stdio JSONL 传输对比。
- POSIX `flock(2)` / `unix(7)`（系统手册，`SO_PEERCRED` 为 Linux 标准接口；macOS `LOCAL_PEERCRED` 已在代码注释标注 `[unverified]` 具体常量名，实现时以 `syscall`/`x/sys/unix` 编译验证）。

## 10. 风险与回滚

- 风险：macOS 与 Linux 的 peer UID 系统调用常量名不同 → 用 `golang.org/x/sys/unix` 分平台 build-tag 文件实现（`x/sys` 已在根依赖）。
- 风险：测试并行跑冲突 socket 路径 → 所有测试用 `t.TempDir()` + `WF_SERVER_SOCKET` 隔离。
- 回滚：纯新增 `server/` 内代码，不影响 `wf run`。
