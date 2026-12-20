# NNNN — <plugin-id>: <one-line capability>

<!--
复制本文件为 issues/NNNN-<slug>.md。所有章节必填；CI 用 scripts/check-issues.sh 校验。
正文用中文；代码/标识符/签名/命令/对模型文本用英文。每条对参考实现的断言必须给出
refs/<repo>/<path>:<line>（对 LOCK.json 的 SHA 有效）或 URL；核实不了写 [unverified] 并说明。
-->

| 字段 | 值 |
|---|---|
| ID | NNNN |
| 插件 id | `kind.<name>` |
| 插件类型 (PluginKind) | TurnEngine / Provider / Tool / SessionStore / … |
| 里程碑 | M1–M6 |
| 优先级 | P0 / P1 / P2 |
| 状态 | proposed / in-progress / done |
| depends-on | #… / — |
| blocks | #… / — |
| labels | `area:…`, `type:plugin`, … |
| 复用 (reuse) | 候选库：…；需自写：…（无则写 —） |

## 1. 背景与目标 (Problem)

要解决的用户/正确性问题，为什么现在做。用可观察的现象描述，不写"要更好"。

## 2. 参考实现剖析 (How the references do it)

逐个参考（pi / grok-build / claude-code-analysis / deepseek-harness），给**证据**而非摘要：

- **pi**：`refs/pi/<path>:<line>` — 它怎么实现、边界、坑。
- **grok-build**：`refs/grok-build/<path>:<line>` — 同上。
- **claude-code-analysis**：`refs/claude-code-analysis/<path>:<line>` — 行为/架构。
- **deepseek-harness**：`refs/deepseek-harness/<path>:<line>` — 反面或可借鉴点。

最后一段小结：它们各自的取舍与我们能利用/必须避免的点。

## 3. wonderful 的 SOTA 设计 (Design)

Go 设计：类型、interface、数据流、状态机、错误码（`WFxxxx`）、配置、并发模型。明确写出
"相对参考在哪个点上更强/更严格"，以及为什么。

## 4. 接口与契约 (Interface & contracts)

公开签名、config schema、event schema、不变量。示例：

```go
// interface / type sketch
```

```toml
# config schema sketch
```

## 5. 验证方法 (Verification)

要证明哪些性质、用哪个 harness、断言什么。把"正确"翻译成可执行的检查。

## 6. 测试方案 (Test plan)

按层列：L1 单测 / L2 一致性 / L3 假 provider 集成 / L4 二进制 e2e / L5 golden-replay /
L6 故障注入 / L7 property / L8 benchmark。给测试名（函数名）。

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-… | … | `test::name` | ⬜ |

判据必须可机械核对；禁止"工作良好"。

## 8. 为什么这是 SOTA (Why this is SOTA)

与参考在**这个轴**上的对比表/论证，引用 `docs/006-sota-scorecard.md` 的维度编号。

## 9. 溯源 (Sources & traceability)

- `refs/<repo>/<path>:<line>` — 支撑的结论。
- `<URL>` — 外部结论。
- `[unverified]` — 未核实项及替代来源。

## 10. 风险与回滚 (Risks & rollback)

可能破坏什么、如何通过禁用插件回滚、遗留/后续项。
