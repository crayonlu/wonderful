# 0831 — testkit.cs: C/S 与 TUI 协议/PTY 测试工具包及故障注入矩阵

> M7 — C/S Server 与 TUI（2026-12-27 用户批准 UI 方向；不计入 `docs/006` SOTA 门禁，按 M7 门禁验收；治理依据 `docs/011` 与 ADR 0007–0010）。

| 字段 | 值 |
|---|---|
| ID | 0831 |
| 插件 id | `testkit.cs` |
| 插件类型 (PluginKind) | C/S & TUI Verification Harness |
| 里程碑 | M7 |
| 优先级 | P1 |
| 状态 | proposed |
| depends-on | 0803, 0805, 0811, 0819 |
| blocks | 0832, 0833 |
| labels | `type:meta`, `area:server`, `priority:P1` |
| 复用 (reuse) | 复用 `internal/wftestkit`（FakeProvider/Sandbox）、`github.com/creack/pty` v1.1.24（已在 go.mod）与 `gopkg.in/yaml.v3`（已在 go.mod）；不自写 PTY 分配与 YAML 解析 |

## 1. 背景与目标

UI 和 C/S 架构最容易出现「在我机器上手点一下是好的，CI 里偶发超时/闪退」的脆弱测试。因此必须先用一套统一的测试工具包把：
(1) 无头逻辑测试（假 server / 假 client / 内存帧管道）、
(2) 真实进程 + 真实 Unix socket + fake model provider 的端到端测试、
(3) 真实 PTY 终端下跑 TUI 二进制并断言屏幕内容的测试
统一起来，并且所有故障场景（断网、半截帧、慢消费者、server 被 SIGKILL）都能机械复现。

## 2. 参考实现剖析

- **grok-build**：有专门的 `xai-grok-pager-pty-harness` crate：`ScriptedScenario` 用 JSON 或 YAML 描述（含 `name`、`terminal` 配置、`environment`、可选临时 `workspace`、`mock` provider 配置与 `steps []ScenarioStep`，`refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/scripted.rs:35`–`:49`），支持从 YAML 文件加载（同文件 `:60`），加载时校验 `name` 非空与 `steps` 非空（`:75`–`:80`），并配有真实 PTY 子进程、终端屏幕模拟与 leader 场景目录。
- **pi**：测试用假 provider SSE 与录制回放断言实际发往 provider 的请求（本仓库 `docs/005` 与 `0901` 已借鉴其思想并落地为 `internal/wftestkit`）。
- **claude-code-analysis**：Ink 组件渲染测试用测试渲染器快照，但缺乏真 PTY 下多进程时序故障覆盖。
- **deepseek-harness**：ACP 测试依赖协议级 fixture，强调协议错误码边界。

小结：我们的测试工具包分三层：**内存协议管道（毫秒级）→ 本地 Unix socket + fake model（百毫秒级）→ 真 PTY + 屏幕网格断言（秒级）**，覆盖 L1–L8 各层而不滥跑慢测试。

## 3. wonderful 的 SOTA 设计

1. **`internal/wftestkit` 扩展（根 module，可 import）**：
   - `StartScriptedCSProvider(t, steps...)`：直接复用现有 `StartFakeProvider`（OpenAI SSE）驱动 server 会话；提供工具调用剧本辅助函数（`write`、`read`、`ask_user`、spawn 子代理）。
   - `InMemoryPipe()`：返回两条 `net.Conn`（`net.Pipe()` 或本地 socket），用于毫秒级跑 `FrameReader`/`FrameWriter`/`EventHub` 测试。
   - `PtyRunner`：基于 `creack/pty` 启动 `wf-tui` 二进制，提供 `SendKeys("...")`、`Resize(cols, rows)`（`TIOCSWINSZ` ioctl）、`WaitExit(timeout)`。
2. **虚拟终端屏幕网格断言器（`screengrid`）**：
   - 测试终端输出不能直接比原始字符串（含大量 ANSI 光标移动与重绘序列）。本 issue 实现一个**窄范围 ANSI 屏幕解释器**（只支持光标定位 `CSI row;col H`、清屏 `CSI 2J`、换行/回车、SGR 颜色参数跳过——不是自写渲染引擎，仅用于测试断言网格字符），
     把 PTY 读到的字节流还原成 `cols × rows` 的字符矩阵；测试断言「屏幕上第 3 行含 `Working`」「最后一行含某按钮文案」，稳定且可读！
   - 这比逐字节比对转义序列稳定得多，也借鉴了 Grok PTY harness 屏幕断言的思路（`screen.rs` 存在）。
3. **场景文件格式（可选 YAML 驱动）**：采用 Grok `scripted.rs:35`–`:60` 的结构思想，定义 `CSPtyScenario{Name, Terminal{Cols,Rows}, Env, FakeProviderScript, Steps []{SendKeys, WaitForText, AssertScreenContains, KillServer, RestartServer}}`，用 `yaml.v3` 解析并执行；测试 fixture 放 `tests/testdata/cs-scenarios/*.yaml`。
4. **故障注入矩阵（全部自动化且带硬超时，不许靠 `time.Sleep` 碰运气，统一用轮询条件等待 `waitFor(cond, timeout)`）**：
   - F1 客户端流中途断连并重连（验证 0813/0819 恢复）；
   - F2 慢客户端只收不读导致背压（验证 0810 lagged/不阻塞引擎）；
   - F3 帧写到一半关闭 socket（验证 0803 cancel-safe 帧解析不误判后续帧）；
   - F4 多客户端同时回答一个权限/ask（验证 0814 first-answer-wins）；
   - F5 server 在 turn 中收到 SIGKILL → 重启 → 会话从 durable 恢复、客户端重连恢复现场；
   - F6 token 流式输出期间 TUI 终端窗口 resize（80×24 → 40×15 → 120×40 → 80×24）→ 每帧宽度不溢出、无 panic、无 ANSI 泄漏导致黑屏；
   - F7 provider 返回 malformed SSE / 429 限流 / mid-stream 断流（复用现有 fault matrix 注入器）→ TUI 显示错误卡片但程序不退出。

