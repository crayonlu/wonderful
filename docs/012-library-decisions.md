# 012 — Library decisions (candidates and defaults)

Status: accepted · 2026-12-20 · Go implementation · rules in `docs/009-engineering-standards.md`

> These are **default candidates**, not vendored dependencies. Before each module starts, confirm a
> library ADR per docs/009 (version, license, last release, govulncheck); versions come from
> `go.mod`/`go.sum`, not written here.

## Principles

- Default to an existing library; writing your own = write an ADR saying why no library exists.
- Model layer uses existing SDKs: **Go has official OpenAI / Anthropic SDKs** —
  `github.com/openai/openai-go` and `github.com/anthropics/anthropic-sdk-go`. Which one is decided in
  the 0103 implementation ADR; `Provider` is a <300-line thin adapter, no hand-written SSE /
  JSON repair / usage parsing. Retry is the exception: goai retries every 429 (including quota) and
  never retries a stream that dies mid-frame, so `provider.goai` runs a ~50-line typed policy
  (quota = fail fast, 429/5xx/transport = retry, no replay after emitted output) with goai's own
  retry disabled. See `issues/0901-testkit.md` deltas.
- Do not fork or rewrite a whole protocol because of a library bug; wrap first, file an issue.
- **Provider kinds are data, not code.** `provider.goai` ships one declarative table
  (`internal/wfprovider/kinds.go`) covering every provider package goai publishes (31 kinds), each
  declaring its default wire, accepted wires, accepted option keys, required options and builder.
  Adding a vendor means adding a table row; a typo'd option is `WF2007` instead of a silent no-op.
  The two exotic wire families (`google-interactions`, `pi-messages`) are now implemented in the
  local goai fork (`third_party/goai/provider/googleinteractions`, `third_party/goai/provider/pi`)
  from pi's protocol source and recorded fixtures; `google` + `wire = "google-interactions"` and
  `compat` + `wire = "pi-messages"` select them. All 13 wire families have fake fixtures asserting
  canonical text and normalized usage (`tests/wfprovider/wire_fixtures_test.go:TestWireFixtures`).
- **Prompt caching is the caller's job on Anthropic.** goai caches the system prompt automatically;
  conversation breakpoints must be requested. `provider.goai` marks the two most recent messages with
  `cache_control: ephemeral` (API limit is four per request) unless `prompt_cache = "off"`.

## Selection table (domain → candidate before writing your own)

| Need | First candidate (Go module) | Note |
|---|---|---|
| Platform | stdlib `net/http`, `context`, `log/slog` | no runtime dependency |
| OpenAI API | `github.com/openai/openai-go` | **official SDK** |
| Message/wire multi-provider adapter | `github.com/zendev-sh/goai` (chosen, ADR 0004) | 25+ providers, `provider.Message/Part`, MIT; 0103 `provider.goai` 的底层 |
| Telemetry (0003) | stdlib + `modernc.org/sqlite` already present; no OTel SDK | the OTLP mapping is a pure function (`OTelSpan`) exported as JSON, so the collector dependency family stays out of the static binary; grok-build pulls the full SDK |
| Remote execution (env.ssh) | system `ssh` (OpenSSH) | no Go SSH dependency; target is config, command is one argv to `sh -lc`, process-group kill on timeout. A Go SSH library would add a large dependency for one command channel |
| JavaScript engine (code mode) | `github.com/dop251/goja` | pure Go, no CGO, so `0310 tool.codemode` keeps the static binary; used only inside the sandboxed script tool |
| Google Gemini API | `google.golang.org/genai` | official SDK |
| Amazon Bedrock | `github.com/aws/aws-sdk-go-v2/service/bedrockruntime` | official SDK |
| Anthropic API | `github.com/anthropics/anthropic-sdk-go` | **official SDK** |
| SSE framing | SDK's own stream; else `github.com/r3labs/sse/v2` | never hand-write |
| JSON | stdlib `encoding/json` | |
| TOML | `github.com/pelletier/go-toml/v2` | config |
| YAML | `gopkg.in/yaml.v3` | SKILL.md frontmatter (0206) |
| image decode/resize | `golang.org/x/image` (+ stdlib png/jpeg/gif) | attachments (0207); no hand-written codecs |
| shadow git | `github.com/go-git/go-git/v5` | rewind snapshots (0503); never touches the user's .git |
| JSON Schema | `github.com/santhosh-tekuri/jsonschema/v6` | config/args schema |
| CLI args | `github.com/spf13/cobra` (or stdlib `flag`) | |
| Errors | stdlib `errors` / `fmt.Errorf("%w")` | WF codes added by us |
| Logging/tracing | stdlib `log/slog`, `go.opentelemetry.io/otel` | |
| Plugin registry | hand-rolled `wfcore` registry (`init()` register) | Go has no link-time inventory; explicit register |
| SQLite + FTS5 | `modernc.org/sqlite` (pure Go, CGO-free, includes FTS5) | session store (0105) + memory/session FTS |
| token estimation | calibrated weighted-byte estimator in `internal/wfcontext/tokens` (CJK-aware; provider usage calibrates ratio/overhead); Anthropic exact counts use the provider `count_tokens` endpoint | no tiktoken BPE tables: they are model-specific, cannot cover Anthropic/Bedrock/Google tokenizers, and would still need provider calibration. Estimates only drive `Projected`; billing reads provider usage (0201) |
| search | stdlib `path/filepath.WalkDir` + `github.com/bmatcuk/doublestar/v4` + `github.com/sabhiram/go-gitignore` | no hand-written glob |
| diff | `github.com/sergi/go-diff` (diffmatchpatch), `github.com/pmezard/go-difflib` | |
| git | `github.com/go-git/go-git/v5` | shadow-git rewind / worktree |
| file watch | `github.com/fsnotify/fsnotify` | |
| HTML→markdown | `github.com/JohannesKaufmann/html-to-markdown/v2` | web_fetch |
| cache (LRU+TTL) | `github.com/hashicorp/golang-lru/v2/expirable` | web_fetch URL cache |
| JSON path extraction | `github.com/tidwall/gjson` | web_search provider mapping |
| fuzzy match | `github.com/sahilm/fuzzy` | `tool.search` degraded ranking |
| bounded parallelism | `golang.org/x/sync/errgroup` (+`SetLimit`) | parallel tool batches, subagent fan-out |
| process group/signal | stdlib `os/exec` + `golang.org/x/sys/unix` | |
| PTY (test harness) | `github.com/creack/pty` | 0901 binary e2e; never hand-roll `openpty` |
| tests | stdlib `testing`, `github.com/stretchr/testify`, `github.com/google/go-cmp`, `pgregory.net/rapid`, `github.com/gkampitakis/go-snaps`, `github.com/rogpeppe/go-internal/testscript`, `net/http/httptest` | fake provider via `httptest` |
| benchmark | stdlib `testing.B` | |
| regex | stdlib `regexp` | |

