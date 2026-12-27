# 0833 — release.cs: Server/TUI 打包、CI 门禁与端到端交付验收剧本

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0833 |
| 插件 id | `release.cs` |
| 插件类型 (PluginKind) | Delivery Packaging & Milestone Acceptance |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | in-progress |
| depends-on | 0804, 0818, 0831, 0832 |
| blocks | — |
| labels | `type:meta`, `area:release`, `priority:P1` |
| 复用 (reuse) | 复用 `scripts/release.sh` 思路（静态编译、双构建 sha256 一致、SHA256SUMS）与已有 CI GitHub Actions；不引新打包工具 |

## 1. 背景与目标

M7 的 31 个 issue 不能各自「单测绿了就算交付」。本 issue 定义**从代码合并 → CI → 构建产物 → 安装 → 跑真实用户剧本的端到端验收**全流程标准，
并确保 headless 主线（M1–M6 核心 SOTA）不受 M7 任何影响。这是 M7 的收口门禁。

## 2. 参考实现剖析

- **grok-build**：固定工具链文件（`refs/grok-build/rust-toolchain.toml`）与统一的 PTY 场景回归（`xai-grok-pager-pty-harness` 提供专门 e2e 测试矩阵）；
  leader 生命周期和打包升级配合 `RelaunchForUpdate`（`refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:388`）。
- **pi**：单 npm 包内拆多个包（`packages/tui`、`packages/ai`、`packages/coding-agent`）分开测试，一起发布。
- **claude-code-analysis**：单一可执行入口内置懒加载子命令减少启动开销（`refs/claude-code-analysis/analysis/01-architecture-overview.md:108`）。
- **deepseek-harness**：协议文档明确验收行为（等待、通知顺序等）而不是只测内部函数。

小结：交付分三个可执行文件（或主 CLI + 子命令 bridge）并各有明确边界：
- `wf`（`cmd/wf`）：**保持纯 headless，不带任何 UI 依赖**；新增一个薄子命令 `wf server` 通过 `os/exec` 查找并 exec `wf-server`（或直接说明用户运行 `wf-server`），保证 `cmd/wf` 源码零 UI import。
- `wf-server`（`server/cmd/wf-server`）：静态 C/S 守护进程。
- `wf-tui`（`tui/cmd/wf-tui`）：静态 TUI 客户端，启动后自动 connect-or-spawn 到 server。

## 3. wonderful 的 SOTA 设计

1. **构建与打包脚本**：扩展 `scripts/release.sh` 或新增 `scripts/release-server-tui.sh`：
   - 固定参数 `CGO_ENABLED=0 GOFLAGS=-mod=readonly -trimpath -buildvcs=false` 分别进入 `server/`、`tui/` module 编译；
   - 对 `wf-server` 与 `wf-tui` 各做两次独立构建比对 sha256（可复现）；
   - 产出 `SHA256SUMS` 并复用已有 `cmd/wfsign` 做 Ed25519 签名与校验（复用 1001 已落地的签名工具）。
2. **CI 矩阵升级（`.github/workflows/ci.yml` 新增 M7 jobs）**：
   - `server` job：ubuntu-latest + macos-latest，安装 bubblewrap（Linux），步骤：`go version | grep go1.27.5` → `cd server && go build ./... && go vet ./... && go test -race ./...`。
   - `tui` job：ubuntu-latest + macos-latest，步骤：`cd tui && go build ./... && go vet ./... && go test -race ./...`（PTY 测试在 CI 真 PTY 下跑）+ `go test -fuzz=... -fuzztime=15s` 短时 fuzz 冒烟。
   - 核心 `go` job 保持原样（验证 M7 没破坏 core）。
   - `specs` job 继续跑 `check-issues.sh`、`check-docs.sh`、`check-file-size.sh`（新目录自动被 `*.go` 规则覆盖，并加一条检查 `issues/08*.md` 每个 ≤400 行由现有 `issues/*.md` 规则覆盖）。
3. **端到端交付验收剧本（写进 `tests/e2e-cs.sh` 脚本并在 CI `release` job 实跑）**：
   - **剧本 S1（多会话总控）**：起 `wf-server`（配 fake model provider 环境），TUI 客户端连接后建会话 A（目录 wsA，让它写 `a.txt` 并触发审批）和会话 B（目录 wsB）→ dashboard 上 A 显示 `needs_input`、B 显示 `idle`；批准 A → 文件写入、A 状态变为 `idle/completed`。
   - **剧本 S2（断连续跑）**：A 正在执行一个耗时任务时关闭 TUI（退出 `wf-tui` 进程，`wf-server` 仍在跑）→ 等任务完成 → 重开 `wf-tui` 进入 dashboard → A 显示 `idle`/`completed`，打开 A 能看到完整执行结果（证明 server 真正拥有会话）。
   - **剧本 S3（客户端隔离证明）**：扫描 `tui/go.mod` 与编译依赖（用 0804 测试函数）确认零 internal 依赖；`go version -m` 确认 `wf` headless 二进制零 bubbletea 依赖。
   - **剧本 S4（可复现与签名）**：两次独立编译 `wf-server`/`wf-tui` sha256 相同，签名通过 `cmd/wfsign verify` 校验。
   - **剧本 S5（核心回归）**：根 module `go test ./...` 通过（core `docs/006` SOTA 绿项不减少）。
