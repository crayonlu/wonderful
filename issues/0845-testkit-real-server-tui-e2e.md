# 0845 — testkit.real-server-tui-e2e: 真实 tui/app.Model 对接真实 wf-server 全链路契约测试套件

> M9.5 — 全链路端到端审查与致命 Bug 清零（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0845 |
| 插件 id | `testkit.real-server-tui-e2e` |
| 插件类型 (PluginKind) | Real Server↔TUI Integration Gate |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0839, 0840, 0844 |
| blocks | — |
| labels | `type:meta`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `tui/app`、`server/cmd/wf-server` 二进制与 `net/http/httptest` OpenAI SSE 假 provider，不违背 0804 模块边界 |

## 1. 背景与目标 (Problem)

此前 `tui/tests/app/` 全部基于进程内 mock `fakeRPC` 测试 `tui/app.Model`，导致 0844 暴露出的多起严重线协议漂移（`_com.wonderful/dashboard/pin` vs `_com.wonderful/workspace/pin`、`"decision"` vs `"outcome"`、`ToolCallID` 顶替真实命令、10 秒 prompt 超时）在单测里全部绿灯。必须新增一套**真实 `tui/app.Model` 经真实 Unix Socket 直连真实 `wf-server` 子进程**的端到端契约测试（不引入任何 Go import 越界），永久封堵 client↔server 协议漂移。

## 2. 参考实现剖析 (How the references do it)

- **本仓既有范式**：`tui/tests/commands/commands_test.go` 与 `tui/tests/acceptance/acceptance_test.go` 已证明在 `tui/` 模块内通过 `exec.Command("go", "build", ...)` 编译并拉起真实 `wf-server` 子进程 + `httptest` OpenAI SSE 假模型，既完全遵守 0804 模块零越界，又能验证真实字节级线协议。
- [unverified] 未 materialize `refs/`，以上依据本仓既有测试架构。

## 3. wonderful 的 SOTA 设计 (Design)

在 `tui/tests/app/real_server_e2e_test.go` 中构建轻量真实联调 harness（编译并拉起真实 `wf-server` + `httptest` 假 OpenAI SSE provider，让真实 `app.New(...)` 通过真实 Unix socket 连接），覆盖 4 条高频真实用户闭环：
1. **零配置冷启动 + 首条消息自动命名 + `Ctrl+T` 置顶持久化**：
   - 仅设 `OPENAI_API_KEY` + `OPENAI_BASE_URL`（零 `config.toml`）启动 `wf-server`；
   - `app.Model` 在空 Dashboard 直接打字 `"fix auth middleware"` + `Enter` → 自动建会话、发 prompt、拿到流式回复、服务端自动命名为 `"fix auth middleware"`；
   - 返回 Dashboard 按 `Ctrl+T` 置顶 → 真实 `wf-server` `_com.wonderful/workspace/pin` 返回成功且无错误横幅。
2. **真实工具审批闭环（看到真实命令 + 批准即消失 + 文件落盘）**：
   - 假 provider 触发 `write` 工具调用（审批模式 `ask`）；
   - `app.Model` 收到真实 `session/request_permission` → 屏幕上渲染出真实目标文件路径（不是 `call_*` ID）→ 按 `Enter` 批准 → 弹窗当帧消失（`m.perm == nil`）→ 文件实际写入磁盘、回合完成！
3. **Slash 控制面真实闭环 + 模型切换**：
   - 在真实会话中输入 `/status` 与 `/model`（打开 Model Picker 并选中），验证转录中出现真实服务端返回的可读摘要且状态栏实时更新。
4. **失败后恢复 + 流式 Shell 输出**：
   - 首轮假 provider 返回 500 错误 → 展示错误；第二轮假 provider 返回正常回复 → 会话状态从 `failed` 恢复为 `idle` 且收到完整回复。

## 4. 接口与契约 (Interface & contracts)

```go
// tui/tests/app/real_server_e2e_test.go — zero imports from root or server/
func TestRealServerTUIZeroConfigDispatchAutoTitleAndPin(t *testing.T)
func TestRealServerTUIPermissionShowsRealTargetAndExecutesTool(t *testing.T)
func TestRealServerTUISlashFeedbackAndRecoveryFromFailure(t *testing.T)
```

不变量：(1) `tui/go.mod` 仍零根模块/server 依赖；(2) 所有真实 `wf-server` 子进程在 `t.Cleanup` 中干净回收，零僵尸进程；(3) 每条测试在 `-race` 下确定性通过，不依赖固定 `time.Sleep`。

## 5. 验证方法 (Verification)

- `(cd tui && go test -race -count=1 ./tests/app/... -run TestRealServerTUI)` 全绿；
- `(cd server && go test -race -count=1 ./tests/boundary/...)` 全绿；
- `./scripts/verify-m7.sh` 全 11 项通过。

## 6. 测试方案 (Test plan)

- L3/L4 真实双进程端到端：`TestRealServerTUIZeroConfigDispatchAutoTitleAndPin`、`TestRealServerTUIPermissionShowsRealTargetAndExecutesTool`、`TestRealServerTUISlashFeedbackAndRecoveryFromFailure`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0845-1 | 真实 `app.Model` ↔ 真实 `wf-server` 仅凭 env 零配置完成空 Dashboard 直接打字开聊、自动标题与 `Ctrl+T` 置顶无报错 | `TestRealServerTUIZeroConfigDispatchAutoTitleAndPin` | ⬜ |
| AC-0845-2 | 真实 `wf-server` 审批弹窗在 `app.Model` 屏幕显示真实目标路径/命令，批准后当帧清场且工具成功落盘 | `TestRealServerTUIPermissionShowsRealTargetAndExecutesTool` | ⬜ |
| AC-0845-3 | 真实 `wf-server` 下 `/status` 回显可读转录、首轮失败后次轮成功将活动态从 `failed` 恢复为 `idle` | `TestRealServerTUISlashFeedbackAndRecoveryFromFailure` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 纯 mock UI 测试 | wonderful（本 issue） |
|---|---|---|
| 协议防回归 | client/server 各自 mock 各自绿，线上炸锅 | 真实 `app.Model` 直连真实 `wf-server` 纳入 `verify-m7.sh` 常态门禁 |

## 9. 溯源 (Sources & traceability)

- `tui/tests/commands/commands_test.go` — 同仓零越界编译拉起 `wf-server` 测试范式。
- `issues/0844-cs-wire-parity-and-lifecycle.md` — 本套件永久防回归的 8 类真实线协议缺陷。
- [unverified] 未 materialize `refs/`，以上均基于本仓实查。

## 10. 风险与回滚 (Risks & rollback)

- 风险：每次测试重复编译 `wf-server` 增加耗时 → 包级 `sync.Once` 共享编译一次 `wf-server` 二进制，总耗时控制在 ~5 秒内。
- 回滚：纯测试文件，不影响任何生产二进制。
