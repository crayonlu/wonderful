# 0304 — tool.search: glob / grep / list_dir

| 字段 | 值 |
|---|---|
| ID | 0304 |
| 插件 id | `tool.search` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P1 |
| 状态 | done |
| SOTA level | SOTA-verified for D3 search (AC-304-01..06 tests) |
| depends-on | #0301 |
| blocks | — |
| labels | `area:tools`, `type:plugin`, `D3` |

> **Reuse-first (2026-12-20)**: 直接用标准库 `path/filepath.WalkDir` + `regexp` + `github.com/bmatcuk/doublestar/v4` + `github.com/sabhiram/go-gitignore`，不手写 grep/遍历。见 `docs/012-library-decisions.md`。

## 1. 背景与目标

模型探索仓库的三种基本检索——文件模式匹配（glob）、内容检索（grep + 上下文行）、目录列举（list_dir）——在多数 harness 里分别是 `find`/`fd`、`rg` 子进程和 `list_dir` 树遍历的薄包装，共同的问题是可观测的：输出不尊重 `.gitignore` 把 `node_modules`/`target` 扫进上下文；grep 没有 `-A/-B/-C` 上下文、无 `output_mode`（content vs files_with_matches vs count），结果条数被硬截断却不告诉模型；结果排序随文件系统遍历顺序抖动导致 replay 不确定；大仓库一次 list_dir 直接吐几十万行；glob 返回顺序不稳定让模型依赖“第一个匹配”。本 issue 定义 `tool.search` 插件：全部检索尊重 `.gitignore`（含嵌套 repo 边界与可配置的 `respect_gitignore` 开关）；grep 支持 `-A/-B/-C`、`-i`、`multiline`、`output_mode` 三态、`head_limit` 与每行长度上限；结果按 `(path, line)` 稳定排序；glob 路径匹配稳定；大输出走 #0308 的 shaping 与 spill。目标维度：D3。

## 2. 参考实现剖析

