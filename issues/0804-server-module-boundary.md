# 0804 — server.arch: Server 与 TUI 模块边界与依赖图门禁

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0804 |
| 插件 id | `server.arch` |
| 插件类型 (PluginKind) | Architecture Gate (module & dependency boundary) |
| 里程碑 | M7 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | — |
| blocks | 0805, 0811, 0819, 0833 |
| labels | `type:meta`, `area:server`, `priority:P0` |
| 复用 (reuse) | Go 原生 module 机制（独立 `go.mod`）+ `go list -deps -json` 静态依赖图检查；不引入新工具 |

## 1. 背景与目标

用户要求 TUI 是独立 module，未来 GUI 与 TUI 平行，UI 层和 server 尽可能解耦、UI 不影响 server；
而仓库此前的约束是「本仓库不含 UI」。若只靠人自觉，后续开发者很容易在 TUI 里顺手 import 引擎包，或 server 直接改插件内部字段。
本 issue 把「解耦」变成 `go test` 不过就过不了的机器约束，并搭好两个独立 module 的最小骨架（`server/` 与 `tui/`，各自独立 `go.mod`）。

## 2. 参考实现剖析

- **grok-build**：把 pager 拆成 `xai-grok-pager`、`xai-grok-pager-render`、`xai-grok-pager-diff` 等多个 crate，颜色集中在 `Theme` 模块
  （`refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1`），但 pager 内仍持有大量多 agent 进程内状态
  （`refs/grok-build/crates/codegen/xai-grok-pager/src/views/dashboard/mod.rs:1`）。`LeaderBridge` 把远端 leader 的 IPC 包装成统一 ACP channel（`refs/grok-build/crates/codegen/xai-grok-pager/src/acp/leader_bridge.rs:20`）。
- **pi**：TUI 框架单独成 `packages/tui`，暴露 `TUI` 接口和可替换渲染器（`refs/pi/packages/tui/README.md:7`）。
- **claude-code-analysis**：`QueryEngine` 本身无 UI 可被 SDK 直接实例化（`refs/claude-code-analysis/analysis/01-architecture-overview.md:239`），
  快速命令刻意延迟加载 React/Ink 以避免开销（同文件 `:108`），但主 REPL 仍与 React 组件深度交织。
- **deepseek-harness**：协议不携带展示卡（`refs/deepseek-harness/packages/acp/acp/README.md:175`）。

小结：同一 `go.mod` 内分包很容易发生反向 import；独立 `go.mod` 加上依赖图测试，才能让「TUI 看不到引擎」在编译期不可绕过。

## 3. wonderful 的 SOTA 设计

1. **目录与 module 布局**
   ```
   server/            # 独立 module github.com/crayonlu/wonderful/server
     go.mod           # module 指令 + go 1.27.0 + require 根模块（replace => ../）用于复用 internal 引擎
     proto/           # 公开协议类型（纯数据 struct，零引擎 import）
     cmd/wf-server/   # 守护进程入口（≤200 行）
   tui/               # 独立 module github.com/crayonlu/wonderful/tui
     go.mod           # 完全不 require 根模块！只 require bubbletea/lipgloss 等公开三方库
     cmd/wf-tui/      # TUI 入口（≤200 行）
     tests/           # 测试集中目录（AGENTS.md 3a 风格）
   ```
   关键决策：`tui/go.mod` **不包含** 对根模块或 server module 的 `require` 与 `replace`！因此即便开发者想 import
   `github.com/crayonlu/wonderful/internal/...` 或 server 代码，在 `tui` module 内**根本编译不过**（编译期物理阻断）。
2. **协议 DTO 共享**：`specs/server/*.schema.json`（0803）为唯一真源；`tui` 内定义同构 DTO，测试用根仓 `specs/server/` 中的 example 做 JSON 往返与 schema 校验比对，防字段漂移。
3. **Server 导入白名单**：`server/` 非测试、非 `proto/` 代码只允许通过显式 seam 包（`internal/engineseam`，承接 0806–0809）与 `internal/wfdurable`（只读）、
   `internal/wfcontrol`、`internal/wfcore` 接触 core，禁止直接 import `internal/wfengine`、`internal/wfask`、`internal/wfapproval`、`internal/wfplan` 实现包。
   静态测试 `TestServerImportsOnlySeams` 用 `go list -json -deps` 断言。
4. **Core 零反向依赖**：根 module（`cmd/wf`、`internal/`）任何非测试代码不得 import `server/` 或 `tui/`；
   `cmd/wf` 编译产物 `go version -m` 不含 bubbletea/lipgloss/glamour（测试断言，落实 ADR 0007）。

