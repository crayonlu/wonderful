# 0824 — tui.prompt-interaction: 输入编辑器、会话草稿与审批/ask_user 弹窗

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0824 |
| 插件 id | `tui.prompt-interaction` |
| 插件类型 (PluginKind) | Prompt Editor & Permission/Ask Modals |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0814, 0820, 0808, 0809 |
| blocks | 0826 |
| labels | `type:plugin`, `area:ux`, `priority:P1` |
| 复用 (reuse) | 复用 `charm.land/bubbles/v2`（textarea 组件）或封装窄接口编辑器；宽度用 `textutil`；不引外部表单库 |

## 1. 背景与目标

TUI 每天高频用到的两件事：打字发消息（多行编辑、粘贴大段文本、切换会话时草稿不丢），以及安全舒服地回答权限与 `ask_user` 弹窗。
权限弹窗如果按钮文字含糊、长命令被截断看不见，人会在没看清命令的情况下批准 `rm -rf`。ACP 官方规范专门给了安全要求，本 issue 把输入与交互弹窗的安全 UX 做成硬契约。

## 2. 参考实现剖析

- **grok-build**：dashboard 输入框支持 `Shift+Enter`/`Alt+Enter` 换行（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:117` 区域的键位表），
  输入框在有草稿时左右方向键编辑草稿而非切换按钮，上下键在草稿非空时的行为与空草稿区分（同文件 `:60`–`:63` 注释）。
  Grok 的键位表还要求补全菜单打开时方向键留给补全（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:48`–`:51`）。
- **pi**：`Editor` 组件提供多行文本编辑与提交回调（`refs/pi/packages/tui/README.md:31`–`:36` 示例 `editor.onSubmit`），并用 `editorTheme` 控制样式。
- **claude-code-analysis**：权限确认弹窗展示操作类型与参数并让用户选允许/拒绝/总是允许，工具结果只由用户决定（权限层独立）。
- **deepseek-harness**：`session/prompt` 接受结构化 content blocks（`refs/deepseek-harness/packages/sdk/protocol/README.md:65`），输入可为数组。

ACP 官方权限安全规则（<https://agentclientprotocol.com/protocol/v1/tool-calls>，检索 2026-12-27）：
- **Clients SHOULD describe the operation from `kind`、`locations` and content, present `title` as Agent-authored text, and show commands and paths in full（命令与路径要完整展示）**。
- 自动审批不能只看 `title` 或 option `name`；选项 `name` 不能和它的 `kind` 矛盾（不能写「拒绝」实际 `allow_once`）；
- 取消 prompt turn 时客户端必须对 `session/request_permission` 返回 `outcome: "cancelled"`。

## 3. wonderful 的 SOTA 设计

1. **多行编辑器（基于 `bubbles/v2` textarea 或封装编辑器接口）**：
   - `Enter` 提交（无模态且非补全激活时）；`Shift+Enter` / `Alt+Enter` 插入换行；`Ctrl+U` 清空当前行到行首（用于清草稿，绝不触发 Esc 清草稿）。
   - 大段粘贴（>10 行，对齐 pi `README.md:11` 惯例）折叠显示为占位标记 `[Pasted N lines]`，提交时展开为完整原文本；存储在 session 草稿模型中，展开/发送均无损。
   - 历史输入（Up/Down 在草稿为空或光标边界时翻历史）：每个 session 独立保存最近 50 条已发送 prompt 历史供本地上翻回填。
2. **每会话草稿**：`UiState.Sessions[sid].Draft` 存完整未发送文本（含粘贴占位展开前的原文）；切换 session 只切 `ActiveSessionID`，草稿自然保留与恢复。
3. **权限模态（`ModalPermission`）纯视图与交互**：
   - 显示内容分层：`kind` 徽章（如 `execute` 命令执行 / `edit` 文件修改）+ **完整展开的命令文本或文件路径**（自动换行显示全部字符，不设省略截断；超长内容在模态内可滚动查看，不能只显示前 80 字符）+ 脱敏后的关键参数。
   - 把 `title` 明确作为「agent 自述文本」以引用样式展示（与命令本体视觉区分，防止 agent 标题误导）。
   - 选项列表直接来自 server 发来的 `options`（按 `kind` 渲染对应标识与颜色，`name` 原样展示完整作用范围）；快捷键：按选项序号 `1`–`9` 或选中后 `Enter` 提交 `{outcome:"selected", optionId}`。
   - `Esc` / `n`：若选项里有 `reject_once`（或 `kind` 为 `reject_*` 的第一个）则提交该选项；若一个拒绝选项都没有，提交 `{outcome:"cancelled"}`——**绝不直接关模态而不回包**（否则 server 上的工具永远卡住）。
4. **共享撤销联动**：收到 server 的 `_com.wonderful/interaction/resolved` 且 `interactionId` 等于当前打开的模态 → 立即关闭模态并显示短暂提示「已由其他客户端处理」（0820 处理 state，视图渲染提示条），用户后续按键不会重复发应答。
5. **`ask_user` 模态（`ModalAsk`）**：
   - 支持一个问题或连续多问题分页（`◀ 1/2 ▶`）；单选（方向键或数字键移动高亮）、多选（`Space` 切换勾选，复选框 `[x]`/`[ ]` 视觉明确）；
   - `allow_custom` 时提供「自定义输入…」项，选中后进入文本输入子焦点输入 custom 文本；
   - `Tab`/`Enter` 进入下一题，最后一题 `Enter` 在全部必答题都有答案时提交全部 answers；`Esc` 弹出确认或直接发送 `cancelled`（cancelled 也是合法结局）。

