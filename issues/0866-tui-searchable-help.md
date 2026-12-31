# 0866 — tui.searchable-help: 快捷键帮助可输入过滤

> M10 — 继续对齐 Grok Build TUI（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0866 |
| 插件 id | `tui.searchable-help` |
| 插件类型 (PluginKind) | TUI help overlay |
| 里程碑 | M10 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | 0828, 0853, 0864 |
| blocks | — |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用现有 help overlay 与 `textutil`；零新依赖 |

## 1. 背景与目标 (Problem)

`?` 打开的帮助卡在 40×20 等矮屏上会截掉后半段，且当前除 `?`/`Esc`/`Enter` 外按键全部吞掉，无法查找 `Ctrl+S` 或 `resume`。Grok 的命令面板可输入过滤。目标：帮助打开后输入即过滤键位与说明，Esc 关闭，过滤词显示在卡内。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`Ctrl+P` 或 `?` 打开可搜索命令面板，输入过滤后 Enter 执行（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:398`、`:400`）。快捷键帮助本身由 `Ctrl+.` / `Ctrl+X` 打开（同文件 `:264`）。
- **本仓 0853**：空 prompt 上 `?` 打开帮助。
- **pi**：[unverified] 未核对其帮助过滤。

小结：帮助内容变多后必须能搜；过滤只影响展示，不改键位表。

## 3. wonderful 的 SOTA 设计 (Design)

1. `helpOpen` 时维护 `helpFilter`。可打印字符追加，Backspace 删除。
2. 过滤大小写不敏感，匹配 key 或 desc；无匹配时显示 `(no matching shortcuts)`。
3. `?` 在过滤为空时关闭；过滤非空时 `?` 作为普通字符。Esc 始终关闭并清空过滤。
4. 过滤非空时帮助卡显示 `Filter: …`。矮屏优先展示匹配行，而不是固定截断前几节。

## 4. 接口与契约 (Interface & contracts)

不变量：关闭帮助后 `helpFilter` 为空；过滤不改变 `helpSections` 源数据。

## 5. 验证方法 (Verification)

- 单测：打开帮助后输入 `resume`，屏幕含 resume 行且不含无关 Dashboard 行。
- PTY 40×20：`?` 后输入 `stash` 能看到 Ctrl+S 行。

## 6. 测试方案 (Test plan)

- L1：`TestHelpFilterShowsMatchingRows`
- L4：`TestPTYE2EHelpFilterOnPhone`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0866-1 | 帮助过滤 `resume` 只保留匹配行 | `TestHelpFilterShowsMatchingRows` | ✅ |
| AC-0866-2 | 40×20 PTY 打开帮助后过滤 `stash` 只保留 Prompt Editor | `TestPTYE2EHelpFilterOnPhone` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

Grok 用可搜索面板解决键位发现。本仓帮助卡在窄屏会截断，过滤让 40 列手机终端仍能找到完整键位。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:398` — 可搜索命令面板。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:400` — 输入过滤。
- `tui/app/help.go:65-74` — 当前按高度截断。

## 10. 风险与回滚 (Risks & rollback)

过滤时 `?` 不再立即关闭。回滚：恢复“任意键关闭”行为。
