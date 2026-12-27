# 0843 — release.install-and-reliability: 一键三二进制安装 (Makefile/install.sh)、CI 零 Flake 修复与冷启动端到端验证

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0843 |
| 插件 id | `release.install-and-reliability` |
| 插件类型 (PluginKind) | Local Install & Reliability Gate |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0833, 0838, 0839, 0840 |
| blocks | — |
| labels | `type:meta`, `area:release`, `priority:P0` |
| 复用 (reuse) | 复用既有 3-module Go 构建与 `internal/wftestkit` FakeProvider，零新依赖 |

## 1. 背景与目标 (Problem)

目前仓库由 3 个独立 Go module（root `cmd/wf`、`server/cmd/wf-server`、`tui/cmd/wf-tui`）组成，但没有一键构建/安装脚本把三个同级二进制装到同一个 `bin/` 目录，用户单独 `go build ./cmd/wf` 后运行 `wf tui` 或 `wf server` 会报找不到同级二进制。此外 `tests/wfshell/shell_test.go:142` 的 `TestStopJobKillsProcessGroup` 存在明确的文件读取竞态（`echo $! > child.pid` 刚建空文件就被 `os.ReadFile` 读到 `""` 并 `break`），已在 CI `go` job 上触发真实失败。

## 2. 参考实现剖析 (How the references do it)

- **本仓既有基础**：`scripts/release-server-tui.sh` 与 `scripts/verify-m7.sh` 已验证三模块静态编译；`internal/wfcli/{server,tui}.go` 优先查找同级目录的 `wf-server`/`wf-tui`；`tests/wfshell/shell_test.go:133` 已定位竞态根因。
- [unverified] 未 materialize `refs/`，以上均基于本仓源码与 CI 日志（commit `52c3f3d`）。

小结：补齐 `scripts/install.sh` + `Makefile`、修掉 `shell_test.go` 竞态、并加一条真实三二进制零配置冷启动端到端测试，彻底打通「clone → install → 设 key → 跑起来」最后一公里。

## 3. wonderful 的 SOTA 设计 (Design)

1. **一键安装脚本（`scripts/install.sh` + `Makefile`）**：
   - `scripts/install.sh [--prefix DIR]`（默认 `PREFIX="${PREFIX:-$HOME/.local}"`）：
     - 依次在根、`server/`、`tui/` 三个 module 编译 `wf`、`wf-server`、`wf-tui`（`CGO_ENABLED=0`）并安装到 `<prefix>/bin/`；
     - 安装后立即自检 `<prefix>/bin/wf version` 与同级三二进制可执行权限；
     - 打印清晰的一行 PATH 与快速上手提示（`export OPENAI_API_KEY=... && wf tui` 或 `wf init`）。
   - `Makefile` 提供常用开发入口：`build`、`install`、`test`、`verify-m7`、`clean`。
2. **根治 `TestStopJobKillsProcessGroup` 竞态（`tests/wfshell/shell_test.go`）**：
   - 仅当 `child > 0` 时才 `break` 出轮询循环（并加宽等待上限到 100×20ms = 2s），避免 `echo $! > child.pid` 先建空文件后写字节导致的间歇失败。
3. **三二进制真实冷启动端到端测试（`tests/wfcli/install_smoke_test.go`）**：
   - `TestInstalledThreeBinariesColdStartSmoke`：在 `t.TempDir()` 运行 `./scripts/install.sh --prefix <tmp>` 安装真实 `wf`、`wf-server`、`wf-tui`；验证三者同级存在且 `wf version` 正常；验证 `wf` 二进制零 UI 依赖；验证仅设置 `OPENAI_API_KEY=test` + `OPENAI_BASE_URL=<httptest>`（零 `config.toml`！）运行 `<tmp>/bin/wf run --prompt "hello"` 能端到端拿到假 provider 回复。

## 4. 接口与契约 (Interface & contracts)

```sh
./scripts/install.sh --prefix "$HOME/.local"
# installs: <prefix>/bin/wf, <prefix>/bin/wf-server, <prefix>/bin/wf-tui
```

不变量：(1) `install.sh` 在干净临时 prefix 下无副作用退出 0 且三二进制均具可执行权限；(2) `TestStopJobKillsProcessGroup` 连续跑 `-count=20` 零失败；(3) 零 `config.toml` 仅凭环境变量即可通过已安装的 `wf` 完成端到端对话。

## 5. 验证方法 (Verification)

- `go test -race -count=20 ./tests/wfshell/... -run TestStopJobKillsProcessGroup` 20 连跑全绿；
- `go test -race -count=1 ./tests/wfcli/... -run TestInstalledThreeBinariesColdStartSmoke` 通过；
- `./scripts/verify-m7.sh` 全 11 项通过。

## 6. 测试方案 (Test plan)

- L1/L2：`TestStopJobKillsProcessGroup`（`-count=20` 压力防回归）
- L4：`TestInstalledThreeBinariesColdStartSmoke`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0843-1 | `scripts/install.sh --prefix <dir>` 与 `Makefile` 可一键编译并同级安装 `wf`/`wf-server`/`wf-tui` | `TestInstalledThreeBinariesColdStartSmoke` | ⬜ |
| AC-0843-2 | `TestStopJobKillsProcessGroup` 修复空 PID 文件竞态后 `-count=20 -race` 100% 稳定通过 | `TestStopJobKillsProcessGroup` | ⬜ |
| AC-0843-3 | 安装后的 `wf` 在无 `config.toml` 仅设 `OPENAI_API_KEY`/`OPENAI_BASE_URL` 下端到端完成真实 turn 且 `wf` 保持零 UI 依赖 | `TestInstalledThreeBinariesColdStartSmoke` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 三模块手动逐个编 + 偶发 CI 红灯 | wonderful（本 issue） |
|---|---|---|
| 安装与可靠性 | 缺安装脚本、找不到 sibling 二进制 | 一行 `make install` 三二进制就位 + 零配置冷启动端到端机械证明 + CI 零 flake |

## 9. 溯源 (Sources & traceability)

- `tests/wfshell/shell_test.go:142` — 空 `child.pid` 竞态位置（CI commit `52c3f3d` 暴露）。
- `internal/wfcli/{server,tui}.go` — 同级目录二进制发现逻辑。
- [unverified] 未 materialize `refs/`，以上均基于本仓源码与 CI 日志。

## 10. 风险与回滚 (Risks & rollback)

- 风险：`install.sh` 在用户机器未设置 `GOTOOLCHAIN` 或 `GOPATH` 时行为异常 → 使用系统 `go` 并开启 `set -euo pipefail`，绝不修改用户已有 shell profile。
- 回滚：纯构建脚本与测试修复，零运行时侵入。
