# 0839 — provider.zero-config-and-init: 零配置环境变量自动发现与 wf init 向导

> M9 — 真实可用性 & 日常主力闭环（遵循 `docs/004` spec-first 与 `docs/011` 模块边界）。

| 字段 | 值 |
|---|---|
| ID | 0839 |
| 插件 id | `provider.zero-config-and-init` |
| 插件类型 (PluginKind) | Provider Discovery & Onboarding CLI |
| 里程碑 | M9 |
| 优先级 | P0 |
| 状态 | proposed |
| depends-on | 0002, 0103, 0505 |
| blocks | 0840, 0843 |
| labels | `type:plugin`, `area:ux`, `priority:P0` |
| 复用 (reuse) | 复用 `internal/wfprovider` 现有 31 厂商注册表与 `pelletier/go-toml/v2`，零新依赖 |

## 1. 背景与目标 (Problem)

目前新用户安装了 `wf`/`wf-server`/`wf-tui` 后，即便环境变量里已经设置了 `OPENAI_API_KEY`、`ANTHROPIC_API_KEY`、`DEEPSEEK_API_KEY`、`GEMINI_API_KEY`、`OPENROUTER_API_KEY` 或 `OLLAMA_HOST`，只要没手写复杂的 `~/.wonderful/config.toml`（`[plugins.options.provider.goai.providers.*]`），运行 `wf run` 或在 `wf-tui` 新建会话就会直接报错 `WF2001: no model selected`。同时仓库没有 `wf init` 引导命令，用户无法在 10 秒内生成合法配置。

## 2. 参考实现剖析 (How the references do it)

- **claude-code / grok-build / pi**：[unverified]（`refs/` 未 materialize；业界通用体验是：显式配置文件优先，缺失时按标准厂商环境变量自动发现默认 provider/model，并提供一行 `init` 命令写出配置文件）。
- **本仓既有基础**：`internal/wfprovider/config.go:154` 的 `InitFromEnv` 与 `internal/wfrun/run.go:224` 的 `resolveModelFor` 已经集中处理了配置加载和模型解析；`internal/wfprovider/kinds.go` 已声明全部厂商构建器。

小结：保持**显式 `config.toml` / `WF_CONFIG` 绝对优先**（不破坏任何既有测试与策略锁），仅在无显式 provider 配置时走确定性的环境变量自动发现，并补齐 `wf init`。

## 3. wonderful 的 SOTA 设计 (Design)

1. **确定性环境变量自动发现（`internal/wfprovider/autodiscover.go`）**：
   - 新增 `DiscoverFromEnv(getenv func(string) string) *ProviderConfig`，仅当显式配置无任何 `Providers` 时作为回退启用；支持显式禁用 `WF_NO_AUTODISCOVER=1`（保持负向测试可控）。
   - 按固定优先顺序探测（均可配合可选 `*_BASE_URL` / `WF_MODEL` 覆盖）：
     1. `ANTHROPIC_API_KEY` → `kind="anthropic"`, `model="claude-sonnet-4-5"`（可选 `ANTHROPIC_BASE_URL`）
     2. `OPENAI_API_KEY` → `kind="openai"`, `model="gpt-4o"`（可选 `OPENAI_BASE_URL`）
     3. `DEEPSEEK_API_KEY` → `kind="deepseek"`, `model="deepseek-chat"`（可选 `DEEPSEEK_BASE_URL`）
     4. `GEMINI_API_KEY` / `GOOGLE_API_KEY` → `kind="google"`, `model="gemini-2.5-pro"`
     5. `OPENROUTER_API_KEY` → `kind="openrouter"`, `model="anthropic/claude-sonnet-4.5"`
     6. `XAI_API_KEY` → `kind="xai"`, `model="grok-3"`
     7. `OLLAMA_HOST` → `kind="ollama"`, `base_url=$OLLAMA_HOST`, `model="qwen2.5-coder"`
   - 若多个 key 同时存在，全部注册进 `Providers`（用户在 `/model` 可随时切换），`DefaultModel` 取首个或 `WF_MODEL`。
   - **零明文密钥**：生成的 `ProviderSpec` 只填 `APIKeyEnv`，遵循 `0505` 凭据红线。
2. **接入 `InitFromEnv` 与 `resolveModelFor`**：
   - `wfprovider.InitFromEnv` 在 `path == ""` 或配置文件 `len(cfg.Providers) == 0` 时，尝试 `DiscoverFromEnv` 并调用 `Configure`；
   - `wfrun.resolveModelFor` 在无显式 flag 且配置文件未指定模型时，回退 `DiscoverFromEnv` 的 `DefaultModel`；仍无任何配置时给出清晰操作提示：`set OPENAI_API_KEY / ANTHROPIC_API_KEY or run 'wf init'`。
