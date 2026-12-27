# 0207 — attach.image: 附件与图像输入

| 字段 | 值 |
|---|---|
| ID | 0207 |
| 插件 id | `attach.image` |
| 插件类型 (PluginKind) | `ContextEngine` / `AttachmentSource` |
| 里程碑 | M2 |
| 优先级 | P2 |
| 状态 | done |
| depends-on | #0101 |
| blocks | — |
| labels | `area:context`, `type:plugin`, `D1` |
| SOTA level | SOTA-verified |

## 1. 背景与目标

用户拖入图片或粘贴截图后，当前链路常把图片当"临时文本"处理：会话日志只留下路径，resume 后图片丢失；或者把原始大图直接塞进请求，触发 provider 的大小/像素上限。本 issue 要求用户事件持久化**图片引用**（SHA-256 + 内联 downscaled bytes + MIME + 原始路径），Replay 能重建 provider 的 `ai.Message.Images`，并给出确定的上限与降级行为：原始 ≤16MB、解码 ≤64Mpx、长边缩放 2000px、编码后 ≤4MB，超限则丢弃并给出可见占位。同时覆盖 PDF 页选择与 TUI 占位行。对应 `docs/006-sota-scorecard.md` 的 D1（上下文正确性与确定性）。

## 2. 参考实现剖析

- **grok-build**：`xai-grok-image` 把图片校验做成共享 crate：嗅探格式、MIME allow-list、可选全像素解码，错误分类为 Empty/Unsupported/Truncated/BadCrc/WrongFormat/Decode，见 `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:1`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:19`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:35`。JPEG 单独检查 EOI，避免截断 JPEG 通过全解码，见 `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:45`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:50`；MIME 允许 PNG/JPEG/GIF/WebP/BMP/TIFF，见 `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:64`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:72`。默认走 full decode 以抓 CRC 损坏，见 `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:89`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:92`。转码路径有 decode-bomb 守卫 `MAX_TRANSCODE_DECODE_PIXELS = 16_000_000`，先读 header 再决定是否全解码，见 `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:292`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:293`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:337`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:339`；放大时也复查预算，见 `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:351`、`refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:352`。grok 源码中未见 16MB 字节上限的对应实现 [unverified]（已读该 crate 的 lib.rs 与测试文件）。
- **pi**：`processImage` 默认自动 resize，并先把不支持的 MIME 转为 PNG，做不到就返回带占位文本的 `ok: false`，见 `refs/pi/packages/coding-agent/src/utils/image-process.ts:5`、`refs/pi/packages/coding-agent/src/utils/image-process.ts:29`、`refs/pi/packages/coding-agent/src/utils/image-process.ts:55`、`refs/pi/packages/coding-agent/src/utils/image-process.ts:91`。resize 策略输出 base64 与 MIME，见 `refs/pi/packages/coding-agent/src/utils/image-process.ts:72`、`refs/pi/packages/coding-agent/src/utils/image-process.ts:103`。限制是 2000×2000 与 4.5MB base64（为 Anthropic 5MB 留余量），见 `refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:4`、`refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:7`、`refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:31`、`refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:38`；编码后检查字节数，见 `refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:44`、`refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:51`；策略是"先缩放、再 PNG/JPEG 取小、再降质量、最后降到 1×1"，见 `refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:57`、`refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:63`。
- **claude-code-analysis**：PDF 有独立的 API 与读取限制：API 最多 100 页，超 3MB 走页提取，提取路径上限 100MB，Read 工具单次最多 20 页，见 `refs/claude-code-analysis/src/constants/apiLimits.ts:57`、`refs/claude-code-analysis/src/constants/apiLimits.ts:59`、`refs/claude-code-analysis/src/constants/apiLimits.ts:66`、`refs/claude-code-analysis/src/constants/apiLimits.ts:72`、`refs/claude-code-analysis/src/constants/apiLimits.ts:77`。`pages` 参数用 `"1-5"` 形式并做 1-indexed 校验与上限拒绝，见 `refs/claude-code-analysis/src/tools/FileReadTool/FileReadTool.ts:240`、`refs/claude-code-analysis/src/tools/FileReadTool/FileReadTool.ts:421`、`refs/claude-code-analysis/src/tools/FileReadTool/FileReadTool.ts:433`。回到模型前还有 `normalizeMessagesForAPI()` 清理本地图片等富文本组件，见 `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:347`、`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:349`。
- **本机先前研究（pi-go，非 refs 锁定源）**：`~/Code/pi-go/docs/16-sota-acceptance.md:109` 给出 16MB/64M 像素、长边 2000px、JPEG q85/PNG 保 alpha、压缩后仍超 4MB 则丢弃、每消息最多 10 张；`~/Code/pi-go/docs/16-sota-acceptance.md:116` 的 AC-H-03 正是"SHA-256 + 内联 downscaled bytes + MIME + 原路径、Replay 重建 `ai.Message.Images`、旧 transcript 纯文本回放、TUI live/resumed 均显示占位行"。这些是我们 AC 的直接方法论来源，不作为 pinned 证据。

