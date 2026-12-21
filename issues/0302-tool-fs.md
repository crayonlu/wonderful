# 0302 — tool.fs: 文件工具与分层编辑（read / write / edit）

| 字段 | 值 |
|---|---|
| ID | 0302 |
| 插件 id | `tool.fs` |
| 插件类型 (PluginKind) | Tool |
| 里程碑 | M3 |
| 优先级 | P0 |
| 状态 | done |
| SOTA level | SOTA-verified for D3.1 (AC-302-01..08 tests) |
| depends-on | #0301 |
| blocks | #0503 |
| labels | `area:tools`, `type:plugin`, `D3.1` |

> **Reuse-first (2026-12-20)**: diff 用 `go-diff` / `go-difflib`，不手写 diff。见 `docs/012-library-decisions.md`。

## 1. 背景与目标

模型改文件的失败模式是可观测的：`old_string` 因 CRLF/LF 差异或尾随空格不匹配而“找不到”；文件里有两处 `foo` 而模型只想改一处却被无提示地全改；多编辑块互相重叠导致半写；两个并行工具调用（或 edit+write）对同一文件的竞争让后写覆盖先写；模型照抄 `read` 输出的行号前缀导致 `edit` 永远匹配失败；路径经 `..`、symlink 或 `/tmp` 与 `/private/tmp` 两种拼写逃出工作区或绕过串行化。本 issue 定义 `tool.fs` 插件：`read`（1 基行号、`offset/limit`、图片、PDF 页）、`write`、`edit`（exact → CRLF → Unicode → 空白 → 缩进 → 行号六层匹配、`edits[]` 原子应用、`replace_all`），以及按等价路径收敛的路径锁与越界/不存在的明确错误（`WF3xxx`）。目标维度：D3.1。

## 2. 参考实现剖析