- **pi**：`grep` schema 含 `pattern/path/glob/ignoreCase/literal/context/limit`，`context` 默认 0（`refs/pi/packages/coding-agent/src/core/tools/grep.ts:26`、`refs/pi/packages/coding-agent/src/core/tools/grep.ts:33`）；描述明确“respects .gitignore，截断到 100 匹配或 50KB 先到先得，长行截断到 500 字符”（`refs/pi/packages/coding-agent/src/core/tools/grep.ts:93`）。实现用 `rg --context` 把上下文件作为 `context` 事件流式读回，不在 JS 里回读文件（`refs/pi/packages/coding-agent/src/core/tools/grep.ts:206`）；上限常量为 `DEFAULT_LIMIT=100`（`refs/pi/packages/coding-agent/src/core/tools/grep.ts:45`）、`GREP_MAX_LINE_LENGTH=500`（`refs/pi/packages/coding-agent/src/core/tools/truncate.ts:13`）。`find` 用 `fd --hidden` 且保留 `--no-require-git` 以尊重 gitignore（`refs/pi/packages/coding-agent/src/core/tools/find.ts:201`、`refs/pi/packages/coding-agent/src/core/tools/find.ts:203`），限制 `limit+1` 区分“恰好 N”与“多于 N”（`refs/pi/packages/coding-agent/src/core/tools/find.ts:141`）。`ls` schema 只有 `path/limit`，默认 500 条（`refs/pi/packages/coding-agent/src/core/tools/ls.ts:12`、`refs/pi/packages/coding-agent/src/core/tools/ls.ts:22`）。缺口：没有 `output_mode`，没有 `-A/-B/-C` 三档独立参数（只有对称 `context`），没有排序保证。
- **grok-build**：`grep` 覆盖最全：`-A/-B/-C` 独立、`-i`、`-C` 与 `--type`、`head_limit`（默认 200 行 / 500 条目）、`multiline`（`rg -U --multiline-dotall`）（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:62`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:81`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:90`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:99`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:116`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:137`），并接受 `output_mode`（content/files_with_matches/count，wire 兼容但 schema 隐藏，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:81`）。上限常量为内容 2000 行/默认 200、文件计数 10000（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:167`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:169`）；rg stdout 硬顶 5MB（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/capped_output.rs:15`），预算按 `effective_head_limit + 1` 防漂移（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/capped_output.rs:5`）；`GrepParams` 允许配置 `max_output_bytes`（默认 40KB）与每行 1000 字符（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:147`）。`list_dir` 按 BFS 在字符预算内展开、先 seed 深度 1 防被胖目录饿死，默认 10,000 字符（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:7`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:87`），全局条数上限 100,000（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:106`），受 `RespectGitignore` 开关控制（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:287`、`refs/grok-build/crates/codegen/xai-grok-tools/src/types/resources.rs:554`）。`xai-fuzzy-file-search` 是 `ignore` walk 喂 `nucleo` 模糊匹配并以后台线程提供 top-k，线程起不来时降级为 browse-only 而非崩溃（`refs/grok-build/crates/codegen/xai-fuzzy-file-search/src/lib.rs:3`、`refs/grok-build/crates/codegen/xai-fuzzy-file-search/src/lib.rs:175`）。`xai-gix-status` 把并发限制在 8 以适配 `RLIMIT_NPROC`（`refs/grok-build/crates/codegen/xai-gix-status/src/lib.rs:12`、`refs/grok-build/crates/codegen/xai-gix-status/src/lib.rs:20`）。缺口：没有 glob-by-filename 工具，fuzzy 搜只服务 UI。
- **claude-code-analysis**：`GrepTool` 的 schema 有 `output_mode`（content/files_with_matches/count 默认）与 `-A/-B/-C`、`-n`、`head_limit`（`refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:52`、`refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:61`、`refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:80`）；默认上限在 `refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:104` 附近。`GlobTool.ts` 存在但未见 fuzzy 文件名搜。
- **deepseek-harness**：未引用检索细节，反例证据只在其通用工具管线中（见 #0301）。
- **pi-go 先验**：`grep` 的 schema 直接声明 `output_mode`（content/files_with_matches/count）、`-A/-B/-C`、`-i/ignore_case`、`literal`、`multiline`、`head_limit`（别名 `limit`/`max_results`）、`type`，并声明“respects .gitignore”（`~/Code/pi-go/internal/tools/files.go:217`）；`glob` 描述“respects .gitignore and built-in ignores”（`~/Code/pi-go/internal/tools/files.go:144`）。这组词表与本 issue 对齐，但排序稳定性未经 refs 证据确认。

小结：grok 的 grep 参数面与预算常量最完整；cca 的 `output_mode` 是模型可读的显式三态（优于 grok 的隐藏字段）；pi 的 `fd --no-require-git` 提醒了“非 git 仓库下 gitignore 不生效”这个陷阱；grok 的 fuzzy 搜索把“线程起不来降级不崩”做成设计要点。wonderful 用同一组 schema 词表覆盖三者，并把“稳定排序”与“gitignore 尊重”作为 conformance 必测。

## 3. wonderful 的 SOTA 设计

- `grep`：`pattern`、`path`、`glob`（如 `*.rs` 任意深度 / `src/**/*.ts`）、`case_insensitive`（别名 `-i`）、`literal`、`multiline`、`before`/`after`/`context`（`-B/-A/-C` 及别名）、`output_mode`（`content|files_with_matches|count`，默认 `content` 的模型可见值）、`head_limit`（默认 200，上限 2000 内容行；files/count 默认 500，上限 10000）、`type`。每行输出截断到 `max_chars_per_line=1000`，总预算 `max_output_bytes=40_000`，超限走 #0308 spill。
- `glob`：`pattern`（doublestar）、`path`、`limit`（默认 1000）。实现纯 Go 的 ignore-aware walk（不依赖外部 `rg`/`fd` 可执行文件；bundle 与非 bundle 行为一致），命中数用 `limit+1` 判定“恰好 N/多于 N”。
- `filename_search`（fuzzy）：对文件名做 nucleo 风格的子序列打分，后台线程、带超时上限后返回当前 top-k；线程起不来时降级为串行 browse，不抛错（对齐 grok `FuzzyFileMatcherDaemon` 降级语义）。
- `list_dir`：深度 1 先 seed，再在 `max_output_chars=10_000` 预算内 BFS；全局 item 上限 100_000；受 `respect_gitignore`（默认 true）控制。
- **稳定排序**：所有检索结果先按 `(canonical_relative_path, line_or_entry_index)` 排序再截断；即同一仓库多次调用、不同文件系统遍历顺序下输出逐字节一致（replay 确定性要求，见 docs/002）。`head_limit` 在排序后应用；跨文件排序用相对路径字节序。
- **gitignore**：尊重 `.gitignore`、`.ignore`、全局 gitignore；嵌套 git 仓库边界处停止向上继承（对齐 pi `find` 的 `--no-require-git` 语义：非 git 仓库仍读 `.gitignore`）；显式传入 `path` 位于被 ignore 目录内时仍允许（与 grok grep 注释一致，`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:693`），但 `respect_gitignore=false` 必须走配置而非模型参数。
- 错误码：`WF3401 InvalidPattern`、`WF3402 PathOutsideWorkspace`、`WF3403 BackendUnavailable`（内置实现不应触发，保留给未来可选外置后端）、`WF3404 OutputSpillFailed`。
- **更强点**：pi/cca 无排序保证、grok `output_mode` 不在 schema；wonderful 以 harness 内实现的 ignore walk + 稳定排序 + `limit+1` 精确计数统一三方。