3. **`wf init` 配置生成命令（`internal/wfcli/init.go`）**：
   - 支持非交互与交互两种模式：`wf init [--provider <kind>] [--model <id>] [--base-url <url>] [--api-key-env <ENV>] [--output <path>] [--force] [--non-interactive]`。
   - 默认写入 `$WF_HOME/config.toml`（否则 `~/.wonderful/config.toml`），权限 `0600`；若文件已存在且未传 `--force` 拒绝覆盖以防误删用户配置。
   - 写出的 TOML 绝不含明文密钥（只写 `api_key_env = "..."`），且写出前经过 `wfprovider.LoadProviderConfig` 校验确保 100% 合法！

## 4. 接口与契约 (Interface & contracts)

```go
// internal/wfprovider/autodiscover.go
func DiscoverFromEnv(getenv func(string) string) *ProviderConfig

// internal/wfcli/init.go
func runInit(args []string, stdin io.Reader, stdout, stderr io.Writer) int
```

不变量：(1) 显式 `config.toml` 存在任意 provider 时，自动发现绝不覆盖用户配置；(2) `wf init` 写出的文件权限为 `0600`、零明文密钥、且可被 `LoadProviderConfig` 直接解析；(3) 无任何 env key 且无 config 时仍返回带清晰 `Hint` 的 `WF2001`。

## 5. 验证方法 (Verification)

- L1 单测覆盖 7 种环境变量自动发现顺序、`OPENAI_BASE_URL`/`WF_MODEL` 覆盖、显式 config 优先、无 key 返回 nil；
- L2 CLI 测试验证 `wf init --non-interactive` 写出合法 `0600` TOML、不覆写既有文件、带 `--force` 可覆盖且 `wf config validate` / `LoadProviderConfig` 通过；
- L3 假 provider 集成测试验证仅凭 `OPENAI_API_KEY=test OPENAI_BASE_URL=<httptest>` 零配置文件即可完成完整 `wfrun.Run` 对话！

## 6. 测试方案 (Test plan)

- L1：`TestDiscoverFromEnvPrecedenceAndOverrides`、`TestExplicitConfigWinsOverAutoDiscover`
- L2：`TestWFInitGeneratesValidConfigWithoutPlaintextSecrets`
- L3：`TestZeroConfigRunWithOpenAIEnvVars`

## 7. 验收标准 (Acceptance criteria)

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0839-1 | 常见厂商环境变量（Anthropic/OpenAI/DeepSeek/Gemini/OpenRouter/xAI/Ollama）均可零配置自动发现并支持 `*_BASE_URL` 与 `WF_MODEL` | `TestDiscoverFromEnvPrecedenceAndOverrides` | ⬜ |
| AC-0839-2 | 显式 `config.toml` 存在 provider 配置时，自动发现绝不覆盖；无任何配置时返回清晰引导 | `TestExplicitConfigWinsOverAutoDiscover` | ⬜ |
| AC-0839-3 | `wf init` 生成 `0600` 合法 TOML（无明文密钥），保护已有文件不被误覆盖 | `TestWFInitGeneratesValidConfigWithoutPlaintextSecrets` | ⬜ |
| AC-0839-4 | 仅设置 `OPENAI_API_KEY` + `OPENAI_BASE_URL`（无 `config.toml`）即可端到端完成一次真实 turn | `TestZeroConfigRunWithOpenAIEnvVars` | ⬜ |

## 8. 为什么这是 SOTA (Why this is SOTA)

| 轴 | 强制手写 20 行 TOML | wonderful（本 issue） |
|---|---|---|
| 上手时间 | 5–10 分钟查文档配 TOML | 0 秒（已有 env key 直接可用）或 10 秒（`wf init`） |
| 密钥安全 | 常把 key 明文写进配置 | 严格 `api_key_env` / 凭据引用，零明文落盘 |

## 9. 溯源 (Sources & traceability)

- `internal/wfprovider/config.go:154` — 当前仅读 `WF_CONFIG` 的 `InitFromEnv`。
- `internal/wfrun/run.go:224` — 当前 `resolveModelFor`。
- `internal/wfconfig/types.go:88` — `~/.wonderful/config.toml` 默认路径。
- [unverified] 未 materialize `refs/`，需求直接来自本仓冷启动链路实查。

## 10. 风险与回滚 (Risks & rollback)

- 风险：已有负向单测预期「无 `WF_CONFIG` 时 `resolveModelFor` 报 `WF2001`」若宿主机设置了 `OPENAI_API_KEY` 可能受影响 → 测试可通过 `WF_NO_AUTODISCOVER=1` 或清 env 隔离，并实跑全量 `go test ./...` 确认零回归。
- 回滚：设置 `WF_NO_AUTODISCOVER=1` 立即关闭自动发现。
