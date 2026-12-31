# 0864 — tui.desktop-thinking-modals: 桌面宽度下 thinking、用户条带与加宽弹层

> M10 — Harness 与 TUI 继续优化（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0864 |
| 插件 id | `tui.desktop-thinking-modals` |
| 插件类型 (PluginKind) | TUI render |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0848, 0854, 0862, 0863 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用现有 theme、`frameModal`、thinking 卡片；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-31 在本机真实桌面 `215×59` 跑 magpie 读文件回合：thinking 卡片不出现（根因 0863）；用户行只有 `▎ › …`，没有铺满宽度的条带；`/model` 弹层被 `modalMaxWidth=84` 卡住，27 个模型名挤在窄卡里，两侧大片空白。目标：thinking 在桌面与手机尺寸可见；用户行铺满主题条带；宽屏弹层随终端变宽，窄屏仍不越界。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：thinking 块可折叠，`Ctrl+E` 切换全部 thinking（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:65`）；用户回合用 Shift+方向键跳转（同文件 `:35`）。
- **本仓 0848**：overlay 与状态行已铺满主题背景，用户条带尚未同样处理。
- **pi / claude-code-analysis**：[unverified] 未核对其弹层最大宽度。

小结：桌面会话的可用宽度应被弹层和用户条带用上；thinking 必须在真实 PTY 上看得见。

## 3. wonderful 的 SOTA 设计 (Design)

1. 用户 transcript 行在 `styleTranscriptLine` 之后铺满主题背景，形成全宽条带；mono 主题保持纯文本。
2. `modalWidth(termWidth)`：终端 `< 120` 时上限仍为 84；`>= 120` 时上限为 `min(termWidth-8, 140)`。help / picker / permission 共用该函数。
3. thinking 卡片沿用现有折叠渲染；0863 接通后，PTY e2e 用假 SSE `reasoning_content` 断言屏幕出现 `thinking`。
4. 相对参考：同一套渲染在 215×59 与 40×20 都由真实二进制 PTY 验收。

## 4. 接口与契约 (Interface & contracts)

```go
func modalWidth(termWidth int) int
```

不变量：弹层宽度 `<= termWidth-4`；40 列终端不出现横向溢出；用户条带行视觉宽度等于终端宽度。

## 5. 验证方法 (Verification)

- 单测：`modalWidth(215)==140`，`modalWidth(80)==84`，`modalWidth(40)==36`。
- 单测：用户行渲染含全宽背景或至少铺满宽度。
- PTY：215×59 与 40×20 假 provider 发出 reasoning 后屏幕出现 thinking 文本，随后出现回复；`/model` 在 215 列下卡片宽于 84。

## 6. 测试方案 (Test plan)

- L1：`TestModalWidthGrowsOnDesktop`
- L1：`TestUserLinePaintsFullWidthBand`
- L4：`TestPTYE2EThinkingVisibleAtDesktopAndPhone`
- L4：`TestPTYE2EModelPickerWiderOnDesktop`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0864-1 | 宽屏弹层上限随终端增长，窄屏不超过 `width-4` | `TestModalWidthGrowsOnDesktop` | ✅ |
| AC-0864-2 | 用户行铺满终端宽度 | `TestUserLinePaintsFullWidthBand` | ✅ |
| AC-0864-3 | 215×59 与 40×20 PTY 能看到 thinking 与最终回复 | `TestPTYE2EThinkingVisibleAtDesktopAndPhone` | ✅ |
| AC-0864-4 | 215×59 下 `/model` 卡片宽于 84 列且不越界 | `TestPTYE2EModelPickerWiderOnDesktop` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对标 grok-build 的 thinking 块与桌面信息密度：推理可见、用户回合可扫读、宽屏弹层不浪费 215 列。验收走真实 PTY，不靠 Model/View mock。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:65` — thinking 折叠。
- `tui/app/modal_chrome.go:13` — 当前硬编码 84。
- `tui/app/render_markdown.go:75-78` — 用户行与 thinking 行。
- 本机 tty 2026-12-29：桌面 `215×59`。

## 10. 风险与回滚 (Risks & rollback)

加宽弹层可能改变 golden 截图；以 PTY 屏幕网格为准更新测试。回滚：恢复 `modalMaxWidth=84` 与用户行原渲染。
