# 0902 — docs.lint: 文档/引用 lint + issue 规格 lint

| 字段 | 值 |
|---|---|
| ID | 0902 |
| 插件 id | `docs.lint` |
| 插件类型 (PluginKind) | Tooling (docs & spec lint) |
| 里程碑 | M1 |
| 优先级 | P2 |
| 状态 | proposed |
| depends-on | — |
| blocks | — |
| labels | `area:quality`, `type:meta`, `d9` |

## 1. 背景与目标

"文档=事实"是 wonderful 的核心质量承诺（`docs/007-references.md` 的引用契约）。但承诺若靠人自觉，必然腐烂：有人改了 issue 章节、有人删了一行代码导致 `refs/...:<line>` 漂移、有人写了断链的相对路径。必须用脚本把"文档正确"变成 CI 的机械门禁。

目标：提供两个 lint——(1) `scripts/check-issues.sh` 校验每个 issue 规格必含规定章节 + 非空 AC 表 + 至少一条引用；(2) `scripts/check-docs.sh` 解析所有 `refs/<repo>/<path>:<line>`（路径存在、行号 ≤ 文件行数）与相对 md 链接（目标存在）；并在 CI 接入、增加"引用漂移检测"（LOCK.json 的 SHA 与 refs 实际 checkout 不一致时给出提示）。

## 2. 参考实现剖析

本 issue 的参考就是**本仓库已有的脚本**（这是"引用漂移"元问题的自指：我们要 lint 的正是这些脚本未来要扩展的能力）。

- **`scripts/check-issues.sh`**：定义 `required=( ... )` 章节数组（`scripts/check-issues.sh:14`），逐文件 `grep -qF` 检查；用 `grep -cE '^\| AC-'` 统计 AC 行，要求 ≥1（`scripts/check-issues.sh:32`）；要求文件里至少出现一条 `refs/...|http...|[unverified]` 引用（`scripts/check-issues.sh:40`）。缺口：只查一级"是否存在"，不校验首行 `# NNNN — 标题` 的 em dash、不校验元数据表必备行、不校验 AC 表头 `| AC |` 之外的结构。
- **`scripts/check-docs.sh`**：用 `grep -rhoE 'refs/...:[0-9]+'` 收集引用（`scripts/check-docs.sh:12`），逐条检查文件存在与行号 ≤ `wc -l`（`scripts/check-docs.sh:29` 的 `LINE OOR`）；再用一段 `grep -oE '\]\([^)]+\.md...\)'` 检查相对 md 链接目标存在（`scripts/check-docs.sh:34`）。缺口：不校验 `refs/LOCK.json` 的 SHA 与 checkout 是否一致（无法发现"克隆换了 SHA 但行号没跟"），也不在 refs 未 materialize 时区分"跳过"与"应失败"。
- **`docs/005-testing-and-verification.md:92`** 已把这两个脚本列入 CI 门禁（`scripts/check-issues.sh`、`scripts/check-docs.sh`），`docs/007-references.md:6` 定义引用契约、`:13` 说明 `check-docs.sh` 按 pinned SHA 解析并在缺失/越界时失败。
- **对照**：grok/pi/dsh 均无等价的"文档引用行级校验"门禁，最多是 markdown link checker（只查链接存在、不查行号、不与 pinned SHA 绑定）。这正是 wonderful 可领先的点。

小结：现有脚本已抓住 80%（章节存在 + 引用可解析 + 链接存在）。本 issue 补齐剩余 20%：首行格式、元数据必备行、AC 表结构、SHA 漂移检测、CI 严格化。

## 3. wonderful 的 SOTA 设计

- 扩展 `check-issues.sh`：新增校验首行匹配 `^# [0-9]{4} — .+`（em dash `—`）；元数据表必须含 `里程碑/优先级/状态` 行且值形如 `M[0-9]/P[0-9]/proposed`；AC 表头含 `| AC |` 且至少有 `| AC-` 行且状态列均为 `⬜`/`✅`/`🟡`。
- 扩展 `check-docs.sh`：
  - 引用解析保持（路径 + 行号），并把"refs 未 materialize"从"静默跳过"改为"按 `WF9xxx` 明确报错或显式 `--allow-missing-refs`"。
  - **引用漂移检测**：读 `refs/LOCK.json` 的每 repo SHA，与 `refs/<repo>` 的实际 `git rev-parse HEAD` 比对；不一致时打印"line numbers may drift, re-baseline per docs/007"并失败（除非 `--allow-drift`）。
  - 相对 md 链接检查保持。
- 统一退出码：存在任一违规 → 非 0；CI 直接以退出码判定。
- 相对参考更强：把"引用可溯源"从"人工复核"升级为"行级 + SHA 级机械校验"，任何一行 drift 都会红。

## 4. 接口与契约

```sh
# scripts/check-issues.sh [--strict]
#   exit 0 = 全部 issue 合规；非 0 = 有违规（打印 MISSING[...]/NO AC ROWS/...）

# scripts/check-docs.sh [--allow-missing-refs] [--allow-drift]
#   exit 0 = 所有 refs/<repo>/<path>:<line> 解析成功、相对链接存在、LOCK SHA 一致
```

