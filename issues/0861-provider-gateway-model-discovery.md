# 0861 — provider.gateway-model-discovery: 自定义 OpenAI 网关必须能用远端模型，不能卡在 gpt-4o

> M10 — 真实链路（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0861 |
| 插件 id | `provider.gateway-model-discovery` |
| 插件类型 (PluginKind) | Provider Model Catalogue |
| 里程碑 | M10 |
| 优先级 | P0 |
| 状态 | done |
| depends-on | 0103, 0839, 0846 |
| blocks | 0862 |
| labels | `type:plugin`, `area:provider`, `priority:P0` |
| 复用 (reuse) | `net/http` + `encoding/json`；零新依赖 |

## 1. 背景与目标 (Problem)

2026-12-29 真实链路：`OPENAI_API_KEY=magpie`、`OPENAI_BASE_URL=http://127.0.0.1:3425/v1` 时，零配置默认模型是 `gpt-4o`（`internal/wfprovider/autodiscover.go:20`），网关返回 `magpie knows no model "gpt-4o"`。设置 `WF_MODEL=auto/hy4.1-flash` 后 `DefaultModel` 变了，但 `Configure` 只注册了 `gpt-4o`（`internal/wfprovider/config.go:232`），`Stream` 报 `unknown model auto/hy4.1-flash`（`internal/wfprovider/provider.go:147`–`:149`）。只有手写 `config.toml` 才能跑通 magpie。目标：自定义 OpenAI 兼容网关在零配置下能列出并调用远端模型。

## 2. 参考实现剖析 (How the references do it)

- **OpenAI**：`GET /v1/models` 返回 `{object:"list", data:[{id,...}]}`（https://platform.openai.com/docs/api-reference/models/list ，检索 2026-12-29）。
- **magpie 网关**：同路径 `http://127.0.0.1:3425/v1/models` 返回 `auto/hy4.1-flash` 等 id；`gpt-4o` 不存在。
- **本仓 0839**：`WF_MODEL` 只改 `DefaultModel`，不注册该 id。
- **本仓 0846**：`model.list` 只收集 config/env 里的静态 id。

小结：自定义 `OPENAI_BASE_URL` 必须问网关要目录，并把 `WF_MODEL` 注册进 provider。

## 3. wonderful 的 SOTA 设计 (Design)

1. 当 OpenAI 发现带有非空 `OPENAI_BASE_URL` 时，用该 key 请求 `GET {base}/models`（base 已含 `/v1` 则不再重复拼接）。解析 `data[].id`。
2. 把每个远端 id 注册为同一 openai provider 可调用模型（同一 `LanguageModel` / wire）。
3. 默认模型选择顺序：`WF_MODEL`（若有）→ 若远端列表不含厂商默认 `gpt-4o`，取列表第一项 → 否则保持 `gpt-4o`。
4. `WF_MODEL` 即使不在远端列表也要注册，以便用户指定网关别名。
5. `AvailableModels` / `model.list` 并入远端 id。
6. 远端请求失败时保持现有零配置行为，不阻断启动；真正调用时仍给出可读错误。
7. 不把密钥写入日志或配置文件。`tui/` 不直接打网关。

## 4. 接口与契约 (Interface & contracts)

```go
func DiscoverRemoteOpenAIModels(ctx context.Context, baseURL, apiKey string) ([]string, error)
```

不变量：(1) 假网关只提供 `auto/hy4.1-flash` 时，零配置默认模型不是 `gpt-4o`；(2) `WF_MODEL=auto/hy4.1-flash` 可被 `lookupModel` 找到；(3) `model.list` 含远端 id；(4) 官方默认 `OPENAI_BASE_URL` 为空时行为与 0839 相同。

## 5. 验证方法 (Verification)

- 单测：httptest `/v1/models`。
- 真实 magpie：零配置 + `WF_MODEL` 或仅 base URL 完成一轮 turn。

## 6. 测试方案 (Test plan)

- L1：`TestDiscoverFromEnvRegistersWFModel`
- L1：`TestCustomOpenAIBaseURLUsesRemoteModels`
- L2：`TestAvailableModelsIncludesRemoteGatewayIDs`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0861-1 | `WF_MODEL` 覆盖后该 id 已注册，Stream 不再报 unknown model | `TestDiscoverFromEnvRegistersWFModel` | ✅ |
| AC-0861-2 | 自定义 `OPENAI_BASE_URL` 且远端无 `gpt-4o` 时，默认模型取远端 id，`model.list` 含该 id | `TestCustomOpenAIBaseURLUsesRemoteModels`, `TestAvailableModelsIncludesRemoteGatewayIDs` | ✅ |
| AC-0861-3 | 真实 magpie 网关零配置（key + base URL）能完成一轮 TUI turn | 真实 PTY / live 探测 | ✅ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 现状 | wonderful（本 issue） |
|---|---|---|
| 自定义网关 | 默认 gpt-4o，WF_MODEL 未注册 | 读 `/v1/models`，注册远端 id 与 WF_MODEL |
| /model | 只看见 gpt-4o | 看见网关真实目录 |

## 9. 溯源 (Sources & traceability)

- https://platform.openai.com/docs/api-reference/models/list （2026-12-29）
- `internal/wfprovider/autodiscover.go:20` — OpenAI 默认 `gpt-4o`
- `internal/wfprovider/autodiscover.go:64` — `WF_MODEL` 只改 DefaultModel
- `internal/wfprovider/provider.go:147` — 未注册即 unknown model
- 真实探测 2026-12-29：magpie `/v1/models` 含 `auto/hy4.1-flash`，不含 `gpt-4o`

## 10. 风险与回滚 (Risks & rollback)

- 风险：远端目录很大 → `model.list` 仍返回 id 列表，picker 已有过滤。
- 回滚：去掉远端发现，恢复只注册厂商默认模型。
