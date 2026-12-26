# 1001 — release: 发布工程（固定工具链 / 静态二进制 / 签名）

| 字段 | 值 |
|---|---|
| ID | 1001 |
| 插件 id | `release` |
| 插件类型 (PluginKind) | Tooling (release engineering) |
| 里程碑 | M6 |
| 优先级 | P1 |
| 状态 | done |
| depends-on | — |
| blocks | — |
| labels | `area:release`, `type:meta`, `d9` |

## 1. 背景与目标

wonderful 的价值主张之一是"单个静态 Go 二进制、无 Node 运行时、快冷启动"，供 CI/脚本/另一个 agent 直接驱动（`docs/000-vision.md`）。若发布物不可复现、依赖浮动工具链、二进制动态链接 libc、或没有校验和/签名，那么"单静态二进制"只是口号，"可复现"更无从谈起。发布工程把这条承诺**固化为可机械验证的产物**：固定工具链、静态链接、可复现构建、签名与校验和、版本与 release notes 切版。

目标：`go.mod` 的 `go 1.27` / `toolchain` 行固定工具链（`go env -w GOTOOLCHAIN=local`）；`CGO_ENABLED=0 go build` 产出单静态二进制；同输入可复现同字节；发布带 sha256 校验和与签名；版本号与 RELEASE_NOTES 按切版流程更新。

## 2. 参考实现剖析

- **grok-build**：`rust-toolchain.toml` 固定 `channel = "1.94.0"`、列 `rustfmt/clippy` 组件与两个 linux gnu target（`refs/grok-build/rust-toolchain.toml:1`）。README 的"Building from source"明确：Rust 工具链由 `rust-toolchain.toml` 固定、`rustup` 自动安装（`refs/grok-build/README.md:56`）；构建还需 DotSlash（下载 `bin/protoc`）与 protoc（`refs/grok-build/README.md:58`、`:70`）；支持 macOS/Linux 构建宿主、Windows 尽力而为（`refs/grok-build/README.md:75`）。其根 `Cargo.toml` 由脚本生成、视为只读（`refs/grok-build/README.md:108`），release 构建走 workspace profile。
- **grok-build（CONTRIBUTING）**：需要指出——`refs/grok-build/CONTRIBUTING.md:1` 只声明"不接受外部 PR"与 Apache-2.0 许可，**并不包含构建要求**；grok 的构建要求在 `README.md`。本 issue 据实记录这一差异，避免把治理文档误当构建文档。
- **pi**：以 TS 发布（`package.json`/npm），无静态二进制概念；其 `flake.nix`/`package.nix` 展示了"固定依赖 + 可在 Nix 下复现"的思路，可借鉴其"依赖锁定"哲学，但形态不同。
- **deepseek-harness**：有 Electron/桌面分发与 `patches/`（如 `@electron__osx-sign@1.3.3.patch`），说明其发布涉及签名，但体系庞大、非单二进制。可借鉴"签名是发布一环"，但反对其运行时包袱。
- **claude-code-analysis**：闭源分发，无本地可复现构建——正是我们要避免的黑盒。

小结：grok 展示了"固定工具链 + 明确构建依赖"的最小正例；wonderful 沿用其"硬固定工具链"思路（`go.mod` 的 `go 1.27` / `toolchain` 行 + `GOTOOLCHAIN`），并把"静态链接 + 可复现 + 签名"补齐到 grok 未公开的层面。

## 3. wonderful 的 SOTA 设计

- **固定工具链**：`go.mod` 的 `go 1.27` / `toolchain` 行硬固定工具链（当前 `go1.27`），本地 `go env -w GOTOOLCHAIN=local` 禁止自动切换，CI 与本地一致（本仓库 `go.mod:1`）。CI 启动即断言 `go version` 与固定值一致。
- **单静态二进制**：统一 `CGO_ENABLED=0 go build` 产出纯 Go 静态二进制（Linux 用 `GOOS=linux GOARCH=amd64`；macOS 无外部 `.dylib`）。发布后 `file`/`ldd` 断言"statically linked"或"no dynamic deps"。
- **可复现构建**：`CGO_ENABLED=0 GOFLAGS=-mod=readonly go build -trimpath -buildvcs=false -ldflags="-s -w -buildid="`（依赖由 `go.mod`/`go.sum` 锁定）+ `SOURCE_DATE_EPOCH` 固定时间戳；可选 `goreleaser` 统一多平台矩阵与校验和；两次独立构建产物 sha256 相同。
- **签名与校验和**：每个产物产出 `SHA256SUMS` 与 `minisign` 签名；安装脚本/CI 用公钥校验后才安装。
- **切版**：`version` 由 `-ldflags -X` 注入（源出 `internal/version`），`RELEASE_NOTES.md` 增段，`git tag vX.Y.Z`，发布物名带版本与 GOOS/GOARCH 平台对。
- 相对参考更强：grok 未公开"可复现 + 静态 + 签名"的完整链路；wonderful 把这三者做成 release 的硬门禁。

## 4. 接口与契约

```text
# go.mod（已存在，硬固定 go 1.27；必要时用 toolchain 行锁定补丁版本）
module github.com/crayonlu/wonderful

go 1.27
# toolchain go1.27.0
```

```sh
# 固定构建参数（收敛可复现性）
CGO_ENABLED=0 GOFLAGS=-mod=readonly go build -trimpath -buildvcs=false \
  -ldflags="-s -w -buildid=" ./cmd/wf
# 可选：goreleaser release --clean 统一多平台产物、SHA256SUMS 与签名
```

