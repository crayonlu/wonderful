# 0308 — tool.output: 输出整形（spill / head-tail / recall）

| 字段 | 值 |
|---|---|
| ID | 0308 |
| 插件 id | `tool.output` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | #0301 |
| blocks | #0504 |
| labels | `area:tools`, `type:plugin`, `D3.3` |

## 1. 背景与目标

任何工具输出都可能大到冲爆上下文：一次 `grep` 命中 100 万行、shell 构建日志 50MB、web 页面 2MB。没有统一整形时，每个工具各自 `truncate`，结果要么丢尾巴（错误在末尾）、要么只留尾巴（头部命令回显丢）、要么落盘文件路径不可信；ANSI 颜色码与 `\r` 进度条反复刷屏浪费 token；重复 200 遍的同一行把上下文占满；spill 文件里可能带 secret；落盘目录无限增长。本 issue 定义 `tool.output` 插件（由 #0301 的 `post_execute` 统一调用）：输出超过阈值写成 spill 文件（7 天 / 256MB 清理，文件已脱敏），模型只看到头+尾+`recall <token>` 提示+绝对路径；ANSI/进度/连续重复行去噪；`recall` 工具按 token（offset/limit 或 grep）取回。目标维度：D3.3（#0308 承接 #0301 的 `shape_plugin = "tool.output"`）。

## 2. 参考实现剖析

