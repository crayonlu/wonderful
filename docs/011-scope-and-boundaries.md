# 011 — Scope & boundaries：core + extensions，只做 headless 接口

Status: accepted · 2026-12-20

## 范围

**做（core + extensions）**
- `wf-core`：插件注册表/inventory、事件、消息模型不变量、配置、错误码。
- capability plugins：provider / session / context / memory / tools / subagent / workflow /
  schedule / hooks / sandbox / approval / mcp / telemetry / rewind / credentials …
- 非交互入口：`wf` CLI（headless）、JSON-RPC SDK、ACP 服务端、`wf.control.v1` typed op。
- 测试基座、benchmark、release 工程。

**不做（UI 设计）**
- 不做 TUI / GUI / IDE 插件 / 网页控制台 / 主题 / 键位 / 斜杠命令 / widget / 终端渲染。
- 不设计任何面向人的交互；headless 没有用户交互，控制面是 `core.control` 的 typed op（0004）。
- 未来若有需要，**UI 作为外部 plugin**：只消费 `wf.event.v1` 事件流 + `wf.control.v1` 控制接口，
  不进入本仓库的 core、不参与 SOTA 门禁。

## 边界的定义

本仓库对外的**唯一**两个契约面：
1. `wf.event.v1`（事件流 / headless 输出，见 0701）。
2. `wf.control.v1`（typed operations，见 0004）。

任何 UI（第三方 plugin、IDE 扩展、Web）只能通过这两个面接入；它不能 import 引擎内部，也不能定义语义。

## 既有 UI 条目的处理

- `issues/deferred/0801-ui-tui.md`、`issues/deferred/0802-ui-commands.md` 已移出 core backlog
  （状态 deferred，不计入 `docs/006` 门禁），仅保留为**未来 UI plugin**的参考设计。
- 历史：我们前一轮（2026-12-20）曾写过 slash 命令的完整目录（对 grok/pi 命令面的调研），已归档在那里。
- 任何新 UI 相关设计，先按 `docs/004` 提新的、独立于本仓库的 plugin issue。

## 为什么

1. 用户明确：本阶段只做 core + 拓展，不做任何 UI 设计。
2. headless-first 的架构里 UI 是消费者（`docs/adr/0003`）：把 UI 隔离到仓库外，核心才不被交互语义污染
   （slash 语法、主题、键位都不是引擎概念）。
3. 少一个 UI＝少一堆无法自动验证的 SOTA 判据；质量门槛集中在可测的 headless 契约。