```sh
# scripts/release.sh <version>
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOFLAGS=-mod=readonly go build -trimpath -buildvcs=false \
  -ldflags="-s -w -buildid= -X main.version=<version>" -o dist/wf-<version>-linux-amd64 ./cmd/wf
sha256sum dist/wf-<version>-linux-amd64 > dist/wf-<version>-linux-amd64.SHA256SUMS
minisign -Sm dist/wf-<version>-linux-amd64
```

不变量：`-mod=readonly`（`GOFLAGS`）必选；两次构建同一 `git` 提交 + 相同 `SOURCE_DATE_EPOCH` ⇒ 相同 sha256；发布物必须附带 `SHA256SUMS` 与 `.minisig`。

## 5. 验证方法

CI 中"构建两次、比对哈希"证可复现；`file dist/wf` 断言静态链接；`ldd`（Linux）断言"not a dynamic executable"；用公钥 verify 签名；用 `git describe --tags --exact-match` 断言 tag 与构建版本（`internal/version` / `-ldflags -X`）一致；`RELEASE_NOTES.md` 断言含该版本段。

## 6. 测试方案

- L1 配置断言：`toolchain_channel_is_pinned`、`release_profile_is_reproducible`。
- L4 构建 e2e：`release_build_is_locked`、`release_binary_is_static`、`release_reproducible_double_build`。
- L4 制品：`release_checksums_present`、`release_signature_verifies`、`release_tag_matches_version`、`release_notes_has_section`。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-1001-1 | `go.mod` 固定 `go 1.27` / `toolchain go1.27.5` 且 CI `go version` 与之一致 | `TestToolchainPinned` | ✅ |
| AC-1001-2 | 发布二进制为静态链接（Linux `ldd` 无动态依赖 / macOS 无第三方 `.dylib`） | `TestReleaseBinaryIsStatic` | ✅ |
| AC-1001-3 | `-mod=readonly` 构建成功，且两次独立构建 sha256 相同（可复现） | `TestReleaseProfileIsReproducible` | ✅ |
| AC-1001-4 | 每个产物附带 `SHA256SUMS` 与可 verify 的 Ed25519 签名（纯 Go `cmd/wfsign`，无需外部工具） | `TestChecksumsAndSignature` | ✅ |
| AC-1001-5 | `git tag` 与构建版本（`internal/wf.Version`）一致，`RELEASE_NOTES.md` 含该版本段 | `TestTagAndReleaseNotes` | ✅ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D9.4（Reproducible release：pinned toolchain、single static binary、signed）。参考里 pi 无静态二进制、claude-code 闭源不可复现、dsh 运行时庞大、grok 公开了固定工具链但未公开可复现/签名链路。wonderful 把 D9.4 的四要素（pinned/static/reproducible/signed）全部做成 release 硬门禁，是唯一可让第三方**独立复算字节并校验签名**的实现。

## 9. 溯源

- `refs/grok-build/rust-toolchain.toml:1` — 固定 `channel = "1.94.0"` + 组件 + targets。
- `refs/grok-build/README.md:56` — Rust 工具链由 `rust-toolchain.toml` 固定、rustup 自动安装。
- `refs/grok-build/README.md:58` — 构建需 DotSlash。
- `refs/grok-build/README.md:70` — protoc 通过 DotSlash/`$PROTOC`。
- `refs/grok-build/README.md:75` — macOS/Linux 支持、Windows 尽力而为。
- `refs/grok-build/README.md:108` — 根 `Cargo.toml` 生成、视为只读。
- `refs/grok-build/CONTRIBUTING.md:1` — 只含治理/许可，**不含**构建要求（据实记录差异）。
- `go.mod:1` — 本仓库固定 `go 1.27`（仓库内文件引用）。
- `go.mod` / 构建标志 — 本仓库 release 构建（`CGO_ENABLED=0`/`-trimpath`/`-ldflags="-s -w -buildid="`）（仓库内文件引用）。

### 落地记录（2026-12-27）

- `go.mod` 固定 `go 1.27` + `toolchain go1.27.5`；CI `setup-go` 用 `1.27.5` 并断言 `go version` 与
  `GOTOOLCHAIN=local`。`internal/wf.Version` 改为 `var` 以便 `-ldflags -X` 注入版本。
- `scripts/release.sh <vX.Y.Z>` 用 `CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local`、
  `-trimpath -buildvcs=false -ldflags='-s -w -buildid= -X ...Version=<version>'` 独立构建两次并
  比对 sha256，产出 `dist/wf-<version>-<os>-<arch>`、`SHA256SUMS` 与 Ed25519 签名。
- 签名用纯 Go `crypto/ed25519` 的 `cmd/wfsign`（gen-key/sign/verify），不依赖未安装的 minisign；
  签名校验失败即中止发布。`RELEASE_NOTES.md` 增加 `## v0.0.0` bootstrap 段。

## 10. 风险与回滚

- 风险：`CGO_ENABLED=0` 下纯 Go DNS 解析器对某些环境的行为不同。缓解：CI 在 `CGO_ENABLED=0` 产物上跑核心 e2e；对需 cgo/glibc 的场景另出 cgo 构建。
- 风险：工具链硬固定导致安全补丁滞后。缓解：建立"季度评审 Go 工具链（`go.mod` 的 `go`/`toolchain` 行）"的流程，升级走一次完整回归而非随手改。
- 回滚：发布脚本与 `go.mod` 属仓库基础设施，无运行时回滚；若某版本产物有问题，保留上一版 tag 与制品即可回退分发。后续项：cross-compile matrix（Go `GOOS/GOARCH`：linux/amd64、linux/arm64、darwin/arm64）与 SBOM 生成。