## 4. 接口与契约

```go
type PtySession interface {
    Send(data string) error
    Resize(cols, rows int) error
    Grid() [][]rune               // 当前虚拟终端屏幕矩阵（按行访问）
    WaitFor(substr string, timeout time.Duration) error
    Close() error
}
func StartTuiPTY(t testing.TB, binPath string, args []string, env map[string]string, cols, rows int) PtySession
```

不变量：(1) 所有测试工具函数带测试上下文超时清理（`t.Cleanup` 确保子进程组被杀掉，不留僵尸 `wf-server` 进程）；
(2) `Grid()` 在任何输入字节（含非法 UTF-8、半截 CSI 序列）下都不会 panic（fuzz 测试）；(3) 全套 L4 PTY 场景在 macOS 与 Linux 上均可重复通过。

## 5. 验证方法

1. 屏幕网格单元测试：把手工构造的光标移动、清屏、折行、SGR 颜色转义序列流喂给屏幕解释器，断言最终 `Grid()` 行列字符精确符合预期。
2. Fuzz 测试：`go test -fuzz=FuzzScreenGrid` 跑随机字节流 10 秒无 panic 且 `Grid()` 尺寸恒为 `cols×rows`。
3. 跑通 F1–F7 七类故障场景各至少一条真实子进程测试，每条测试失败时输出最后屏幕快照（纯文本网格）辅助定位。
4. 检查测试进程清理：测试结束后 `os.FindProcess`/`pgrep` 检查沙箱临时目录关联的 `wf-server` 没有存活残留。

## 6. 测试方案

- **L1 单测**：`TestScreenGridCursorAndClear`、`TestScenarioYAMLParsesAndValidates`。
- **L7 fuzz**：`FuzzScreenGridNoPanic`。
- **L4 故障 e2e**：`TestChaosF1ReconnectAfterDisconnect`、`TestChaosF4ConcurrentModalAnswer`、`TestChaosF5ServerSIGKILLSurvivesAndRecovers`、`TestChaosF6ResizeDuringTokenStream`、`TestChaosF7ProviderFaultShownNotCrash`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0831-1 | 虚拟屏幕网格能正确处理光标定位/清屏/SGR/折行，随机字节 fuzz 不 panic 且矩阵尺寸恒定 | `TestScreenGridCursorAndClear`、`FuzzScreenGridNoPanic` | ⬜ |
| AC-0831-2 | YAML 场景格式（终端尺寸、env、步骤列表）可解析并对空 name/空 steps 报错 | `TestScenarioYAMLParsesAndValidates` | ⬜ |
| AC-0831-3 | F1 断连重连、F4 并发抢答、F5 server SIGKILL 恢复场景在真实进程下确定性通过 | `TestChaosF1ReconnectAfterDisconnect`、`TestChaosF4ConcurrentModalAnswer`、`TestChaosF5ServerSIGKILLSurvivesAndRecovers` | ⬜ |
| AC-0831-4 | F6 流式中 resize 与 F7 provider 故障下 TUI 不崩溃且错误可见；测试结束无残留子进程 | `TestChaosF6ResizeDuringTokenStream`、`TestChaosF7ProviderFaultShownNotCrash` | ⬜ |

## 8. 为什么这是 SOTA

| 轴 | 常见 TUI 测试（按键 sleep + 快照整串 ANSI） | wonderful（本 issue） |
|---|---|---|
| 屏幕断言稳定性 | 转义序列微变就挂测试 | 虚拟屏幕网格只比可见字符，稳定抗重绘差异 |
| 故障覆盖 | 只测 happy path | F1–F7 系统故障矩阵覆盖多客户端、断连、SIGKILL、resize |

## 9. 溯源

- `refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/scripted.rs:35` — `ScriptedScenario` 字段（终端、环境、workspace、mock、steps）。
- `refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/scripted.rs:60` — YAML 场景加载入口。
- `refs/grok-build/crates/codegen/xai-grok-pager-pty-harness/src/scripted.rs:75` — 场景非空校验规则。
- 本仓库：`internal/wftestkit`（`StartFakeProvider`/`RunBinary`/`Sandbox`）、`go.mod` 已有 `github.com/creack/pty` 与 `gopkg.in/yaml.v3`。
- `docs/005-testing-and-verification.md` — L1–L8 分层约定。

## 10. 风险与回滚

- 风险：屏幕解释器对复杂 CSI（如 DECAWM 自动换行模式差异）模拟有细微出入 → 约定只用于高层文本包含断言（`strings.Contains` 按行或合并行判断），精确排版断言走 0805/0820 的纯函数 `Render` golden。
- 回滚：测试工具只服务测试，不影响任何发布二进制。