## Modules explicitly "do not write yourself"

- **Model adapter** (0103): use `github.com/zendev-sh/goai` (ADR 0004) for multi-provider
  message/wire normalisation; official vendor SDKs are the fallback. `internal/wfcore/message` is
  the canonical model only; wire shapes stay inside the Codec adapter.
- **Tool search** (0304): stdlib `WalkDir` + `doublestar` + `go-gitignore`.
- **Tool edit diff** (0302): `go-diff` / `go-difflib`.
- **Web fetch** (0307): stdlib `net/http` + `html-to-markdown`; the SSRF policy and redirect rules are ours because no library encodes the fail-closed policy.
- **Web search** (0309): one `gjson` path-mapping adapter; vendor SDKs are not linked.
- **memory/session FTS** (0203/0204): `modernc.org/sqlite` FTS5 (no hand-rolled index).
- **Test harness fake HTTP/SSE server** (0901): mostly `net/http/httptest`.
- **benchmark** (1002): stdlib `testing.B`.

## Pending (needs a library ADR)

- Exact OpenAI/Anthropic SDK versions and usage (before 0103 implementation).
- Sandbox (0502): Linux Landlock (`golang.org/x/sys/unix`) and macOS `sandbox-exec` invocation.
- Image decode/scale (0207): `golang.org/x/image`.

## TUI / Client-Server UI (M7, ADR 0007 / ADR 0008 / ADR 0009，2026-12-27)

以下为 M7 选型候选（**尚未写入任何 `go.mod`**，实现对应 issue 时才引入，并须通过 `govulncheck` 与 `go-licenses` 复核传递依赖）。
版本、许可证与模块路径于 2026-12-27 经 pkg.go.dev 与 GitHub `go.mod`/`LICENSE`（@ tag）核实：

| 用途 | 选定候选（精确版本） | 许可证 / 要求 | 排除的候选与原因 |
|---|---|---|---|
| TUI 事件循环 | `charm.land/bubbletea/v2` v2.4.1 | MIT；`go 1.26.0`（我们 1.27.5 满足）；纯 Go 无 CGO | `github.com/charmbracelet/bubbletea` v1.3.11 已废弃；`github.com/.../bubbletea/v2` 非正式路径且 beta |
| 布局与样式 | `charm.land/lipgloss/v2` v2.1.1 | MIT；含 `Width`/`Place`/`JoinHorizontal` | tview（README 推荐 `@master`、非纯函数状态投影） |
| 输入框/列表组件 | `charm.land/bubbles/v2` v2.2.2 | MIT；复用 `sahilm/fuzzy`、`go-runewidth`、`uniseg` | 自写模糊匹配/编辑缓冲 |
| Markdown 渲染 | `charm.land/glamour/v2` v2.1.0 | MIT（goldmark + chroma，MIT 族，引入前复核全部传递许可） | `github.com/charmbracelet/glamour` v1.0.1 已废弃 |
| ANSI 安全截断 | `github.com/charmbracelet/x/ansi` v0.12.0 | MIT（仓库根 LICENSE 已核实） | 手写按字节截断（会破坏转义序列） |
| 底层屏幕缓冲（备选） | `github.com/gdamore/tcell/v2` v2.13.10 | Apache-2.0；仅在 bubbletea 后端出现阻塞缺陷时经适配层引入 | — |
| 模糊匹配 | 复用 `bubbles` 内置或已有 `github.com/sahilm/fuzzy` v0.1.3 | MIT（已在根 `go.mod`） | 自写打分器 |
| PTY 测试 | 复用已有 `github.com/creack/pty` v1.1.24 | MIT（已在根 `go.mod`） | Node/expect 外部依赖 |
| JSON Schema 校验 | 复用 `github.com/santhosh-tekuri/jsonschema/v6`（协议 schema 校验） | Apache-2.0（已在根 `go.mod`） | 自写 JSON 解析/校验 |
| Workspace SQLite | 复用 `modernc.org/sqlite` | BSD-3-Clause（已在根 `go.mod`） | 自写 SQL/存储格式 |
注：`x/ansi v0.12.2` 与 glamour 默认旧版 `ultraviolet` 在当前 proxy 上 sumdb 查询 Bad Gateway；锁 `ultraviolet v0.0.0-20261204153200-39a299002c94`（bubbletea v2.4.1 所依赖版本）。