- **pi**：`truncate.ts` 定义双限 `2000 行` 或 `50KB` 先到先得，且“绝不返回半行”（`refs/pi/packages/coding-agent/src/core/tools/truncate.ts:4`、`refs/pi/packages/coding-agent/src/core/tools/truncate.ts:8`）。`bash-executor` 对每段输出 `sanitizeBinaryOutput(stripAnsi(rawText)).replace(/\r/g,"")`（`refs/pi/packages/coding-agent/src/core/bash-executor.ts:81`），用 `splitIncompleteAnsiSuffix` 防止跨 chunk 的转义被截断（`refs/pi/packages/coding-agent/src/core/bash-executor.ts:113`）；`OutputAccumulator` 用有界尾部缓冲 + 超限时开临时文件，`readFullOutput` 超 `maxBytes` 时取头尾各半并插 `[... N bytes omitted ...]`（`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:122`、`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:127`、`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:154`）。但**没有模型可调用的 `recall` 工具**，也没有 spill 目录的保留期清理。
- **grok-build**：server 端把所有工具输出汇总在 `CappedOutput`（按 head+1 行预算防“恰好 N vs 多一行”漂移，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/capped_output.rs:5`）；`web_fetch` 超限时写会话产物文件并给恢复提示（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:10`），`artifact.rs` 有 1GB 总预算（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/artifact.rs:10`）。有 `52` 中心化的 `DEFAULT_TOOL_OUTPUT_BYTES = 40_000`（`refs/grok-build/crates/codegen/xai-grok-tools/src/lib.rs:9`）。缺口：没有统一 `recall` 工具按 token 取回。
- **deepseek-harness**：spill 是独立 seam：`SpillStore.saveText(content)` 原样保存并返回不透明 `SpillLocator` + `retrievalHint`，存储层不做保留/预览（`refs/deepseek-harness/docs/subsystems/spill.md:5`、`refs/deepseek-harness/docs/subsystems/spill.md:90`）；`spill-policy` 以**估算 token 预算** `maxInlineTokens` 为上限（示例 12500），保留有序头尾各半，超限的中间区间省略并给 `(Omitted N bytes. Full formatted result stored at: …)` 提示，图片整块保留或省略（`refs/deepseek-harness/packages/spill/spill-policy/README.md:52`、`refs/deepseek-harness/packages/spill/spill-policy/README.md:57`、`refs/deepseek-harness/packages/spill/spill-policy/README.md:43`）。它没有 `recall` 工具，靠模型 `read`/`grep` 落盘路径。
- **claude-code-analysis**：`BashTool` 对结果做 `stripEmptyLines` 等输出清洗（`refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:51`），有 `getTaskOutputPath` 落盘供后台读取；没有 `recall` token。
- **pi-go 先验**（`~/Code/pi-go`，先验研究文档不是 refs 证据）：`docs/16-sota-acceptance.md` 的 AC-C3（`~/Code/pi-go/docs/16-sota-acceptance.md:66`）、AC-D3/TODO-07（spill 7 天/256MB clean，`~/Code/pi-go/docs/16-sota-acceptance.md:137`）、AC-H-09（`Registry.ExecuteResult` 是唯一 choke point，截断前脱敏、spill 文件已是脱敏文本，`~/Code/pi-go/docs/16-sota-acceptance.md:122`）；实现上 `defaultMaxOutputBytes = 24 * 1024`（`~/Code/pi-go/internal/tools/registry.go:22`），`truncate` 取头 1/4 字节 + 尾 3/4 字节并提示 `recall <token>`（`registry.go:403`），`spill` 以 sha256 前 8 字节为 token 写 `0600` 文件（`registry.go:426`），`recall` 工具按 `token` 取 offset/limit 或 grep（`registry.go:571`），`fallbackCompress` 做 ANSI 剥离、`\r` 进度折叠、≥3 次连续重复行折为 `×N`（`~/Code/pi-go/internal/tools/compress.go:26`），`cleanSpillDir` 删 7 天外文件并压到 256MB 以内（`~/Code/pi-go/cmd/pi-go/runtime.go:719`）。这正是本 issue 的规格来源与目标：把这一套写成 wonderful 的插件契约。

小结：pi 的最干净是“双限不切半行”与跨 chunk ANSI；grok 的 head+1 预算与 40KB 统一上限、web_fetch 落盘提示；dsh 的 token 预算与 `SpillLocator` 不透明 locator 是抽象上的亮点；只有 pi-go 先验把 `recall` 工具 + 7 天/256MB 清理 + 脱敏落盘闭环。wonderful 取四者之长并补“spill 文件 0600 + 脱敏后才落盘”“recall 取回也过整形”“清理不阻塞启动”。

## 3. wonderful 的 SOTA 设计

- 触发：输出 UTF-8 字节 > `max_inline_bytes = 24_576`（以 pi-go 为默认，可配）或行数 > `max_inline_lines = 2000`。整形在 #0301 `post_execute` 统一出口执行，任何 `Tool` 实现都绕不过（conformance 必测）。
- 去噪（在截断前，且只作用于模型可见视图；spill 文件保存的是“脱敏后的原文”，见 #0504）：`strip_ansi` 去 CSI/OSC/其他转义；`\r` 进度折叠为每行最后一段（`line.rsplit('\r').last()`，去尾部孤立 `\r`）；连续 ≥3 行完全相同（非空行）压为 `line ×N` 一行；`NUL`/控制字节替换。对 < 512 字节的小输出跳过去噪（对齐 pi-go `compress.go:28`），避免误改源代码内容。
- 视图（head-tail）：保留前 `head_bytes = max_inline_bytes / 4`（6KB）与后 `tail_bytes = 余量`（18KB），按 UTF-8 字符边界截（`cut_prefix/cut_suffix` 不回退到半个 rune），中间插入一行：
  `[+{omitted} hidden: {tool}]` 与 `[output truncated: {omitted} bytes omitted; call recall with token "{token}"; full output: {abs_path}]`。
- spill 文件：落在 `spill_dir`（默认 `$XDG_STATE_DIR/wonderful/spill` 或 `<home>/spill`），`token = hex(sha256(redacted_content)[..8])`（16 hex 字符），文件名 `<token>.txt`，权限 `0600`，目录 `0700`；spill 内容 = **脱敏后的原文**（#0504 redactor 在 #0301 出口先跑，顺序不可换）。spill 失败的降级：仍给头尾但提示 `[spill failed: {err}]`，不抛错（模型仍可看到头尾）。
- `recall` 工具（由本插件注册，`is_read_only = true`）：入参 `token`（必填）、`offset`（字节偏移，默认 0）、`limit`（字节，默认 8192、上限 64KB）、`grep`（可选正则）、`ignore_case`、`max_matches`（默认 200）。按 token 从 `spill_dir` 读回（先查内存索引再查文件），输出再经同一整形（`recall` 自身的结果也受 `max_inline_bytes` 约束，防止“取回一大块把上下文冲爆”的循环）。
- 清理：启动后台任务（不阻塞首个 turn），删除 `mtime` 超过 `retention_days = 7` 的 spill，随后按最旧优先删除直到目录总量 ≤ `spill_budget_bytes = 256MB`；删除失败忽略并记 telemetry（崩溃安全：幂等）。清理对正在被 `recall` 读取的文件不删（读时持共享锁/先 `stat` 确认 mtime）。
- 错误码：`WF3901 UnknownToken`、`WF3902 SpillWriteFailed`、`WF3903 RecallOffsetOutOfRange`、`WF3904 InvalidGrepPattern`。
- **更强点**：pi 无 `recall`、无保留期清理；dsh 无 `recall`、靠 `read`/`grep` 落盘路径；grok 有 40KB 统一上限但无 `recall`；cca 无 token 机制。wonderful 把“spill 文件已脱敏 + 7 天/256MB 清理 + `recall` 按 token 取回 + 取回自身也整形”合成一条闭环并写入 AC。

## 4. 接口与契约

```rust
pub struct SpillRef { pub token: String, pub abs_path: PathBuf, pub bytes: usize }

