# 0311 — env.ssh: 远程执行（一条命令、一个工具）

| 字段 | 值 |
|---|---|
| ID | 0311 |
| 插件 id | `env.ssh` |
| 插件类型 | Tool |
| 里程碑 | M3 |
| 优先级 | P2 |
| 状态 | done |
| depends-on | 0301（tool.registry） |
| blocks | — |
| labels | `area:env`, `type:plugin`, `sota:D8.1` |

## 1. 背景与目标

`tool.shell` 只能在本机跑。需要在一台远程机器上构建/测试时，模型没有安全通道：让它自己拼 `ssh` 命令行等于把目标、端口、密钥和引号规则都交给模型。

目标：一个配置固定目标主机的 `remote_shell` 工具，命令以**单个参数**交给远端 `sh -lc`，本地 shell 不参与解释；可选远端 wrapper（bwrap/nsjail）用于在远端做隔离。

## 2. 参考实现剖析

- **pi** `packages/env`（3.8k）：`ssh.ts`、`remote-env.ts`、`daemon-commands.ts`、`connection.ts`，把“环境”抽象成可插拔后端（本地/ssh/daemon/http），文件与命令都走同一接口。
- **grok-build** `xai-computer-hub-*`：远端执行在服务端（hub）完成，客户端只发 RPC。
- 共同点：目标主机是**配置**而不是模型参数；命令必须作为整体传递，不能让本地 shell 二次解释。

## 3. wonderful 的 SOTA 设计

**一个 executor，一个工具，目标不可被模型改写。**

- `SSH.Run(ctx, command)` 调用系统 `ssh`，固定 `-o BatchMode=yes`（缺密钥立即失败，不弹提示）、`ConnectTimeout`、`StrictHostKeyChecking=accept-new`；`--` 之后是目标；远端命令是 `sh -lc '<quoted>'`。
- 有 wrapper 时变成 `<wrapper argv...> sh -lc '<quoted>'`，wrapper 以 argv 形式下发（不再是 shell 文本）。
- 进程组隔离：本地 `ssh` 放进独立进程组，超时 `kill -pgid` 并 `WaitDelay` 兜底，避免子进程握住管道导致假超时。
- 输出上限 1 MiB；非零退出是错误结果并保留退出码；超时是 `WF3102`。

**诚实的边界**：真正的文件系统/网络限制发生在**远端**，本仓不做也无法做本地强制。要隔离就把 `remote_wrapper` 配成远端的 `bwrap`/`nsjail` 前缀；`docs/012` 与 issue 都写明这一点，不声称本地已 confinement。

## 4. 接口与契约

```go
type Executor interface { Run(ctx context.Context, command string) (Result, error) }
type SSH struct { Target, Identity string; Port, ConnectSecs, MaxBytes int; Wrapper []string; SSHBinary string }
```

```toml
[plugins.options."env.ssh"]
target = "dev@build-host"
identity_file = "~/.ssh/id_ed25519"
port = 2222
connect_timeout_s = 10
remote_wrapper = ["bwrap", "--ro-bind", "/", "/", "--dev", "/dev", "--", ]
timeout_s = 120
max_output_bytes = 1048576
```

工具：`remote_shell({command, cwd?})`。

## 5. 验证方法

用 PATH 上的假 `ssh` 存根记录 argv 并回显命令——真实代码仍然按 OpenSSH 的方式启动进程，所以 argv 契约被真实执行。

- argv 含 `BatchMode=yes`、`ConnectTimeout=10`、`-p`、`-i`，目标在 `--` 之后，命令是最后一个参数。
- 命令含 `"`、`;`、`$HOME`、单引号时仍是一个 argv 条目（本地不拆分）。
- wrapper 前缀出现在 `sh -lc` 之前。
- 非零退出 → 错误结果含 `remote exit N`；超时 → `WF3102` 且进程组被杀（5 秒的 stub 在 200ms 内结束）。
- `cwd` 带空格时被单引号包裹，不能逃逸。

## 6. 测试方案

`TestSSHArgvPinsBatchModeAndTarget`、`TestCommandIsNotSplitLocally`、`TestWrapperPrefix`、`TestNonZeroExitIsError`、`TestTimeoutIsReported`、`TestCwdIsQuoted`、`TestMissingTargetIsError`、`TestOutputIncludesStdoutAndStderr`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | ssh argv 固定 BatchMode/ConnectTimeout/端口/密钥，目标在 `--` 后 | `TestSSHArgvPinsBatchModeAndTarget` | ✅ |
| AC-2 | 命令作为单个 argv 交给远端，本地不解释 | `TestCommandIsNotSplitLocally` | ✅ |
| AC-3 | 远端 wrapper 前缀以 argv 下发 | `TestWrapperPrefix` | ✅ |
| AC-4 | 非零退出是错误结果并保留退出码 | `TestNonZeroExitIsError` | ✅ |
| AC-5 | 超时被报告且进程组被杀 | `TestTimeoutIsReported` | ✅ |
| AC-6 | `cwd` 被引用，不能逃逸 | `TestCwdIsQuoted` | ✅ |
| AC-7 | 缺目标主机是明确配置错误 | `TestMissingTargetIsError` | ✅ |
| AC-8 | stdout 与 stderr 合并返回 | `TestOutputIncludesStdoutAndStderr` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | pi | grok-build | wonderful |
|---|---|---|---|
| 目标来源 | 环境配置 | hub | 配置；模型不能改 |
| 命令传递 | 结构化 argv | RPC | 单参数 `sh -lc`，无本地二次解释 |
| 超时回收 | 由实现决定 | 服务端 | 进程组 kill + WaitDelay |
| 隔离 | 环境后端 | 服务端 | 远端 wrapper（明确不在本地强制） |

## 9. 溯源

- `refs/pi/packages/env/src/{ssh,remote-env,connection,daemon-commands}.ts`
- `refs/grok-build/crates/common/xai-computer-hub-core` — 服务端执行模型（对照组）
- `internal/wfshell/tools.go` — 本地 shell 的进程组与超时做法
- `internal/wfremote/{exec,plugin}.go` — 本实现

## 10. 风险与回滚

- **远端隔离不是本地保证**：`remote_wrapper` 为空时远端拥有完整权限；文档与错误提示都说明这一点。
- **主机密钥**：`StrictHostKeyChecking=accept-new` 首次连接即信任，适合受控构建机；高安全场景应预置 `known_hosts` 并改成 `yes`。
- **回滚**：插件不在任何 preset 中，`disable = ["env.ssh"]` 或删掉配置即完全移除；没有持久化状态。