## 4. 接口与契约

```go
// wf-core/search (sketch)
type GrepReq struct {
	Pattern         string
	Path            *string
	Glob            *string
	CaseInsensitive bool
	Literal         bool
	Multiline       bool
	Before          *int
	After           *int
	Context         *int
	OutputMode      OutputMode
	HeadLimit       *int
	Type            *string
}

type OutputMode string

const (
	OutputModeContent          OutputMode = "content"
	OutputModeFilesWithMatches OutputMode = "files_with_matches"
	OutputModeCount            OutputMode = "count"
)

type SearchTool interface {
	Grep(ctx context.Context, req GrepReq, cx *ToolCtx) (GrepOut, error)
	Glob(ctx context.Context, req GlobReq, cx *ToolCtx) (GlobOut, error)
	ListDir(ctx context.Context, req ListDirReq, cx *ToolCtx) (ListDirOut, error)
	FilenameSearch(ctx context.Context, query string, limit int, cx *ToolCtx) ([]Hit, error)
}
```

```toml
[plugins.tool.search]
grep_max_content_lines = 2000
grep_default_lines = 200
grep_max_output_bytes = 40000
grep_max_chars_per_line = 1000
grep_max_stdout_bytes = 5000000
respect_gitignore = true
list_dir_max_output_chars = 10000
list_dir_max_items = 100000
glob_default_limit = 1000
fuzzy_timeout_ms = 200
```

不变量：相同仓库快照下 `grep/glob/list_dir` 结果逐字节确定；`head_limit` 截断后必有 `N more ...` 提示；`literals` 模式不解释正则元字符。

## 5. 验证方法

L1 参数解析与稳定排序；L2 conformance 断言“两次调用结果逐字节相同”“.gitignore 内文件不被默认命中”“显式 path 进 ignore 目录可命中”；L3 fake provider 脚本驱动 grep→读 shape 后输出；L4 真实二进制 in temp repo；L6 注入巨大仓库（10 万文件）断言不超预算；L7 proptest 随机文件树+ignore 规则下结果排序稳定。

## 6. 测试方案