约定：
- 每个 `issues/NNNN-*.md` 必含十个二级标题（`## 1. 背景与目标` … `## 10. 风险与回滚`）。
- 每个 `refs/<repo>/<path>:<line>` 的 `line` ≤ `wc -l <path>`。
- `refs/LOCK.json` 的 SHA == refs checkout 的 HEAD（否则 drift）。

## 5. 验证方法

对 lint 本身写"负例"测试：构造缺章节、缺 AC、越界引用、断链、SHA 漂移的临时目录/夹具，断言脚本以非 0 退出并打印对应错误串；对"合规"夹具断言退出 0。CI 中把两个脚本作为独立 job 运行，任一红即阻止合并。

## 6. 测试方案

- L1 脚本单测（用 `bats`/shell `set -e` 断言）：`checkissues_missing_section_fails`、`checkissues_no_ac_rows_fails`、`checkissues_missing_citation_fails`、`checkissues_bad_title_dash_fails`。
- L1：`checkdocs_line_oor_fails`、`checkdocs_broken_relative_link_fails`、`checkdocs_missing_refs_file_fails`、`checkdocs_lock_sha_drift_fails`。
- L2 正例：`checkissues_ok_on_all_issues`、`checkdocs_ok_on_repo`。
- CI 集成：`ci_runs_both_lints`（在 workflow 中作为门禁 job）。

## 7. 验收标准

| AC | 可测判据 | 验证 | 状态 |
|---|---|---|---|
| AC-0902-1 | 缺任一规定二级标题时 `check-issues.sh` 非 0 并打印 `MISSING[...]` | `docs_lint::test_checkissues_missing_section` | ⬜ |
| AC-0902-2 | issue 无 `| AC-` 行时 `check-issues.sh` 非 0 | `docs_lint::test_checkissues_no_ac_rows` | ⬜ |
| AC-0902-3 | 首行非 `# NNNN — 标题`（无 em dash）时失败 | `docs_lint::test_checkissues_bad_title` | ⬜ |
| AC-0902-4 | `refs/...:<line>` 行号越界时 `check-docs.sh` 打印 `LINE OOR` 并非 0 | `docs_lint::test_checkdocs_line_oor` | ⬜ |
| AC-0902-5 | 相对 md 链接目标缺失时 `check-docs.sh` 非 0 | `docs_lint::test_checkdocs_broken_link` | ⬜ |
| AC-0902-6 | `refs/LOCK.json` SHA 与 checkout HEAD 不一致时报告 drift 并非 0（除非 `--allow-drift`） | `docs_lint::test_checkdocs_lock_sha_drift` | ⬜ |
| AC-0902-7 | 合规仓库/issue 上两脚本退出 0 | `docs_lint::test_lints_pass_on_repo` | ⬜ |

## 8. 为什么这是 SOTA

对应 `docs/006-sota-scorecard.md` D9.3（Docs = fact：每条 `refs/...:line` 在 pinned SHA 下可解析）。参考四家均无行级引用校验，更没有 SHA 级漂移检测；它们把"文档正确"留给人。wonderful 把这一维做成**机械门禁**：章节、AC 表、引用行号、LOCK SHA 四层全部脚本化，是唯一能让"文档=事实"可 CI 证明的实现。

## 9. 溯源

- `scripts/check-issues.sh:14` — 规定章节数组 `required=(...)`。
- `scripts/check-issues.sh:32` — `grep -cE '^\| AC-'` 统计 AC 行。
- `scripts/check-issues.sh:40` — 要求至少一条引用/`[unverified]`。
- `scripts/check-docs.sh:12` — 收集 `refs/...:<line>` 引用。
- `scripts/check-docs.sh:29` — `LINE OOR` 行号越界检查。
- `scripts/check-docs.sh:34` — 相对 md 链接检查。
- `docs/005-testing-and-verification.md:92` — 两脚本作为 CI 门禁。
- `docs/007-references.md:6` — 引用契约（`refs/<repo>/<path>:<line>`）。
- `docs/007-references.md:13` — `check-docs.sh` 按 pinned SHA 解析、缺失/越界失败。

## 10. 风险与回滚

- 风险：`--allow-drift`/`--allow-missing-refs` 被滥用为绕过门禁。缓解：这两个开关只允许在本地开发用；CI 默认严格、不带开关。
- 风险：正则在极端路径（含空格/Unicode 文件名）下漏判。缓解：路径采集优先用 `git ls-files` 而非纯正则；对含空格路径单独用例。
- 回滚：lint 是 CI 脚本，不做为可禁用插件；若某规则误伤，降级为 warning（打印但 exit 0）并开 issue 修规则，不直接删检查。后续项：把引用漂移检测接入 `./refs/clone.sh` 的 re-baseline 流程（docs/007 §"Re-baselining"）。