pub trait OutputShaper {
    /// Called once per tool result at the #0301 post_execute choke point, after redaction.
    fn shape(&self, tool: &str, redacted_text: &str, cx: &ToolCtx) -> Shaped;
    fn recall(&self, req: RecallReq, cx: &ToolCtx) -> Result<String>;
}

pub struct Shaped {
    pub model_text: String,          // 去噪 + head-tail + recall 提示（<= max_inline_bytes）
    pub spill: Option<SpillRef>,
    pub notes: Vec<ShapeNote>,       // AnsiStripped, ProgressCollapsed, DupCollapsed{n}, Spilled{omitted}
}

pub struct RecallReq {
    pub token: String, pub offset: usize, pub limit: usize,
    pub grep: Option<String>, pub ignore_case: bool, pub max_matches: usize,
}
```

```toml
[plugins.tool.output]
max_inline_bytes = 24576
head_bytes = 6144
max_inline_lines = 2000
spill_dir = ""                 # "" => $XDG_STATE_DIR/wonderful/spill
retention_days = 7
spill_budget_bytes = 268435456  # 256 MiB
recall_default_limit = 8192
recall_max_limit = 65536
denoise_min_bytes = 512
```

不变量：spill 文件内容永远是脱敏后的文本（由 #0504 保证，`tool.output` 不在脱敏前写盘）；`model_text` 字节数 ≤ `max_inline_bytes`（除非单行本身超过头预算时的明确提示）；`recall` 返回内容再经 shaping；清理不删除未过期的正在读文件。

## 5. 验证方法

L1 去噪函数（ANSI、`\r` 进度、重复行、NUL、UTF-8 边界）；L2 conformance 对每个 `impl Tool` 跑“超限输出被整形且 `notes` 正确”；L3 fake provider 脚本：工具输出 30KB → 断言模型消息含 `recall` token 且不含被省略段；随后调用 `recall` 断言取回完整段；L4 真实二进制落盘路径存在且权限 0600；L6 注入 spill 目录不可写（降级不崩）、磁盘满、`recall` 坏 token；L7 proptest 随机字节串 shaping 后模型文本 ≤ `max_inline_bytes` 且 UTF-8 有效；L8 吞吐/清理。

## 6. 测试方案

- L1：`test_shape_strip_ansi_keeps_text`、`test_shape_progress_cr_collapsed`、`test_shape_consecutive_dup_collapsed`、`test_shape_utf8_boundary_never_split_rune`。
- L2：`test_output_conformance_every_tool_shaped`、`test_shape_notes_recorded`。
- L3：`test_fake_provider_spill_then_recall_roundtrip`、`test_recall_grep_filters_lines`、`test_recall_result_reshaped`。
- L4：`test_binary_spill_file_mode_0600`、`test_binary_spill_path_is_absolute`。
- L6：`test_spill_write_failed_degrades_wf3902`、`test_recall_unknown_token_wf3901`、`test_cleanup_skips_fresh_and_locked_files`。
- L7：`proptest_shaped_text_within_budget_valid_utf8`。
- L8：`bench_shape_10mb_output`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-308-01 | 输出 > `max_inline_bytes`/`max_inline_lines` 时模型只见头尾 + `recall` token + 绝对路径，中间省略 | `test_output_conformance_every_tool_shaped`、`test_binary_spill_path_is_absolute` | ⬜ |
| AC-308-02 | spill 文件权限 0600、内容为脱敏后文本（与 #0504 顺序契约） | `test_binary_spill_file_mode_0600` | ⬜ |
| AC-308-03 | 启动后台清理删除 >7 天文件并压到 ≤256MB，不阻塞首 turn，不删正在读文件 | `test_cleanup_skips_fresh_and_locked_files` | ⬜ |
| AC-308-04 | `recall` 按 token 取回（offset/limit 或 grep），取回结果再经整形 | `test_fake_provider_spill_then_recall_roundtrip`、`test_recall_grep_filters_lines`、`test_recall_result_reshaped` | ⬜ |
| AC-308-05 | ANSI 剥离、`\r` 进度折叠、≥3 连续重复行折叠，小输出（<512B）不误改 | `test_shape_strip_ansi_keeps_text`、`test_shape_progress_cr_collapsed`、`test_shape_consecutive_dup_collapsed` | ⬜ |
| AC-308-06 | spill 失败降级为头尾+提示不抛错；坏 token 返回 `WF3901` | `test_spill_write_failed_degrades_wf3902`、`test_recall_unknown_token_wf3901` | ⬜ |
| AC-308-07 | proptest 下整形文本 ≤ `max_inline_bytes` 且为合法 UTF-8 | `proptest_shaped_text_within_budget_valid_utf8` | ⬜ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D3.3 输出整形 | pi 有头尾+临时文件但无 `recall`（`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:122`）；dsh `spill-policy` 有 token 预算与 locator 但无 `recall`（`refs/deepseek-harness/packages/spill/spill-policy/README.md:52`）；grok 有 40KB 统一上限但无 `recall`（`refs/grok-build/crates/codegen/xai-grok-tools/src/lib.rs:9`） | spill 拓扑 + `recall` token + 取回再整形闭环为 AC |
| 清理/脱敏 | pi-go 先验有 7 天/256MB 清理与脱敏落盘（`~/Code/pi-go/docs/16-sota-acceptance.md:137`、`~/Code/pi-go/docs/16-sota-acceptance.md:122`），refs 无等价 | 清理 AC + 与 #0504 顺序契约 |

## 9. 溯源

- `refs/pi/packages/coding-agent/src/core/tools/truncate.ts:4`、`refs/pi/packages/coding-agent/src/core/tools/truncate.ts:8` — 双限先到先得与不切半行。
- `refs/pi/packages/coding-agent/src/core/bash-executor.ts:81`、`refs/pi/packages/coding-agent/src/core/bash-executor.ts:113` — ANSI/CR 清洗与跨 chunk 转义。
- `refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:122`、`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:127`、`refs/pi/packages/coding-agent/src/core/tools/output-accumulator.ts:154` — 头尾省略与 `readFullOutput`。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/lib.rs:9` — 40_000 统一字节上限。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/capped_output.rs:5` — head+1 预算。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/overflow.rs:10`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/web_fetch/artifact.rs:10` — 恢复提示与 1GB 产物预算。
- `refs/deepseek-harness/docs/subsystems/spill.md:5`、`refs/deepseek-harness/docs/subsystems/spill.md:90` — 原样保存与不透明 locator。
- `refs/deepseek-harness/packages/spill/spill-policy/README.md:43`、`refs/deepseek-harness/packages/spill/spill-policy/README.md:52`、`refs/deepseek-harness/packages/spill/spill-policy/README.md:57` — token 预算、头尾、提示文案。
- `refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:51`、`refs/claude-code-analysis/src/tools/BashTool/BashTool.tsx:772` — `stripEmptyLines` 输出清洗。
- `~/Code/pi-go/docs/16-sota-acceptance.md:66`、`~/Code/pi-go/docs/16-sota-acceptance.md:122`、`~/Code/pi-go/docs/16-sota-acceptance.md:137` — 本地先验 AC-C3 / AC-H-09 / TODO-07。
- `~/Code/pi-go/internal/tools/registry.go:22`、`~/Code/pi-go/internal/tools/registry.go:403`、`~/Code/pi-go/internal/tools/registry.go:426`、`~/Code/pi-go/internal/tools/registry.go:571` — 24KB 默认、头尾截断、spill token、recall。
- `~/Code/pi-go/internal/tools/compress.go:26` — ANSI / `\r` / 重复行折叠。
- `~/Code/pi-go/cmd/pi-go/runtime.go:719` — 7 天/256MB 清理。
- [unverified] grok `web_fetch/overflow.rs` 行 175 的 `WEB_FETCH_CONTEXT_PERCENT` 具体计算方式（0.03×context）未逐行核实其边界，本 issue 仅以 `context_pct=0.03` 为可配默认，未把其计算细节当契约。

## 10. 风险与回滚

风险：去噪（尤其重复行折叠）可能改掉模型需要看到的“真的重复 200 行的日志”；用 `notes` 显式记录压缩并在 `denoise_min_bytes=512` 下保护小输出，spill 文件保存脱敏原文（可 `recall` 取回）。以 sha256 前 8 字节为 token 有碰撞概率（2^-64 级）但理论上存在；`spill` 写入前若 token 已存在且内容不同则追加 salt 重算，保证不覆盖。清理误删风险：清理只按 mtime 且跳过被持有锁的文件；关闭清理只需 `retention_days = 0` 禁用。回滚：禁用 `tool.output` 后 #0301 的 `shape_plugin` 缺失 ⇒ 工具输出不再整形，启动应显式报依赖缺失或退回内置最小 `truncate_head`（在 #0301 中定义），但 `recall` 工具消失；#0504 脱敏仍独立生效。后续项：`recall` 按行号区间取回、跨会话共享 spill 索引（session-reference 场景）。
