# AGENTS.md — wonderful 工作区常驻约束

本文件是进入本工作区（`/Users/crayonlu/Code/wdf`）的 coding agent 的**常驻约束**。开工前先读完。
优先级：用户当前指令 > 本文件 > `docs/` 与 issue。

## 现在的状态（2026-12-20）

- **pre-development**：本仓库只有规格（docs + issues），`crates/wonderful` 是编译通过的 stub。
  用户要的是「把开发前的东西完全搭建好」——**未经用户明确批准，不写功能代码**。
- 规格在 `issues/`（45 条：43 active + 2 条 deferred）；背景在 `docs/`。
- 仓库：https://github.com/crayonlu/wonderful（private，main）。

## 开始前必须读（按顺序）

`docs/000-vision.md` → `001-design-philosophy.md` → `002-architecture.md` → `003-plugin-abi.md`
→ `004-spec-driven-development.md` → `009-engineering-standards.md` → `010-spec-tracking.md`
→ `011-scope-and-boundaries.md` → `006-sota-scorecard.md` → `issues/index.md`。
做哪条活，读哪条 issue（`issues/NNNN-*.md`）——issue 就是 spec。

## 硬约束（不遵守就不要提交）

1. **不造轮子（Reuse-first）** — 写任何模块前先搜现成库：`cargo search` / crates.io；有维护良好的库就用库，
   并写一条 `docs/adr/` 决策记录（候选、版本、license、最后更新、为何选它）。**严禁手写**
   JSON/TOML 解析、HTTP/SSE 管线、CLI 参数解析、glob/grep 搜索、diff、SQL/FTS、tokenizer、测试 harness。
   **模型适配层必须薄包装现成 SDK 库**（`async-openai` / `anthropic` / `genai` 等），禁止重写 wire 协议与 SSE 分帧。
   详见 `docs/009-engineering-standards.md`、`docs/012-library-decisions.md`。
2. **可维护** — 一个模块一件事；依赖方向：frontends → orchestration → capability plugins → `wf-core`；
   `wf-core` 不依赖任何 harness 特定 crate；库 crate 禁用 `unwrap()`/`expect()`；错误必须带 `WFxxxx` 码。
3. **文件不过大** — Rust 源文件 ≤ 400 行（硬上限 600，CI 卡）；`lib.rs` ≤ 200 行；issue 规格 ≤ 300 行；
   超限就拆模块（`scripts/check-file-size.sh` 会查）。禁止「一个文件什么都做」。
4. **范围 = core + extensions，不做任何 UI 设计** — 不写 TUI/GUI/IDE 插件/主题/键位/slash 解析；
   UI 是未来外部 plugin，只通过 `wf.event.v1` 事件流 + `wf.control.v1` 控制接口消费。`issues/deferred/` 的
   `0801`/`0802` 不参与 SOTA 门禁。详见 `docs/011-scope-and-boundaries.md`。
5. **紧跟最新规范** — 协议行为必须引官方最新文档（OpenAI / Anthropic / MCP / ACP / JSON-RPC / JSON Schema / SSE），
   记下 URL + 抓取日期；每里程碑 exit 前复核。见 `docs/010-spec-tracking.md` 与 `specs/SPEC_LOCK.json`。
   不许凭记忆写 protocol；核实不了标 `[unverified]`。
6. **模型适配层不造轮子** — 同 1：用现成 SDK 的 streaming/error/usage 类型，`Provider` 只做 <300 行薄适配；
   issue 0103 的细节是「对该库行为的验收标准」，不是「重写一遍」。
7. **pre-development = 规格先行** — 没有 issue 就不写代码；`docs/004` 是流程；每个 issue 十段式（背景/参考/
   SOTA 设计/契约/验证/测试/AC/为什么 SOTA/溯源/风险）。AC 必须可机械核对（`AC-xxxx-y | 判据 | 测试名 | ⬜`）。

## 工作流

1. 先读上面的文档与对应 issue；修改契约要同 PR 改 issue 文件。
2. 每个结论对参考实现引用 `refs/<repo>/<path>:<line>`（refs 由 `./refs/clone.sh` 拉，锁定在 `refs/LOCK.json`）；
   查不到写 `[unverified]` 并写依据。
3. 每次改动：`CHANGELOG.md` 的 `[Unreleased]` 加条目；写 ADR（若改了决策）。
4. 提交前必须跑：`cargo fmt --all --check`、`cargo clippy --all-targets --all-features -- -D warnings`、
   `cargo test --all-features`、`./scripts/check-issues.sh`、`./scripts/check-docs.sh`、`./scripts/check-file-size.sh`。
5. 不允许引入未在 `docs/012-library-decisions.md` / ADR 里记录的依赖；新增依赖要过 `cargo deny`（license 白名单：
   MIT / Apache-2.0 / BSD；无 RUSTSEC 公告；近 12 个月有维护）。

## 别做

- 不要写 TUI/GUI。不要添加 slash 命令语法到 core。不要把 `ui.*` 当 core 任务。
- 不要手写协议解析、不要复制粘贴大段代码、不要 `unwrap()`、不要放 1000 行的文件。
- 不要在用户没点头前开始实现。