## 4. 接口与契约

```go
type PermissionModalModel struct {
    InteractionID string
    SessionID     string
    ToolCallID    string
    Title         string
    Kind          string
    CommandText   string // 完整命令或路径，绝不预截断
    Locations     []string
    Options       []PermissionOption
    Selected      int
    ScrollOffset  int
    Note          string // 例如 "已由其他客户端处理"
}
func RenderPermissionModal(m PermissionModalModel, width, height int, theme Theme) string
```

不变量：(1) `CommandText` 中每一行都出现在模态渲染结果的拼接文本中（去掉换行折叠后逐字包含完整字符串，无 `…` 替换）；
(2) 按 `Esc` 或关闭模态时一定产生一个发给 server 的应答 effect（selected 对应 reject 选项，或 cancelled），不存在「只关窗不应答」的状态；
(3) 收到匹配 `interactionId` 的 resolved 广播后，后续对旧 `optionId` 的按键不产生新的应答发送 effect。

## 5. 验证方法

1. 防截断测试：构造一条 600 字符的复杂 shell 命令（含 `rm`、管道、重定向和中文路径）作为 `CommandText`，在 100×30 渲染后去掉换行/样式检查，断言完整命令子串可还原，无任何 `…` 插入到命令字符中间。
2. Esc 应答完整性测试：对 permission modal 按 `Esc` → 断言产生唯一一个发往 server 的 `session/request_permission` 响应（选 `reject_once` 的 optionId 或 `cancelled`），断言模态关闭且不会向 stdout 发额外非法帧。
3. 共享关闭测试：模态打开后注入 `_com.wonderful/interaction/resolved`（相同 interactionId）→ 模态关闭；随后模拟用户再按 `y` → 不产生新的协议应答消息。
4. `ask_user` 全流程测试：单选 + 多选 + `allow_custom` 文本 3 题表单，模拟按键作答 → 断言提交的 answers 数组各 id/selected/custom 与输入完全一致；`Esc` 取消返回 cancelled 结局。
5. 草稿切换测试：在 session A 输入 20 行带粘贴文本（含中文），切到 session B 输入另一句话，再切回 A → A 的草稿逐字节与最初输入一致。

## 6. 测试方案

- **L1 单测**：`TestPermissionModalShowsFullCommandAndPaths`、`TestPermissionModalEscAlwaysAnswers`、`TestModalClosedByRemoteResolvedIgnoresLateKeys`。
- **L5 golden**：`TestPermissionAndAskModalGolden`。
- **L4 PTY 交互测试**：`TestRealServerPermissionPromptViaTuiClient`（用 0831 的测试 harness 连接真 server，模型调 write → 弹窗 → 发 `1` → 文件写入）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0824-1 | 长命令与文件路径在权限弹窗完整展示，不被 `…` 截断，agent `title` 与命令本体视觉区分 | `TestPermissionModalShowsFullCommandAndPaths` | ⬜ |
| AC-0824-2 | `Esc`/`n` 必定向 server 返回明确拒绝或 `cancelled` 结局，绝不只关弹窗不应答 | `TestPermissionModalEscAlwaysAnswers` | ⬜ |
| AC-0824-3 | 其他客户端先答（收到 resolved 广播）后本端弹窗立即关闭，迟到按键不重复发应答 | `TestModalClosedByRemoteResolvedIgnoresLateKeys` | ⬜ |
| AC-0824-4 | `ask_user` 单选/多选/自定义文本答案准确提交，切会话草稿不丢失 | `TestAskModalAnswersRoundTrip`、`TestDraftSurvivesSessionSwitch` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 普通权限弹窗 | wonderful（本 issue） |
|---|---|---|
| 命令可见性 | 一行截断带省略号 | 强制完整换行展示 + `title` 标记为 agent 文本（对齐 ACP 安全 SHOULD） |
| 关窗安全 | Esc 只关 UI 导致后台死等 | Esc 保证产生协议应答 |
| 多屏一致 | 两端弹窗各自为政 | server 决议广播驱动同步关闭，迟到按键幂等忽略 |

## 9. 溯源

- <https://agentclientprotocol.com/protocol/v1/tool-calls>（2026-12-27）— 权限安全建议（完整展示命令和路径、title 为 agent 文本、取消必须回 cancelled）。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/23-dashboard.md:117` — `Shift+Enter`/`Alt+Enter` 换行等输入键位。
- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/03-keyboard-shortcuts.md:48` — 下拉菜单占用导航键优先级。
- `refs/pi/packages/tui/README.md:11` — >10 行粘贴折叠标记。
- `refs/pi/packages/tui/README.md:34` — `editor.onSubmit` 回调。

## 10. 风险与回滚

- 风险：`bubbles/v2` textarea 对中文光标宽度处理与自定义渲染不一致 → 在 `bubbles/v2` 上做窄适配接口，若中文光标有 bug 用自写简化 rune-slice 编辑缓冲（仅按 rune 编辑、宽度用 `textutil.Width`）替换，接口不变。
- 回滚：弹窗模型独立于视图，可通过 PTY 测试独立验证。