- **pi**：`read` 的 schema 是 `path/offset/limit`，`offset` 文档明确 1-indexed（`refs/pi/packages/coding-agent/src/core/tools/read.ts:16`）；越界时抛 `Offset N is beyond end of file`，读截断点给出 `Use offset=N to continue` 的续读提示（`refs/pi/packages/coding-agent/src/core/tools/read.ts:339`、`refs/pi/packages/coding-agent/src/core/tools/read.ts:348`）。`edit` 的 `edits[]` 要求“唯一且互不重叠”，重叠在应用前被显式拒绝（`refs/pi/packages/coding-agent/src/core/tools/edit.ts:23`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:390`）；多匹配时抛 duplicate 错误而非猜测（`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:372`）。模糊匹配只做一层 `normalizeForFuzzyMatch`：NFKC、逐行 `trimEnd`、智能引号/各类 dash/特殊空格归一（`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:77`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:80`）。CRLF 处理很讲究：匹配在 LF 归一视图上做，写回时只替换改动区间的原字节，未触及行保留原行尾（`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:21`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:51`）；BOM 先剥离、匹配后写回（`refs/pi/packages/coding-agent/src/core/tools/edit.ts:195`）。并发上 `withFileMutationQueues` 会枚举所有候选拼写并对 `realpath` 取比较键，按请求顺序排队（`refs/pi/packages/coding-agent/src/core/tools/file-mutation-queue.ts:43`、`refs/pi/packages/coding-agent/src/core/tools/file-mutation-queue.ts:47`）；路径候选含 Unicode 空格、NFD 字形等变体（`refs/pi/packages/coding-agent/src/core/tools/path-utils.ts:98`）。缺口：pi 的 `edit` 输入里没有 `replace_all`（`refs/pi/packages/coding-agent/src/core/tools/edit.ts:19`），也未见“读后再写”的新鲜度检查。
- **grok-build**：`search_replace` 有 `replace_all`（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:88`），可选 `unicode_normalized_fallback` 与“旧串为空不得覆盖非空文件”的守卫，二者默认关闭（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:103`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:112`）；Unicode 归一匹配做了字节偏移回映射与歧义拒绝（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/helpers.rs:176`）。`read_file` 的 `offset` 默认 1（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/read_file/mod.rs:148`），支持 PDF 页码范围与 `image/text` 两种格式（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/read_file/mod.rs:159`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/read_file/mod.rs:164`），每页上限 20（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/read_file/pdf.rs:18`）。注意其 `xai-file-utils` crate 实际是上传队列/S3 存储，不是文件工具（`refs/grok-build/crates/codegen/xai-file-utils/src/lib.rs:8`）。
- **claude-code-analysis**：`FileEditTool` 在写前校验“文件已被读过且在读后被改过就拒绝”（`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:281`、`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:306`），多匹配且 `replace_all=false` 时报错并提示加长上下文（`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:332`），空 `old_string` 仅允许新建或填空白文件（`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:248`）。`read` 输出行号后缀 `→` 的 6 位右对齐格式（`refs/claude-code-analysis/src/utils/file.ts:309`、`refs/claude-code-analysis/src/utils/file.ts:315`），并有“文件 > 0.25MB 直接报错”的大小闸（`refs/claude-code-analysis/src/utils/file.ts:48`）。
- **deepseek-harness / pi-go 先验**：pi-go（本机先前研究，非 refs 证据）实现了 exact/CRLF/Unicode/空白/缩进/行号六层匹配（`~/Code/pi-go/internal/tools/edit_match.go:29`），但路径锁只对 `filepath.Clean` 后的字符串加锁（`~/Code/pi-go/internal/tools/registry.go:131`），等价路径（symlink、`/private/tmp`）不收敛；其 docs/16 AC-C3 把“Clean 后收敛”当判据（`~/Code/pi-go/docs/16-sota-acceptance.md:66`），这是反例。

小结：pi 的 CRLF 逐字节保持与多拼写排队是最讲究的工程；grok/cca 补了 `replace_all`、读后新鲜度与 Unicode 混淆回映射；pi-go 先验把六层匹配列为 AC 但路径锁不彻底。wonderful 吸收三方，并把“等价路径收敛”“六层逐级可观测”“edits[] 原子且不重叠”做成 conformance AC。

## 3. wonderful 的 SOTA 设计

- 工具：`read`（`path`、`offset` 1 基、`limit`、`pages`、`format`；文本按 `truncateHead` 给 `Showing lines a-b of N (limit). Use offset=K to continue.` 提示；图片返回附件块并注 `Read image file <path> [mime]`；PDF 仅 `pages` 页范围，单次 ≤20 页，>10 页必须给 `pages`）、`write`（`path`、`content`；父目录递归创建；原子写 tmp+rename）、`edit`（`path`、`edits:[{oldText,newText,replaceAll?}]`，兼容单块 `oldText/newText` 与 `edits` 为 JSON 字符串两种模型手滑形态）。
- 匹配层 `MatchTier`：`MatchExact → MatchCrlfLf → MatchUnicode → MatchTrailingWs → MatchIndent → MatchLineNumberPrefix`，每层先确认在“该层视图”下命中数唯一，否则返回 `WF3201 AmbiguousMatch{matches, line_hints}`，绝不静默挑第一处；`replaceAll=true` 时只允许在 `MatchExact`/`MatchUnicode` 层命中，其余层多匹配仍报歧义（与 grok 一致：非 exact 层不冒险）。
- 写入策略：统一在 LF 归一的视图上匹配与算 span，再按 `applyReplacementsToOriginal` 的语义写回原字节，未触及行保持原行尾；BOM 保留；`edits[]` 全部匹配成功才写，任一失败零写入（全或无）。`oldText==newText` 或结果无变化返回 `WF3204 NoChange`。
- 新鲜度守卫：`read` 记录 `FileStamp{mtime_ns,size,sha256_head}`；同会话内 `edit/write` 前比对，文件被外部改动则 `WF3203 StaleFile`（提示重新 read）；`write` 覆盖“未读过且非空”的文件在 `ask` 策略下走 #0501 审批（`yolo` 跳过）。
- 路径锁：`PathLockTable.LockFor(paths)` 先对每个路径求**比较键** = `filepath.EvalSymlinks(parent)` + 末段、处理 symlink 与 macOS `/private` 前缀、Unicode NFC/NFD 归一、`..` 折叠，再对排序后的键集合按字典序加锁（防死锁），并在队列内完成查找/读写，避免 TOCTOU。
- 越界/不存在：参数路径若在 #0502 沙箱根之外或含越界 symlink 返回 `WF3202 PathOutsideWorkspace`；`read` 不存在返回 `WF3207 NotFound` 附最近似路径建议；`edit` 文件不存在或零匹配返回 `WF3205 NotFoundInFile` 附 `closest block`。
- **更强点**：pi 无 `replace_all`、无新鲜度守卫；grok 的 Unicode 回退默认关闭且旧串为空可整文件覆盖；cca 的行号前缀是固定 6 位且读大小闸是硬错；pi-go 路径锁不收敛。wonderful 把六层逐级可观测、全或无语义、等价路径锁、新鲜度守卫同时做成 conformance AC。

## 4. 接口与契约

```go
// wf-core/fs (sketch)
type MatchTier int