- L1：`test_grep_output_mode_variants`、`test_grep_context_abc_lines`、`test_grep_multiline_dotall`、`test_glob_within_workspace`。
- L2：`test_search_results_stable_order_across_calls`、`test_search_respects_gitignore`、`test_search_explicit_path_in_ignored_dir`、`test_list_dir_budget_and_seed`。
- L3：`test_fake_provider_grep_head_limit_notice`。
- L4：`test_binary_grep_count_mode_stream_json`。
- L6：`test_grep_large_repo_capped_wf3404_or_spill`、`test_fuzzy_search_degraded_when_threads_unavailable`。
- L7：`proptest_search_order_stable`。
- L8：`bench_grep_100k_files`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-304-01 | grep 支持 `output_mode` 三态且 `-A/-B/-C` 独立生效 | `test_grep_output_mode_variants`、`test_grep_context_abc_lines` | ✅ |
| AC-304-02 | 默认尊重 `.gitignore`，显式 path 在 ignore 目录仍可命中 | `test_search_respects_gitignore`、`test_search_explicit_path_in_ignored_dir` | ✅ |
| AC-304-03 | 同一快照多次调用结果逐字节一致（稳定排序） | `test_search_results_stable_order_across_calls` | ✅ |
| AC-304-04 | 超过 `head_limit`/字节预算时截断并附 `N more` 提示且大输出走 shaping | `test_fake_provider_grep_head_limit_notice` | ✅ |
| AC-304-05 | list_dir 在字符预算内 BFS，先 seed 深度 1，不超 10,000 字符 | `test_list_dir_budget_and_seed` | ✅ |
| AC-304-06 | 模糊文件名搜索线程不可用时降级不崩 | `test_fuzzy_search_degraded_when_threads_unavailable` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D3 检索 | pi grep 只有对称 `context` 与 100 条上限（`refs/pi/packages/coding-agent/src/core/tools/grep.ts:33`、`refs/pi/packages/coding-agent/src/core/tools/grep.ts:45`）；cca 有 `output_mode` 但 `-A/-B/-C` 需配合 `output_mode:content`（`refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:52`）；grok 参数最全（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:62`）但结果排序靠 rg 遍历顺序 | 同一词表 + 稳定排序 + 内置 ignore walk 为 AC |

## 9. 溯源

- `refs/pi/packages/coding-agent/src/core/tools/grep.ts:26`、`refs/pi/packages/coding-agent/src/core/tools/grep.ts:33`、`refs/pi/packages/coding-agent/src/core/tools/grep.ts:45`、`refs/pi/packages/coding-agent/src/core/tools/grep.ts:93`、`refs/pi/packages/coding-agent/src/core/tools/grep.ts:206` — schema、context、limit、描述、rg 流式。
- `refs/pi/packages/coding-agent/src/core/tools/truncate.ts:13` — `GREP_MAX_LINE_LENGTH`。
- `refs/pi/packages/coding-agent/src/core/tools/find.ts:141`、`refs/pi/packages/coding-agent/src/core/tools/find.ts:201`、`refs/pi/packages/coding-agent/src/core/tools/find.ts:203` — limit+1、fd `--hidden`/`--no-require-git`。
- `refs/pi/packages/coding-agent/src/core/tools/ls.ts:12`、`refs/pi/packages/coding-agent/src/core/tools/ls.ts:22` — ls schema 与默认 500。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:62`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:81`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:90`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:99`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:116`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:137`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:147`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:167`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:169`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/mod.rs:693` — grep schema、参数、常量、显式 path。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/capped_output.rs:5`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/grep/capped_output.rs:15` — head+1 预算与 5MB stdout 硬顶。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:7`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:87`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:106`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/list_dir/mod.rs:287` — BFS 预算、10k 字符、100k 项、gitignore。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/types/resources.rs:554` — `RespectGitignore`。
- `refs/grok-build/crates/codegen/xai-fuzzy-file-search/src/lib.rs:3`、`refs/grok-build/crates/codegen/xai-fuzzy-file-search/src/lib.rs:175` — ignore+nucleo 与降级。
- `refs/grok-build/crates/codegen/xai-gix-status/src/lib.rs:12`、`refs/grok-build/crates/codegen/xai-gix-status/src/lib.rs:20` — 线程上限。
- `refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:52`、`refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:61`、`refs/claude-code-analysis/src/tools/GrepTool/GrepTool.ts:80` — output_mode 与上下文。
- `~/Code/pi-go/internal/tools/files.go:144`、`~/Code/pi-go/internal/tools/files.go:217` — 本地先验词表（非 refs 证据）。

## 10. 风险与回滚

风险：纯 Go walk 在大仓库上比 `rg` 慢；以 `bench_grep_100k_files` 守门，必要时可加可选外置 `rg` 后端（默认关，行为须与内置一致）。稳定排序会改变“首命中”语义，模型 prompt 需说明“结果是排序后的”。回滚：禁用 `tool.search` 后 #0302/#0303 不受影响；模型退化为用 shell `rg`/`ls`（受 #0303 输出 shaping 约束）。后续项：fuzzy 分数权重可配、搜索结果缓存。