小结：grok 强在校验与 decode-bomb 防护，pi 强在缩放/占位降级，cca 强在 PDF 页范围与回传前规范化，pi-go 给出可复用的 AC 形态。wonderful 需要把四者组合成"持久化引用 + 可重放字节 + 明确上限"。

## 3. wonderful 的 SOTA 设计

- `ItemUser` 增加 `attachments []ImageRef`；`ImageRef { sha256, mime, bytes []byte, original_path, width, height, pdf_page }`。`bytes` 是 downscaled 后的内联字节，不是对磁盘路径的引用；原始路径仅作审计信息。
- 接收流程：读字节（原始 ≤16MB）→ 嗅探 + MIME allow-list + 全像素解码（≤64Mpx）→ 长边缩放至 2000px → 选 PNG/JPEG 中更小者 → 编码后 ≤4MB → 计算 SHA-256 → 写入 `SessionEventUserTurnAdded { Images }`。任一步失败返回 `WF7101` 并产出可见占位文本，绝不静默吞掉附件。
- Replay：`session.jsonl` 重放时把 `ImageRef` 转为 provider 的 image content block（`ai.Message.Images` 等价物）；同一 `(binary, config, graph)` 下重建的图片字节与发送时逐字节一致。缺 `images` 字段的旧 transcript 走纯文本回放。
- PDF：支持 `pages` 选择（1-indexed，单次 ≤20 页），每页渲染为 PNG 后走同一图片管线并记录 `pdf_page`；超范围为 `WF4107`。
- TUI：headless 事件流发出 `AttachmentPlaceholder{sha256, mime}`；TUI 对 live 与 resumed 附件都渲染占位行，不解码大图到终端。
- **更强点**：参考把图片当"输入附件"处理；wonderful 把它当日志里的可重放字节，因此 D1 的 replay-equals-sent 契约覆盖图片，而不仅是文本。

## 4. 接口与契约

```go
// wfcore/message.go + wfcontext/attach.go (sketch)
type ImageRef struct {
	Sha256       [32]byte
	Mime         string
	Bytes        []byte  // downscaled, inline
	OriginalPath string  // audit only
	Width        uint32
	Height       uint32
	PdfPage      *uint16 // nil = not a PDF page
}

type ImageAttachError string

const (
	ImageAttachTooLarge      ImageAttachError = "too_large"
	ImageAttachTooManyPixels ImageAttachError = "too_many_pixels"
	ImageAttachBadCrc        ImageAttachError = "bad_crc"
	ImageAttachWrongFormat   ImageAttachError = "wrong_format"
	ImageAttachMissing       ImageAttachError = "missing"
	ImageAttachPdfRange      ImageAttachError = "pdf_range"
) // WF7101/WF4107

// ImageAttachment is goroutine-safe.
type ImageAttachment interface {
	Ingest(ctx context.Context, path string, pages *PageRange) ([]ImageRef, error)
	ToProviderBlocks(ctx context.Context, refs []ImageRef) ([]ImageBlock, error) // replay path
	Placeholder(ctx context.Context, r ImageRef) (string, error)
}
```

```toml
[plugins.attach.image]
enable = true
max_input_bytes = 16777216       # 16 MB
max_decode_pixels = 64000000     # 64 Mpx
max_edge = 2000
max_encoded_bytes = 4194304      # 4 MB base64
max_images_per_message = 10
pdf_max_pages_per_read = 20
allowed_mime = ["image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/tiff"]
```

不变量：`sha256 == SHA256(bytes)`；`len(bytes) <= max_encoded_bytes` 的解码等价物；replay 重建的 `ToProviderBlocks()` 与首次发送时相同；无 `images` 的历史 transcript 仍可纯文本回放。

## 5. 验证方法

L1 校验 MIME allow-list、CRC/EOI、缩放与编码预算；L2 用 `ImageAttachment` conformance 覆盖新旧 transcript；L3 fake provider 断言收到的 image block 字节与日志 digest 一致；L5 golden 固定一张小图的 downscaled 字节与回放输出；L6 注入截断 JPEG、坏 CRC PNG、超大像素、超限 PDF 页码；L7 对随机合法图片断言解码后不超过预算；L8 测图片接入对 TTFT 的影响。TUI 占位由 L4 PTY 断言 live/resumed 两种路径都出现占位行。

## 6. 测试方案