4. **GitHub 里程碑与 Issue 同步**：所有 `0803`–`0833` 已登记在 `issues/index.md` 的 M7 表并同步到 GitHub Issues（milestone `M7 Server and UI`）；每个 issue 完成后按 `docs/004` 规则把对应 `AC-08xx-y` 改为 ✅ 并把 `状态` 改为 `done`（任何 AC 未 ✅ 时严禁标 done）。

## 4. 接口与契约

```sh
# 交付验收一键脚本
./scripts/verify-m7.sh
# 必须依次全过且退出码为 0：
# 1) 三 module go build/vet；2) 核心 lint 脚本；3) M7 单元/集成/PTY 测试；
# 4) S1–S4 端到端剧本；5) 三 module go test -race（排除外部限制时明确记录）
```

不变量：(1) `verify-m7.sh` 中任何一步非 0 立即整体失败退出（`set -euo pipefail`）；
(2) 测试使用临时 HOME、临时 `WF_SERVER_SOCKET` 与临时 `WF_SESSION_DIR`，绝不触碰用户真实的 `~/.wonderful` 会话；
(3) 验收输出末尾打印一行机器可读总结 `M7-GATE: PASS (<passed> checks)`。

## 5. 验证方法

1. 在 macOS 本机与 Linux 机器/CI 上各完整执行一次 `scripts/verify-m7.sh` 并保存完整 stdout 到验证日志。
2. 负向检查：故意在 `tui/go.mod` 临时加一条指向根模块的 require 运行依赖门禁测试，确认脚本以非 0 失败退出（测试完成后还原文件，测试代码在临时副本上执行以自动化此负向验证）。
3. `gh api repos/crayonlu/wonderful/commits/<sha>/check-runs` 确认 pushed commit 的 check-runs 全部 `success`。

## 6. 测试方案

- **L4 E2E 脚本**：`scripts/verify-m7.sh` 内含 S1–S4 场景执行与断言。
- **L4 负向测试**：`TestVerifyM7ScriptFailsWhenBoundaryBroken`（在临时目录副本中改坏依赖，断言脚本退出非 0）。
- **L4 清洁环境测试**：`TestVerifyM7ScriptUsesIsolatedHome`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0833-1 | `wf-server`、`wf-tui` 静态构建通过，两次独立编译 sha256 一致且签名可 verify | `scripts/release-server-tui.sh`（经 `TestM7ArtifactsReproducibleAndSigned`） | ✅ |
| AC-0833-2 | S1 多会话审批、S2 关窗任务照跑并恢复现场、S3 模块边界零违反三个端到端剧本全部通过 | `scripts/verify-m7.sh` 内 S1–S3 断言（包装测试 `TestE2EScriptsS1ToS3`） | ✅ |
| AC-0833-3 | `cmd/wf` headless 二进制依赖不含 UI 库，core 原测试套件全部保持通过 | `TestHeadlessStillZeroUIAndCoreGreen` | ✅ |
| AC-0833-4 | `verify-m7.sh` 在边界被故意破坏时退出非 0，且全过程不读写真实 `~/.wonderful` | `TestVerifyM7ScriptFailsWhenBoundaryBroken`、`TestVerifyM7ScriptUsesIsolatedHome` | ✅ |
| AC-0833-5 | CI 增加 server 与 tui 矩阵 job 并在 Linux 与 macOS 全部 `success` | `gh api` check-runs 全 `success` 记录 | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 按 issue 拼凑后人工点一下 | wonderful（本 issue） |
|---|---|---|
| 交付验收 | 各自测各的 | 一条 `verify-m7.sh` 串起协议、边界、PTY 故障、E2E 与签名 |
| 核心保护 | UI 依赖污染主二进制 | `go version -m` 静态证明 `wf` 零 UI 依赖 |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-shell/src/leader/protocol.rs:388` — 发布升级 drain 与会话恢复配合。
- `refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/scripted.rs:35` — 场景化端到端回归结构。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:108` — 避免 UI 依赖拖慢主命令的思想。
- 本仓库：`scripts/release.sh`（1001 落地的可复现 + `cmd/wfsign` 签名机制）、`.github/workflows/ci.yml`。

## 10. 风险与回滚

- 风险：macOS CI 的 PTY 环境无 TERM 信息 → `verify-m7.sh` 显式设置 `TERM=xterm-256color` 并给所有 e2e 超时上限。
- 回滚：M7 全部代码在独立 module 与脚本内，回滚不会触碰 `cmd/wf` 与 `internal/` core 行为。
