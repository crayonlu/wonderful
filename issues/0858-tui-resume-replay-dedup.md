# 0858 — tui.resume-replay-dedup: Ctrl+R / session/load 不得把已有转录再贴一遍

> M10 — TUI 对标 Grok Build 日常主力体验（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0858 |
| 插件 id | `tui.resume-replay-dedup` |
| 插件类型 (PluginKind) | Session Replay Dedup |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0820, 0851 |
| blocks | 0857 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用已有 `ClearSessionEntriesMsg`；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-29 真实 PTY：会话里已有 `only once` / `TURN_1_OK`，按 Ctrl+R 再 Enter 加载同一会话后，屏幕出现两份相同回合。`loadResumeSession` 直接 `session/load`（`tui/app/resume_picker.go:81`–`:89`），reducer 对 `Seq==0` 的 replay 不做去重（`tui/reducer/reducer.go:132`–`:135`），于是 replay 追加到仍保留的 live 条目后面。rewind 成功路径已经会先 `ClearSessionEntriesMsg`（`tui/app/update.go:245`）。目标：任何 `session/load` 重放前先清空该会话转录，加载后每个 user/assistant 回合只出现一次。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：session picker 恢复后展示该会话历史，不把当前缓冲再叠一次 `[unverified]`。
- **ACP**：`session/load` 重放既有 updates；客户端应以重放结果替换本地缓冲 `[unverified]`（本次未重读 ACP session-setup 全文）。
- **本仓**：`ClearSessionEntriesMsg` 已存在（`tui/reducer/types.go:255`–`:257`），rewind 已使用。

小结：load 前清 entries + LastSeq，再接受 replay。

## 3. wonderful 的 SOTA 设计 (Design)

1. `loadResumeSession`、`--resume`、以及任何主动 `session/load` 之前，对该 sid 发 `ClearSessionEntriesMsg`。
2. 首次 `syncOnReady` 对空会话 load 仍安全（清空空列表是 no-op）。
3. 重连 catch-up 若再次 load，同样先清空，避免重复。
4. 不改 server 协议。

## 4. 接口与契约 (Interface & contracts)

```go
func (m *Model) loadResumeSession(sid string) tea.Cmd
```

不变量：(1) 已有 1 个 user + 1 个 assistant 的会话 resume 后，对应文本各出现一次；(2) `session/load` 仍被调用；(3) 子会话仍拒绝 load。

## 5. 验证方法 (Verification)

- 单测：构造已有 entries 的 session，模拟 load replay，断言不重复。
- 真实 PTY：Ctrl+R Enter 后 `TURN_1_OK` 计数为 1。

## 6. 测试方案 (Test plan)

- L2：`TestAppResumeLoadDoesNotDuplicateTranscript`
- L3：0857 `TestPTYE2EDashboardNewPromptResumeQuit`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0858-1 | 已有转录的会话再次 `session/load` replay 后，user/assistant 文本不重复 | `TestAppResumeLoadDoesNotDuplicateTranscript` | ✅ |
| AC-0858-2 | 真实 PTY Ctrl+R 加载当前会话后屏幕上该回复只出现一次 | `TestPTYE2EDashboardNewPromptResumeQuit` | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| resume | replay 追加，屏幕出现两份历史 | load 前清空，replay 成为唯一真相 |

## 9. 溯源 (Sources & traceability)

- `tui/app/resume_picker.go:81` — load 前未清空。
- `tui/reducer/reducer.go:132` — `Seq==0` replay 不去重。
- `tui/app/update.go:245` — rewind 已先清空再 load。
- PTY 2026-12-29：`only once` / `TURN_1_OK` 各出现两次。

## 10. 风险与回滚 (Risks & rollback)

- 风险：清空后 load 失败导致空白转录 → load 失败保留错误横幅，用户可再 resume。
- 回滚：去掉 load 前的 ClearSessionEntriesMsg。