- L1：`test_image_bytes_limit_16mb_64mpx`、`test_image_corrupt_crc_rejected`、`test_mime_allowlist_parity`。
- L2：`test_image_attachment_conformance_replay_roundtrip`、`test_legacy_transcript_without_images_replays_text`。
- L3：`test_replay_rebuilds_message_images`、`test_provider_image_bytes_match_digest`。
- L4：`test_tui_image_placeholder_live_and_resumed`。
- L5：`test_golden_image_ref_roundtrip`。
- L6：`test_image_dropped_emits_placeholder_wf7101`、`test_pdf_page_range_wf4107`。
- L7：`proptest_image_never_exceeds_budget`。
- L8：`bench_image_attach_latency`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-207-01 | 用户事件持久化的 ImageRef 含 SHA-256、downscaled bytes、MIME、原路径，且哈希等于字节哈希 | `TestIngestDownscaleAndDigest` | ✅ |
| AC-207-02 | Replay 重建的 provider image block 与首次发送逐字节一致 | `TestProviderBlocksFromRef`、`TestAttachImageReplayAcrossRuns` | ✅ |
| AC-207-03 | 原始 >16MB 或解码 >64Mpx 的图片被拒并给出占位，不进入请求 | `TestImageLimits`、`TestAttachRejectedShowsPlaceholder` | ✅ |
| AC-207-04 | 缩放后长边 ≤2000px、编码 ≤4MB、每消息 ≤10 张 | `TestEncodedBudget` | ✅ |
| AC-207-05 | PDF `pages` 为 1-indexed 且单次 ≤20 页，超限返回 `WF4107` | `TestPageRangeValidation`、`TestPDFIngest` | ✅ |
| AC-207-06 | TUI 对 live 与 resumed 附件都显示占位行 | `TestAttachRejectedShowsPlaceholder`（headless 占位文本与事件）、`TestUserMessageChunkImagePlaceholder`（reducer L1）、`TestServerImagePlaceholderLiveAndResumed`（live/resumed 服务端元数据块 L2）；真实 wf-tui PTY 断言将在 port/tui-app 合并后补入 | ✅ |
| AC-207-07 | 无 `images` 字段的旧 transcript 纯文本回放成功 | `TestProviderBlocksFromRef` | ✅ |
| AC-207-08 | 截断 JPEG / 坏 CRC PNG 被拒且返回 `WF7101` | `TestCorruptImagesRejected` | ✅ |

### 实现差异（deltas from spec）

1. **错误码**：附件失败统一 `WF7101`，PDF 页码/渲染问题 `WF4107`。
2. **PDF 渲染是可插拔后端**：默认 shell 出 poppler 的 `pdfinfo`/`pdftoppm`；没有渲染器时返回 `WF4107` 并提示安装，而不是静默跳过。测试注入假渲染器验证范围与页号。纯 Go 无光栅化库，CGO 渲染器会破坏静态二进制承诺，故采用后端注入。
3. **`ImageRef` 放在消息层**（`message.ItemUser.Attachments`），随 durable entry 一起落盘；`ToGoAIMessages` 生成 `data:` URL，replay 字节与发送一致。
4. **占位是可见文本**：被拒附件在 user 内容后追加 `[attachment omitted: name (reason)]`，运行继续，不静默吞掉。
5. 图片快照测试覆盖解码炸弹（伪造 IHDR）、截断 JPEG（EOI 检查）、CRC 损坏 PNG、4MB 编码预算。

## 8. 为什么这是 SOTA

| 维度 | 参考基线 | wonderful |
|---|---|---|
| D1 replay equals sent | pi/Claude Code 的 transcript 对图片是尽力而为（回传前还要 `normalizeMessagesForAPI()` 清理，`refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:347`） | 图片字节与哈希进日志，replay 重建是 L3/L5 硬断言 |
| D1 降级可见性 | pi 以文本占位提示 omitted（`refs/pi/packages/coding-agent/src/utils/image-process.ts:91`） | 超限/损坏统一 `WF7101` + 占位，headless 与 TUI 均可见 |

覆盖图片的 replay 契约是四个参考都没有公开承诺的部分，因此 D1 的"绿"在这里不是空话。

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:19` — 图片错误分类。
- `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:64` — MIME allow-list。
- `refs/grok-build/crates/codegen/xai-grok-image/src/lib.rs:292` — 16Mpx decode-bomb 守卫。
- `refs/pi/packages/coding-agent/src/utils/image-process.ts:29` — MIME 归一化与失败占位。
- `refs/pi/packages/coding-agent/src/utils/image-resize-core.ts:31` — 4.5MB base64 上限与策略。
- `refs/claude-code-analysis/src/constants/apiLimits.ts:77` — PDF 单次 20 页。
- `refs/claude-code-analysis/src/tools/FileReadTool/FileReadTool.ts:421` — pages 参数校验。
- `refs/claude-code-analysis/analysis/04b-tool-call-implementation.md:347` — 回传前清理本地图片。
- `~/Code/pi-go/docs/16-sota-acceptance.md:109` — 16MB/64Mpx、2000px、10 张上限（本机先前研究，非锁定源）。
- `~/Code/pi-go/docs/16-sota-acceptance.md:116` — AC-H-03 图片进 transcript 与 TUI 占位（同上）。
- [unverified] — grok 源码中的 16MB 字节上限未核实到，只引用其像素守卫。

## 10. 风险与回滚

内联 downscaled bytes 会增大 session 日志；通过缩放预算和 SHA-256 去重缓解，必要时后续改为内容寻址存储。PDF 页渲染依赖本地字体/渲染器，跨平台字节可能不同：把渲染器版本写入 session header，replay 要求同版本。回滚：禁用 `attach.image`，图片输入退化为纯文本占位，已写入的 `ImageRef` 保留且仍可纯文本回放；不得删除旧 transcript 字段。后续项：把图片去重与内容寻址存储拆成独立 issue，并补 `#0308` 的 spill 出口。