## 4. 接口与契约

```go
// 依赖门禁测试判定规则（放 server/tests 或 scripts 可调用的检查逻辑）
// 1. tui 模块内所有包：importPath 以 "github.com/crayonlu/wonderful/" 开头 → 拒绝
// 2. server 模块（非 tests 非 proto）importPath 命中禁止清单 → 拒绝：
//    internal/wfengine, internal/wfask, internal/wfapproval, internal/wfplan
// 3. 根模块非测试包：importPath 含 "/server" 或 "/tui" 子 module 路径 → 拒绝
```

不变量：`tui` 的 `go.mod` 不含指向根目录或 `server/` 的 `require`/`replace`；三个 module 各自 `go build ./...` 与 `go vet ./...` 通过；
`server/` 与 `tui/` 下所有 `.go` ≤600 行、`main.go` ≤200 行（`scripts/check-file-size.sh` 已全目录扫描，自动覆盖）。

## 5. 验证方法

1. 构造 fixture 依赖边（含 import `internal/wfengine` 的伪 TUI 边、import 根模块的伪 TUI 边），验证检查函数 100% 判违规（负向 fixture 自检）。
2. 对真实 `tui/` 跑 `go list -deps -json ./...` 解析所有包 `ImportPath`，断言零 `github.com/crayonlu/wonderful` 前缀包。
3. 解析 `tui/go.mod`（用 `golang.org/x/mod/modfile` 或文本解析 require 行）确认无根模块依赖。
4. `CGO_ENABLED=0 go build` 构建 `cmd/wf` 二进制，跑 `go version -m` 断言依赖列表不含 `bubbletea`、`lipgloss`、`glamour`。

## 6. 测试方案

- **L1 单测**：`TestBoundaryRulesClassifyEdges`、`TestBoundaryDetectorCatchesNegativeFixture`。
- **L4 构建 e2e**：`TestTuiModuleHasNoRootModuleDependency`、`TestServerImportsOnlySeams`、`TestHeadlessBinaryHasZeroUIDeps`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0804-1 | `server/` 与 `tui/` 为独立 module 且各自 `go build ./...`、`go vet ./...` 通过 | `TestTuiModuleHasNoRootModuleDependency` | ⬜ |
| AC-0804-2 | `tui` 依赖图不含任何 `github.com/crayonlu/wonderful/*` 包，`tui/go.mod` 无指向根目录的 `replace` | `TestTuiModuleHasNoRootModuleDependency` | ⬜ |
| AC-0804-3 | server 非 seam 包不直接 import 引擎内部实现包（wfengine/wfask/wfapproval/wfplan） | `TestServerImportsOnlySeams` | ⬜ |
| AC-0804-4 | 门禁对故意违规 fixture 必报违规，且 `cmd/wf` 二进制依赖不含 bubbletea/lipgloss | `TestBoundaryDetectorCatchesNegativeFixture`、`TestHeadlessBinaryHasZeroUIDeps` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | Grok pager / Claude Code | wonderful（本 issue） |
|---|---|---|
| UI 隔离 | 同进程同 crate 图，靠纪律保持分层 | `tui` 在 `go.mod` 层面无法解析根 `internal` 包，物理不可 import |
| 依赖校验 | CI 跑测试 | 额外 `go list -deps` 白名单断言 + 负向 fixture 自检 |
| headless 纯洁性 | 靠延迟加载 Ink 降低启动开销 | `cmd/wf` 编译依赖静态不含 bubbletea |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager/src/acp/leader_bridge.rs:20` — 统一 ACP channel 抽象收敛连接。
- `refs/grok-build/crates/codegen/xai-grok-pager-render/src/theme/mod.rs:1` — 渲染与颜色集中管理。
- `refs/pi/packages/tui/README.md:7` — pi 独立 `packages/tui` 与可换渲染器。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:108` — 为免 UI 开销延迟加载 Ink/React。
- `refs/claude-code-analysis/analysis/01-architecture-overview.md:239` — 无 UI 执行内核。
- `refs/deepseek-harness/packages/acp/acp/README.md:175` — 协议不含展示层语义。
- ADR 0007（`docs/adr/0007-cs-topology-and-ui-boundary.md`）。

## 10. 风险与回滚

- 风险：独立 `go.mod` 未被 CI 跑到 → CI 矩阵在 0833 强制三 module 全跑 `go build/vet/test -race`。
- 回滚：本阶段只建立空骨架与测试门禁，不删除任何 core 代码。
