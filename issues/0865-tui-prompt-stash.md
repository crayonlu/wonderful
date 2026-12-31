# 0865 — tui.prompt-stash: Ctrl+S 暂存与恢复当前草稿

> M10 — 继续对齐 Grok Build TUI（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0865 |
| 插件 id | `tui.prompt-stash` |
| 插件类型 (PluginKind) | TUI prompt |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0824, 0854, 0868 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `tui/prompt.DraftStore` 与 boxed composer；零新依赖 |

## 1. 背景与目标 (Problem)

用户写到一半需要先发另一条短指令时，当前只能靠剪贴板或 history。Grok 用 `Ctrl+S` 做 git-stash 式暂存：有草稿则收起并清空输入框，空输入框则弹出最近一次暂存；发送下一条后自动恢复。wonderful 的 composer 没有 stash，boxed 顶边也不提示 `Stashed`。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`Ctrl+S`（备选 `Alt+S`）在 prompt 聚焦时 stash/pop；有内容则暂存并清空，空 composer 则恢复；恢复后光标在末尾；发送下一条后自动恢复 chord-stash；同时只保留一份，新 stash 覆盖旧的；顶边显示 `Stashed`（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:262`、`:271`）。
- **pi / claude-code-analysis / deepseek-harness**：[unverified] 本轮未核对其草稿暂存键位。

小结：stash 是 prompt 编辑的一等操作，必须在真实 PTY 上可观察。

## 3. wonderful 的 SOTA 设计 (Design)

1. `DraftStore` 增加每会话一份内存 stash。`Stash(sid)`：草稿非空则写入 stash 并清空草稿；草稿为空且 stash 非空则恢复。
2. `Ctrl+S` 与 `Alt+S` 仅在 session prompt 聚焦且无 modal 时生效。
3. `submitPrompt` 成功发出后，若该会话仍有 stash，自动恢复到 composer。
4. boxed composer 顶边在 stash 非空时显示 `Stashed`。
5. stash 不落盘、不随 resume 迁移，与 Grok 一致。

## 4. 接口与契约 (Interface & contracts)

```go
func (d *DraftStore) Stash(sid string) (restored bool)
func (d *DraftStore) HasStash(sid string) bool
func (d *DraftStore) PopStash(sid string) (string, bool)
```

不变量：stash 与 history 分离；空草稿且无 stash 时 `Stash` 为 no-op。

## 5. 验证方法 (Verification)

- 单测：非空草稿 stash 后草稿为空；再次 stash 恢复原文。
- 单测：submit 后自动恢复 stash。
- PTY 215×59 与 40×20：输入草稿、Ctrl+S 后 composer 清空且出现 `Stashed`，再 Ctrl+S 恢复原文。

## 6. 测试方案 (Test plan)

- L1：`TestDraftStoreStashAndRestore`
- L1：`TestAppSubmitRestoresStashedDraft`
- L4：`TestPTYE2EPromptStashAtDesktopAndPhone`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0865-1 | 非空草稿 stash 后清空，再次调用恢复原文 | `TestDraftStoreStashAndRestore` | ✅ |
| AC-0865-2 | 发送下一条后自动恢复 stash | `TestAppSubmitRestoresStashedDraft` | ✅ |
| AC-0865-3 | 215×59 与 40×20 PTY 上 Ctrl+S 显示 `Stashed` 并可恢复 | `TestPTYE2EPromptStashAtDesktopAndPhone` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

对齐 Grok 的 prompt stash，同时把恢复绑定到本仓已有的 per-session `DraftStore`，切换会话不会把 A 的草稿弹进 B。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:262` — Ctrl+S stash/pop。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:271` — 顶边 `Stashed`。

## 10. 风险与回滚 (Risks & rollback)

Ctrl+S 在部分终端被 XOFF 占用。回滚：去掉 stash 键位，composer 恢复原顶边。
