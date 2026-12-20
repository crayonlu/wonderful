# 009 — Engineering standards（开发前约束）

Status: accepted · 2026-12-20 · 摘要见根目录 `AGENTS.md`

这份文档把「不造轮子 / 可维护 / 文件不过大 / 紧跟最新规范」写成可检查的规则。

## 1. Reuse-first（不造轮子）

**默认用现成库，自己写是例外。**

在写任何新模块之前，按顺序问：

1. `cargo search` / crates.io 上有没有维护良好的库？标准库够不够？workspace 里有没有现成的？
2. 有 → 用。在 `docs/adr/` 写一条 library ADR（模板：问题 / 候选[crate, version, license, last
   release] / 选谁 / 为什么 / 何时复核）。
3. 没有 → 才自己写。在同一个 ADR 写「为什么没有可用的」。
4. 自己写的代码优先放在薄适配层（<300 行），上游协议换库不影响内部类型。

**严禁手写**（必须用库）：JSON / TOML / schema 解析、HTTP 客户端与 SSE 分帧、CLI 参数解析、
glob/grep/目录遍历、diff、SQL/FTS 引擎、tokenizer、测试 harness、HTML→markdown。

**模型适配层（issue 0103）**：不重写 wire 协议和 SSE。用现成 SDK 的 streaming / error / usage 类型，
`Provider` 只做薄适配层。候选见 `docs/012-library-decisions.md`（`async-openai`、`anthropic`、`genai` 等）。
候选库的行为就是 0103 的验收标准；库没有的能力才补薄代码。

**依赖准入**：license ∈ {MIT, Apache-2.0, BSD}；`cargo deny check` 通过；无 RUSTSEC 公告；近 12 个月有发布；
`default-features = false` 按需启用；新依赖必须有 ADR 记录。

## 2. Maintainability（可维护）

- 一个文件一个职责；模块树对齐 `docs/002-architecture.md` 的 crate map。
- 依赖方向向内：frontends → orchestration → capability plugin → `wf-core`；`wf-core` 不依赖任何
  harness 特定 crate；capability plugin 不 import engine（只能过 `wf-core` trait/event）。
- 公共 API 必须有 doc comment；库 crate `#![deny(missing_docs)]`；`#![forbid(unsafe_code)]`（`wf-core`）。
- 错误：库代码返回 `Result<T, WFError>`；`unwrap()` / `expect()` 只允许 `unreachable!()` 且有注释理由；
  所有错误带稳定的 `WFxxxx`。
- 不得留注释掉的死代码、`TODO 以后再说`（改为 issue）、重复类型、半成品分支。
- 测试与代码同文件/相邻，测试名 = AC 验证列里的名字。
- 提交前跑 `cargo fmt --all --check`、`cargo clippy --all-targets --all-features -- -D warnings`、
  `cargo test --all-features`。

## 3. File size budget（文件不过大）

| 对象 | soft | hard（CI 失败） |
|---|---:|---:|
| Rust 源文件（`*.rs`） | 400 行 | 600 行 |
| `lib.rs` / `main.rs` | 150 行 | 200 行 |
| `docs/*.md` | 150 行 | 300 行 |
| `issues/NNNN-*.md` | 250 行 | 400 行 |

超过 soft → 拆模块（`mod x;` 新文件）；超过 hard → `scripts/check-file-size.sh` 失败。
生成文件必须在文件头写 `@generated` 并列入 `scripts/file-size-allowlist.txt`。
**禁止**：一个文件「什么都做」、1000 行的大锅文件、按行重复的模板拷贝。

## 4. 变更纪律

- 一切变更先有 issue，issue 是 spec（`docs/004-spec-driven-development.md`）。
- 契约变更：同一 PR 里改 issue 文件 + 代码 + 测试 + `CHANGELOG.md [Unreleased]`。
- 新依赖 / 新库：先写 library ADR；无 ADR 的依赖 CI 拒。
- 大改动（跨 crate、改 trait、改事件 schema）：先 ADR。
- 任何与 `docs/006` 的 SOTA 判据相关的行为都必须有 AC 和对应测试名。

## 5. 工具与落地

- `scripts/check-file-size.sh`（CI 必跑）
- `cargo deny`（`deny.toml`）
- 规则冲突时：用户指令 > AGENTS.md > ADR > docs/00x > issue > code comment。