const (
	MatchExact MatchTier = iota
	MatchCrlfLf
	MatchUnicode
	MatchTrailingWs
	MatchIndent
	MatchLineNumberPrefix
)

type Edit struct {
	OldText    string `json:"oldText"`
	NewText    string `json:"newText"`
	ReplaceAll bool   `json:"replaceAll"`
}

type FsTool interface {
	Read(ctx context.Context, req ReadReq, cx *ToolCtx) (ReadOut, error)   // 1-based offset
	Write(ctx context.Context, req WriteReq, cx *ToolCtx) (WriteOut, error)
	Edit(ctx context.Context, req EditReq, cx *ToolCtx) (EditOut, error)
}

type EditOut struct {
	Applied   int         `json:"applied"`
	Tiers     []MatchTier `json:"tiers"`
	LineDelta int64       `json:"line_delta"`
}
```

```toml
[plugins.tool.fs]
max_read_lines = 2000
max_read_bytes = 51200
max_pdf_pages_per_call = 20
freshness_guard = true          # WF3203 on external modification
path_lock_canonical = true      # 等价路径收敛
```

错误码：`WF3201 AmbiguousMatch`、`WF3202 PathOutsideWorkspace`、`WF3203 StaleFile`、`WF3204 NoChange`、`WF3205 NotFoundInFile`、`WF3206 Overlap`、`WF3207 NotFound`。并发契约：`ParallelSafety` 对读=`ParallelSafe`，对写=按比较键串行（与 #0301 的 `Sequential` 批或键锁一致）。

## 5. 验证方法

L1 分层匹配逐级数据表（每层一个正例 + 一个歧义负例）；L2 `interface FsTool` conformance 对 `tool.fs` 实现断言“未触及行字节不变”“edits[] 全或无”“锁键在等价路径下相同”；L3 fake provider 产出 read→edit→read 的脚本回合并断言第二轮 `oldText` 取自行号输出能命中；L4 真实二进制 `stream-json` 断言越界/不存在错误码；L6 注入外部并发改文件、只读文件、磁盘满；L7 proptest 随机文件+随机行尾组合下 edit 后未触及字节不变。

## 6. 测试方案

- L1：`test_edit_tier_exact_preferred`、`test_edit_tier_crlf_preserves_untouched_eol`、`test_edit_tier_unicode_confusables`、`test_edit_tier_trailing_ws_indent`、`test_edit_tier_line_number_prefix`、`test_edit_ambiguous_returns_wf3201`、`test_read_offset_out_of_range_wf3207`。
- L2：`test_fs_read_line_numbers_one_based`、`test_fs_edits_atomic_all_or_nothing`、`test_fs_path_lock_collapses_equivalent_paths`、`test_fs_freshness_guard_stale_file`。
- L3：`test_fake_provider_read_edit_read_roundtrip`、`test_edit_from_read_line_number_output`。
- L4：`test_binary_fs_tool_error_codes_stream_json`。
- L6：`test_edit_disk_full_rolls_back`、`test_edit_concurrent_external_modify_wf3203`、`test_path_outside_workspace_wf3202`。
- L7：`proptest_edit_preserves_untouched_bytes`。
- L8：`bench_large_file_edit_diff`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-302-01 | `read` 行号为 1 基且 `offset` 默认 1，越界返回 `WF3207` | `TestReadLineNumbersOneBased` | ✅ |
| AC-302-02 | 六层匹配按顺序尝试，非 exact 层多匹配返回 `WF3201` 不静默选一 | `TestEditCrlfPreservesUntouchedBytes`、`TestEditAmbiguousReturnsWF3201`、`TestEditTierLineNumberPrefix`、`TestEditTierUnicodeAndTrailing` | ✅ |
| AC-302-03 | `edit` 只写回改动区间，未触及行的 CRLF/LF 字节保持不变 | `TestEditCrlfPreservesUntouchedBytes` | ✅ |
| AC-302-04 | `edits[]` 任一失败零写入，重叠返回 `WF3206`，全成功才落盘 | `TestEditsAtomicOverlapAndNoChange` | ✅ |
| AC-302-05 | 等价路径（symlink、`..`、`/private` 前缀、NFC/NFD）收敛到同一锁键 | `TestPathLockCollapsesEquivalentPaths` | ✅ |
| AC-302-06 | 工作区外路径返回 `WF3202`，不存在返回 `WF3207` 附建议 | `TestPathOutsideAndNotFound` | ✅ |
| AC-302-07 | 外部修改后 `edit` 返回 `WF3203 StaleFile` | `TestFreshnessGuard` | ✅ |
| AC-302-08 | proptest 下 `edit` 未触及字节零变化 | `TestProptestEditPreservesUntouchedBytes` | ✅ |

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D3.1 分层编辑 | pi 单层 fuzzy 无 `replace_all`（`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:77`、`refs/pi/packages/coding-agent/src/core/tools/edit.ts:19`）；grok Unicode 回退默认关（`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:112`）；cca 有新鲜度检查（`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:306`）但行号前缀固定 6 位 | 六层逐级可观测 + `edits[]` 全或无语义 + 新鲜度守卫合一 |
| 并发/路径 | pi 多拼写排队（`refs/pi/packages/coding-agent/src/core/tools/file-mutation-queue.ts:47`）；pi-go 仅 Clean 字符串（`~/Code/pi-go/internal/tools/registry.go:131`） | 等价路径锁键收敛为 AC |

## 9. 溯源

- `refs/pi/packages/coding-agent/src/core/tools/read.ts:16` — 1-based offset。
- `refs/pi/packages/coding-agent/src/core/tools/read.ts:339` — 续读提示。
- `refs/pi/packages/coding-agent/src/core/tools/edit.ts:23` — edits 唯一且不重叠。
- `refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:77`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:80`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:390`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:370`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:21`、`refs/pi/packages/coding-agent/src/core/tools/edit-diff.ts:51` — fuzzy 归一、重叠拒绝、多匹配拒绝、CRLF 保留。
- `refs/pi/packages/coding-agent/src/core/tools/edit.ts:195` — BOM 处理；`refs/pi/packages/coding-agent/src/core/tools/edit.ts:19` — 无 replace_all。
- `refs/pi/packages/coding-agent/src/core/tools/file-mutation-queue.ts:43`、`refs/pi/packages/coding-agent/src/core/tools/file-mutation-queue.ts:47` — 多拼写队列。
- `refs/pi/packages/coding-agent/src/core/tools/path-utils.ts:98` — NFD 候选。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:88`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:103`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/mod.rs:112` — replace_all/空串守卫/Unicode 回退。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/search_replace/helpers.rs:176` — Unicode 偏移回映射。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/read_file/mod.rs:148`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/read_file/mod.rs:159`、`refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/grok_build/read_file/mod.rs:164` — offset 默认与 PDF 页。
- `refs/grok-build/crates/codegen/xai-grok-tools/src/implementations/read_file/pdf.rs:18` — 20 页上限。
- `refs/grok-build/crates/codegen/xai-file-utils/src/lib.rs:8` — xai-file-utils 实为上传/存储。
- `refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:281`、`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:306`、`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:332`、`refs/claude-code-analysis/src/tools/FileEditTool/FileEditTool.ts:248` — 读后修改、多匹配、空串。
- `refs/claude-code-analysis/src/utils/file.ts:309`、`refs/claude-code-analysis/src/utils/file.ts:315`、`refs/claude-code-analysis/src/utils/file.ts:48` — 行号格式与 0.25MB 闸。
- `~/Code/pi-go/internal/tools/edit_match.go:29`、`~/Code/pi-go/internal/tools/registry.go:131`、`~/Code/pi-go/docs/16-sota-acceptance.md:66` — 本地先验研究（非 refs 证据）。
- [unverified] grok `xai-grok-file-lock` crate 是否提供跨进程文件锁——本机未逐行核实其用途，已用 pi 的进程内队列替代取舍。

## 10. 风险与回滚

风险：六层匹配若在模糊层放宽过度会误改相似代码；缓解为非 exact 层要求唯一命中且拒绝 `replaceAll`，并在 `EditOut.Tiers` 记录所用层供 UI/telemetry 审计。新鲜度守卫可能因编辑器自动格式化误报 `WF3203`：可由配置 `freshness_guard=false` 关闭，默认开。回滚：禁用 `tool.fs` 使 #0302 工具从 #0301 注册表消失、#0503 rewind 失去文件快照前驱（显式报错，不静默降级）。后续项：跨进程文件锁（grok `xai-grok-file-lock`）、大文件流式 edit 可作为独立 issue。
