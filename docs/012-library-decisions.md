# 012 — Library decisions（候选与默认选型）

Status: accepted · 2026-12-20 · 规则见 `docs/009-engineering-standards.md`

> 这些是**默认候选**，不是已经 vendor 的依赖。每个模块开工前要按 docs/009 写一条 library ADR 确认
> （版本、license、last release、RUSTSEC）；版本以 `Cargo.lock` 为准，不写死在文档里。

## 原则

- 默认用现成库；自己写 = 写 ADR 说明为什么没有可用库。
- 模型层用现成 SDK：**Rust 没有 OpenAI/Anthropic 的官方 SDK**，候选是社区 crate：`async-openai`、
  `anthropic`、`genai`（多 provider）。选哪一个在 0103 的实现 ADR 里定；`Provider` 只做 <300 行薄适配，
  不手写 SSE / retry / JSON 修复 / usage 解析。
- 不得因为「库有 bug」就 fork 或重写整个协议；先 wrap，补丁走 issue。

## 选型表（领域 → 候选 befor 自己写）

| 需求 | 首选候选（crate） | 备注 |
|---|---|---|
| async runtime | `tokio` | 标配 |
| HTTP 客户端 | `reqwest` + rustls | 关闭默认 openssl |
| SSE 分帧 | `eventsource-stream`（或 SDK 自带） | 禁止手写 |
| JSON / TOML | `serde` + `serde_json` / `toml` | |
| JSON Schema | `schemars`、`jsonschema` | 生成 config/args schema |
| CLI 参数 | `clap` | |
| 错误 | `thiserror`（lib）、`anyhow`（bin） | WF 错误码自己加 |
| 日志/追踪 | `tracing`、`tracing-subscriber` | |
| 插件注册 | `inventory` | link-time inventory |
| SQLite + FTS5 | `rusqlite`（bundled 编译 FTS5） | 记忆/会话检索 |
| token 估计 | `tiktoken-rs` / `tokenizers` | 只用来估，不用于计费 |
| 搜索 | `ignore`、`globset`、`grep-searcher`、`grep-regex` | 直接用 ripgrep 生态，禁止手写 grep |
| diff | `similar`、`diffy` | |
| git | `gix`（或 git2） | shadow-git rewind / worktree |
| 文件监视 | `notify` | |
| HTML→markdown | `htmd` / `html2md` | web_fetch |
| 进程组/信号 | `tokio::process` + `nix` | |
| 测试 | `proptest`、`insta`、`assert_cmd`、`tempfile`、`wiremock` | fake provider |
| benchmark | `criterion` | |
| 正则 | `regex` | |

## 已明确「不自己写」的模块

- **模型适配层**（0103）：全部走现成 SDK / `eventsource-stream` / `serde`；Provider 只做类型归一与薄适配。
- **工具搜索**（0304）：`ignore` + `grep-searcher` + `globset`。
- **工具编辑的 diff**（0302）：`similar`。
- **memory/session FTS**（0203/0204）：`rusqlite` SQLite FTS5（不写索引）。
- **测试 harness 的 HTTP/SSE 假服务器**（0901）：`wiremock` / 手写小 server 仅作粘合。
- **benchmark**（1002）：`criterion`。

## 待定（需要 library ADR）

- 具体 OpenAI/Anthropic SDK：`async-openai` vs `anthropic` vs `genai`（0103 实现前）。
- 沙箱（0502）：`landlock` crate / macOS `sandbox-exec` 调用方式。
- 图像解码/缩放（0207）：`image` crate。
