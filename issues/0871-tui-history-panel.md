# 0871 — tui.history-panel: 空 prompt 上方向键打开可见历史面板

> M10 — 继续对齐 Grok Build TUI（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0871 |
| 插件 id | `tui.history-panel` |
| 插件类型 (PluginKind) | TUI prompt history |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | 0824, 0854 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `DraftStore` history 与 `frameModal`；零新依赖 |

## 1. 背景与目标 (Problem)

空 prompt 按 Up 目前只把上一条填进输入框，没有可见列表。Grok 会打开 history panel，用 Up/Down 浏览，Down 回到最新后关闭。目标：空 prompt 的 Up 打开历史面板，选中项同步到草稿，Esc 关闭。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：空 prompt 且无队列时，Up 打开历史面板并填入上一条；Up/Down 步进；最新处再 Down 关闭面板（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:261`）。
- **本仓**：`HistoryPrev` 已能回填草稿，但没有面板。

小结：历史必须看得见，才能在长会话里挑选而不是盲翻。

## 3. wonderful 的 SOTA 设计 (Design)

1. 空草稿 Up 且 history 非空：打开 `historyOpen`，选中最后一条并填入草稿。
2. 面板内 Up/Down 移动选择并更新草稿；Down 越过最新则关闭并清空草稿。
3. Enter 关闭面板并保留草稿；Esc 关闭面板并清空草稿。
4. 面板标题 `Prompt history`。

## 4. 接口与契约 (Interface & contracts)

不变量：面板打开期间不发送 prompt，除非用户再次 Enter 且草稿非空——第一次 Enter 只关闭面板。

## 5. 验证方法 (Verification)

- 单测：提交一条后清空，Up 出现 `Prompt history` 与该条文本。
- PTY：40×20 提交后 Up 看到面板。

## 6. 测试方案 (Test plan)

- L1：`TestEmptyPromptUpOpensHistoryPanel`
- L4：`TestPTYE2EHistoryPanelOnPhone`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0871-1 | 空 prompt Up 打开历史面板并显示上一条 | `TestEmptyPromptUpOpensHistoryPanel` | ✅ |
| AC-0871-2 | 40×20 PTY 提交后 Up 出现 Prompt history | `TestPTYE2EHistoryPanelOnPhone` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对齐 Grok 的可见历史面板，而不是只做不可见的草稿回填。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:261` — 空 prompt Up 打开历史面板。
- `tui/app/keys.go:203-206` — 当前只回填草稿。

## 10. 风险与回滚 (Risks & rollback)

Enter 关闭面板可能让用户以为已经发送。notice/面板标题需保持可见。回滚：恢复仅回填草稿。
