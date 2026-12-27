# 0840 — tui.zero-friction-start: 零阻力 TUI 启动、空 Dashboard 即时开聊与 CLI 直达参数

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0840 |
| 插件 id | `tui.zero-friction-start` |
| 插件类型 (PluginKind) | TUI First-Run & Launch Ergonomics |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0822, 0823, 0831, 0839 |
| blocks | 0843 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用既有 `tui/app` 与 Bubbletea v2，零新依赖 |

## 1. 背景与目标 (Problem)

当前实查发现 `wf-tui` 首次打开存在致命上手断点：
1. 空 Dashboard 显示 `"Press n to start a new session, or type a task below"`，但 `tui/app/dashboard_ctl.go:128-151` 中 `n` 被 `resolveKey` 解析为 `actInsertRune`，在空列表下因 `sid == ""` 被**直接丢弃**；在非空列表下按 `n` 也会把字母 `n` 打进已有会话草稿而不是新建会话！
2. 在空 Dashboard 上直接键入任务文字也因 `sid == ""` 全部被吞掉，用户完全无法输入。
3. 缺少 `wf-tui "fix the tests"`、`wf-tui --new`、`wf-tui --resume <id>`、`wf-tui --cwd <dir>` 等直达参数；且当服务端尚未配置模型（`WF2001`）时，界面只弹一条生硬的原始 RPC 错误而非可操作的引导提示。

## 2. 参考实现剖析 (How the references do it)

- **grok-build / claude-code / pi**：[unverified]（`refs/` 未 materialize；现代终端 coding agent 的黄金直觉是：打开就能打字，按 `n` 真的新建会话，带 prompt 参数启动直接开聊，缺 API key 时告诉用户准确的一行命令）。
- **本仓既有基础**：`tui/app/dashboard_ctl.go`、`tui/app/session_ctl.go` 与 `tui/cmd/wf-tui/main.go` 已具备完整 C/S 协议与 Bubbletea 启动框架。

小结：修掉空 Dashboard 键位拦截、补齐待建会话草稿缓冲与自动 `session/new + session/prompt` 串行、支持直达启动参数与友好缺模型引导即可让首屏真正丝滑可用。

## 3. wonderful 的 SOTA 设计 (Design)

1. **修复 Dashboard `n` 新建与空列表直接输入**：
   - 在 `handleDashboardKey`（`!m.dashSearch` 且未在输入空列表草稿时）：
     - 按 `n`（当无 pending dashboard 草稿时）直接触发 `m.newSession()`（使用配置的 `cfg.Cwd` 或当前工作目录），无论列表是否为空！
   - **空 Dashboard 即时输入缓冲（`m.dashDraft`）**：
     - 当 Dashboard 列表为空（`m.selectedDashboardSession() == ""`）时，输入可打印字符（除 `n` / `q` / `?` 首字符快捷外，或任意字符在 `dashDraft != ""` 时）写入 `m.dashDraft` 并实时显示在底栏 `› <dashDraft>▏`（支持 `Backspace`、`Esc` 清空）；
     - 按 `Enter` 时自动调用 `session/new`（记录 `m.pendingPrompt = dashDraft`），待 `sessionCreatedMsg` 返回后**自动切换到新会话并立即发送 `session/prompt`**！
2. **直达式 CLI 启动参数（`tui/cmd/wf-tui/main.go` + `tui/app/app.go`）**：
   - `app.Config` 新增 `Cwd string`、`StartNew bool`、`ResumeSession string`、`InitialPrompt string`。
   - `wf-tui` 支持 `--new`、`--resume <id>`、`--cwd <dir>` 以及位置参数 `[prompt...]`（多词自动空格拼接为 `InitialPrompt`，隐含 `StartNew = true`）。
   - `syncOnReady` 首次同步完成后：
     - 若 `ResumeSession != ""` → 自动 `SelectSession` + `session/load`；
     - 若 `StartNew || InitialPrompt != ""` → 自动 `session/new`（传入 `cfg.Cwd`），拿到 `sessionID` 后自动发送 `InitialPrompt`（若有）。
3. **友好缺模型 / 缺配置引导**：
   - 当 `session/new` 或 `session/prompt` 返回 `WF2001` / `no model selected` 时，显示清晰可执行的指引：`No model configured — export OPENAI_API_KEY / ANTHROPIC_API_KEY or run: wf init`。

## 4. 接口与契约 (Interface & contracts)

```go
// tui/app/app.go
type Config struct {
    // ... existing fields ...
    Cwd           string
    StartNew      bool
    ResumeSession string
    InitialPrompt string
}
```

不变量：(1) 空 Dashboard 按 `n` 必定发起一次 `session/new`；(2) 空 Dashboard 直接输入多字任务并按 `Enter` 必定依次发起 `session/new` 与 `session/prompt` 且不丢任何字符；(3) `Config{InitialPrompt: "..."}` 连接就绪后自动建会话并提交初始 prompt；(4) `TestTuiBinaryPtyStartupQuit` 无 server 时按 `q` 退出保持 100% 兼容。

## 5. 验证方法 (Verification)

- `tui/tests/app/` 使用真实 length-prefixed JSON-RPC 假 server 覆盖空/非空 Dashboard 按 `n`、空 Dashboard 直接打字 + `Enter` 自动建会话发 prompt、`InitialPrompt`/`ResumeSession` 启动直达、以及 `WF2001` 友好引导提示。

## 6. 测试方案 (Test plan)

- L1/L2：`TestAppEmptyDashboardNCreatesSession`、`TestAppEmptyDashboardTypingAutoCreatesAndPrompts`、`TestAppLaunchFlagsInitialPromptAndResume`、`TestAppMissingModelShowsActionableSetupHint`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0840-1 | 空/非空 Dashboard（未搜索且无待发草稿）按 `n` 立即发起 `session/new` 并切入新会话 | `TestAppEmptyDashboardNCreatesSession` | ⬜ |
| AC-0840-2 | 空 Dashboard 直接键入任务文本并按 `Enter` 自动渲染草稿、创建会话并发送完整 prompt | `TestAppEmptyDashboardTypingAutoCreatesAndPrompts` | ⬜ |
| AC-0840-3 | `wf-tui` 支持 `--new`、`--resume <id>`、`--cwd` 与位置参数初始 prompt，就绪后自动直达会话 | `TestAppLaunchFlagsInitialPromptAndResume` | ⬜ |
| AC-0840-4 | 服务端报 `WF2001`（缺模型配置）时展示含 `wf init` 与 env key 的清晰操作指引 | `TestAppMissingModelShowsActionableSetupHint` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 空屏死胡同 | wonderful（本 issue） |
|---|---|---|
| 首屏零阻力 | 按 `n` 与打字全无反应 | `wf tui "任务"` 直达开聊；空 Dashboard 按 `n` 或直接打字回车即发 |

## 9. 溯源 (Sources & traceability)

- `tui/app/dashboard_ctl.go:128` — 当前空列表吞掉 `n` 与输入字符的缺陷位置。
- `tui/cmd/wf-tui/main.go:56` — 当前 CLI flag 入口。
- [unverified] 未 materialize `refs/`，需求直接来自本仓实查。

## 10. 风险与回滚 (Risks & rollback)

- 风险：非空 Dashboard 按 `n` 改为新建会话可能影响某条以 `n` 开头的 quick-dispatch 测试 → 核查并确保 `tui/tests/app/*` 全绿（quick-dispatch 用非单键 `n` 文本或明确行为）。
- 回滚：纯 `tui/app` 与 `tui/cmd/wf-tui` 逻辑，零影响 server/core。
