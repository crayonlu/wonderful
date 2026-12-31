# 0874 — server.session-fork: `session/fork` 创建带历史的新会话

> M10 — 真实 `/fork` 的 C/S 契约（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0874 |
| 插件 id | `server.session-fork` |
| 插件类型 (PluginKind) | C/S Session Lifecycle |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | in-progress |
| depends-on | 0813, 0873 |
| blocks | 0875 |
| labels | `type:plugin`, `area:server`, `priority:P0` |
| 复用 (reuse) | 复用 `SessionRegistry.New` 与 `Manager.Fork`；零新依赖 |

## 1. 背景与目标 (Problem)

Server 没有 `session/fork`。TUI 无法分支会话。目标：`session/fork {sessionId}` 在源会话非 working 时复制 durable 日志，返回新 `sessionId`，源会话保持不变。

## 2. 参考实现剖析 (How the references do it)

- **grok-build**：`/fork` 得到带历史的新 agent（`refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:42-44`）。
- **ACP**：现有方法表无 fork；本仓用 `_` 扩展或标准表新增。`server/proto/frame.go:183-190` 维护已知方法。
- **deepseek-harness**：ACP 层不支持 fork（`issues/0813` 已引用）。我们补上自己的生命周期方法。

小结：fork 是 server 职责，TUI 只发 RPC。

## 3. wonderful 的 SOTA 设计 (Design)

1. 新增 `session/fork`，参数 `sessionId`，可选与源相同 cwd。
2. 源 working/needs_input 拒绝，错误码沿用忙碌语义。
3. 分配新 id，调用 `Manager.Fork`，`ensureRuntime`，返回 `{sessionId}`。
4. `/clone` 走同一 RPC。
5. 把 `session/fork` 加入 `standardMethods` 或 `_com.wonderful/session/fork`。优先 `_com.wonderful/session/fork` 以免冒充 ACP 标准方法。

## 4. 接口与契约 (Interface & contracts)

```json
{"method":"_com.wonderful/session/fork","params":{"sessionId":"s-1"}}
```

结果：`{"sessionId":"s-2"}`。

## 5. 验证方法 (Verification)

真实 server：创建会话、写入历史、fork、load 新会话，断言历史仍在且源仍在 list 中。

## 6. 测试方案 (Test plan)

- L3：`TestServerForkCreatesIndependentSession`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0874-1 | fork 返回新 id，load 后历史仍在，源会话仍可 list | `TestServerForkCreatesIndependentSession` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

C/S 边界上提供可机械验证的 fork，而不是让 TUI 自己拷文件。

## 9. 溯源 (Sources & traceability)

- `refs/grok-build/crates/codegen/xai-grok-pager/docs/user-guide/04-slash-commands.md:42` — `/fork`。
- `server/proto/frame.go:183-190` — 已知方法表。

## 10. 风险与回滚 (Risks & rollback)

fork 忙碌会话会复制到一半的回合。实现必须拒绝 working。回滚：去掉 RPC。
