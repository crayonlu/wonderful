# 0310 — tool.codemode: 模型写脚本调用工具，嵌套结果不进上下文

| 字段 | 值 |
|---|---|
| ID | 0310 |
| 插件 id | `tool.codemode` |
| 插件类型 | Tool |
| 里程碑 | M3 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | 0301（tool.registry） |
| blocks | — |
| labels | `area:tool`, `type:plugin`, `sota:D3.1`, `sota:D5.1` |

## 1. 背景与目标

多工具任务的 token 成本主要花在“每一步的工具结果都要进上下文”。一个读 10 个文件再汇总的任务，模型要发 10 次请求、读 10 份结果。代码模式（code mode）把这一步交给脚本：模型写一小段 JS，脚本里直接调用 `tools.*`，只有脚本的 `text()` 输出和 `return` 值回到对话。

目标：在纯 Go、`CGO_ENABLED=0` 的前提下提供该能力，嵌套调用仍然经过 `tool.registry`（守卫、审批、脱敏、整形全部生效）。

## 2. 参考实现剖析

- **pi** `packages/codemode`（4.3k）：QuickJS 编译到 WebAssembly，脚本是 async 函数体，暴露 `tools`/`ALL_TOOLS`/`text`/`image`/`exit`/`store`/`load`；明确**没有** timers、`fetch`、`process`、`require`；`timeoutMs`、`memoryLimitBytes` 可配；Cloudflare 变体跑在 Durable Object 里。核心价值在于“嵌套工具调用永不进入 LLM 上下文”。
- **grok-build**：没有等价能力；它的 `tool-protocol` 专注于远程工具路由（`tool_call_progress`、`follow_ups`）。
- **deepseek-harness**：无。

## 3. wonderful 的 SOTA 设计

**一个工具、一个 VM、一条出口。**

- 新增 `internal/wfcodemode`，用 `github.com/dop251/goja`（纯 Go，无 CGO）执行脚本；脚本被包成 `(function(){ ... })()`，`return` 直接可用。
- 脚本环境只有：`tools.<name>(args)`、`tools["<name>"](args)`、`tools.<dashed_name>` 别名、`ALL_TOOLS`、`text(v)`、`exit()`、`store(k,v)`、`load(k)`。没有 `fetch`/`process`/`require`/timers。
- 每次嵌套调用走 `wfcore.ToolRegistry.ExecuteBatch`，因此 **guard → 审批 → schema → 脱敏 → shaping** 与普通调用完全一致，脚本无法绕过。
- `codemode` 自身在脚本内不可见（`Deny` 内含自己），杜绝递归。
- 超时：`vm.Interrupt`（默认 60s）；输出上限 24 KiB；`exit()` 用哨兵 panic 展开并保留已有输出。
- 结果：`text()` 逐条拼接，`return` 值以 `=> <json>` 附在末尾。

## 4. 接口与契约

```go
// 模型可见工具
codemode({ code: string }) -> string

// 脚本内
tools.<name>(args)   // 同步；失败抛 Error
ALL_TOOLS            // [{name, description}]
text(value)          // 追加输出（字符串原样，其余 JSON）
exit()               // 立即成功结束，保留输出
store(k, v); load(k) // 单次调用内的键值
```

配置 `[plugins.options."tool.codemode"]`：`timeout_ms`（默认 60000）、`max_output_bytes`（默认 24576）。

`wfcore` 无新增接口：工具仍然只是 `wfcore.Tool`；嵌套调用复用 `ToolRegistry`。

## 5. 验证方法

- 引擎级：假 provider 让模型发一次 `codemode` 调用，脚本里调 10 次 `echo`。断言 provider 只被请求 2 次（一次工具轮、一次回答），第二次请求里**只有 1 个** `ItemToolResult`，且没有 `cm-*` 的嵌套结果。
- VM 级：`while(true){}` 在 150ms 超时内被中断；`tools.nope` 抛错；`exit()` 提前结束；`typeof fetch/process/require/setTimeout` 全是 `undefined`；`tools.my_tool` 别名可用。
- 递归：脚本内 `typeof tools.codemode === "undefined"`。

## 6. 测试方案

- `TestCodemodeNestedCallsStayOutOfContext`（引擎级，10 次嵌套 = 1 个工具结果）。
- `TestNestedCallsProduceOneOutput`、`TestCodemodeCannotRecurse`、`TestTimeoutInterruptsScript`、`TestNestedToolErrorSurfaces`、`TestExitStopsEarly`、`TestNoAmbientCapabilities`、`TestDashedToolAlias`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1 | 嵌套调用只产生一个工具结果，`cm-*` 不进请求 | `TestCodemodeNestedCallsStayOutOfContext` | ✅ |
| AC-2 | `text()` 与 `return` 都进入工具结果 | `TestNestedCallsProduceOneOutput` | ✅ |
| AC-3 | 脚本不能调用 `codemode` 自身 | `TestCodemodeCannotRecurse` | ✅ |
| AC-4 | 死循环被超时中断并返回 `WF3101` | `TestTimeoutInterruptsScript` | ✅ |
| AC-5 | 嵌套工具失败变成脚本错误 | `TestNestedToolErrorSurfaces` | ✅ |
| AC-6 | `exit()` 提前成功并保留输出 | `TestExitStopsEarly` | ✅ |
| AC-7 | 环境中没有 `fetch`/`process`/`require`/timers | `TestNoAmbientCapabilities` | ✅ |
| AC-8 | 带 `-` 的工具名可用标识符别名调用 | `TestDashedToolAlias` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | pi | grok-build | wonderful |
|---|---|---|---|
| 隔离方式 | QuickJS→WASM | — | 纯 Go goja，静态二进制 |
| 嵌套调用出口 | 注入的工具函数 | — | `tool.registry` 全管线（守卫/审批/脱敏/整形） |
| 超时 | `timeoutMs` | — | `vm.Interrupt` + ctx 取消 |
| 递归防护 | 工具集不含自身 | — | `Deny` 强制包含 `codemode` |

## 9. 溯源

- `refs/pi/packages/codemode/README.md` — 脚本环境、限制与结果形状。
- `refs/pi/packages/codemode/src/runtime/{vm,execution,prelude-source}.ts` — VM 与输出协议。
- `refs/grok-build/crates/common/xai-tool-protocol/src/frames.rs` — 远程工具路由（对照组）。
- `github.com/dop251/goja` — 纯 Go ECMAScript 引擎。
- `docs/012-library-decisions.md` — 依赖登记。

## 10. 风险与回滚

- **脚本 CPU**：靠 `vm.Interrupt` 超时；没有 goroutine 泄漏（执行是同步的）。
- **内存**：goja 无硬内存上限；输出与 `store` 有上限，脚本本身受 60s 超时约束。若出现真实滥用，再加 `MaxCallStackSize` 与堆采样。
- **绕过审批**：不能；嵌套调用经 `tool.registry`，`PreExecute`/guard 照常触发。
- **回滚**：从 preset 移除 `tool.codemode`（或 `disable = ["tool.codemode"]`）即完全回到逐次调用；没有持久化状态依赖。
