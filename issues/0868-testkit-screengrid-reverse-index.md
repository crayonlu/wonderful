# 0868 — testkit.screengrid-reverse-index: PTY 网格识别 RI/IND

> M10 — 真实 PTY 验收依赖正确的屏幕网格（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0868 |
| 插件 id | `testkit.screengrid-reverse-index` |
| 插件类型 (PluginKind) | PTY screen grid |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0831, 0857 |
| blocks | 0865 |
| labels | `type:meta`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `tui/screengrid`；零新依赖 |

## 1. 背景与目标 (Problem)

0865 的真实 PTY 在 Ctrl+S 恢复草稿后，screengrid 画面把 `Stashed` 留在 composer 正文，并把恢复后的草稿画到状态行。同一字节流用完整终端仿真是正确的。抓到的恢复帧以 `ESC M`（RI, Reverse Index）开头，用来回到 composer 顶边重绘。`screengrid.step` 把所有双字节 ESC 序列直接丢弃，导致后续字符写到错误行。目标：网格正确执行 RI/IND，stash 恢复的 PTY 断言看到真实画面。

## 2. 参考实现剖析 (How the references do it)

- **VT100/xterm**：`ESC M` 为 Reverse Index，光标上移一行，若已在滚动区顶则区域下滚；`ESC D` 为 Index，光标下移一行，若已在滚动区底则区域上滚。
- **本仓 0857**：screengrid 已实现 DECSTBM、SU/SD、ECH，但双字节 ESC 仍被忽略（`tui/screengrid/screengrid.go:116-118`）。
- **grok-build**：[unverified] 未核对其测试网格实现。

小结：PTY 门禁必须跟上 TUI 实际发出的 RI，否则差分重绘会被误判为产品缺陷。

## 3. wonderful 的 SOTA 设计 (Design)

1. `ESC M` 调用 reverseIndex：在滚动区内上移；位于 `scrollTop` 时对该区 scrollDown(1)。
2. `ESC D` 调用 index：在滚动区内下移；位于 `scrollBottom` 时 scrollUp(1)。
3. 其它未知双字节 ESC 仍忽略。
4. 0865 的 PTY 用例继续用真实二进制，不再被网格假残影打断。

## 4. 接口与契约 (Interface & contracts)

不变量：RI/IND 不改变列坐标；滚动只发生在当前 DECSTBM 区域内。

## 5. 验证方法 (Verification)

- 单测：写入两行后 `ESC M` 再写字符，字符出现在上一行。
- 0865 PTY：恢复后 composer 含 `› STASH_DRAFT_OK`。

## 6. 测试方案 (Test plan)

- L1：`TestScreenGridReverseIndexAndIndex`
- L4：`TestPTYE2EPromptStashAtDesktopAndPhone`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0868-1 | `ESC M` 将后续写入移到上一行，顶行 RI 触发区域内下滚 | `TestScreenGridReverseIndexAndIndex` | ✅ |
| AC-0868-2 | 0865 PTY 恢复后网格显示完整草稿行 | `TestPTYE2EPromptStashAtDesktopAndPhone` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

真实 PTY 门禁必须解释 TUI 实际使用的 VT 序列。忽略 RI 会把正确的 stash 恢复判成渲染损坏。

## 9. 溯源 (Sources & traceability)

- `tui/screengrid/screengrid.go:116-118` — 当前丢弃双字节 ESC。
- 2026-12-31 PTY 抓包：stash 恢复帧以 `ESC M` 开头。
- ECMA-48 / VT100：RI = `ESC M`，IND = `ESC D`。[unverified] 未重新拉取在线标准页，行为按 VT100 惯例实现。

## 10. 风险与回滚 (Risks & rollback)

错误的 RI 会让既有 PTY 断言漂移。回滚：恢复忽略双字节 ESC。
