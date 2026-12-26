# BACKFILL — deferred verification / dependency work

Purpose: record work that is **not buildable now** because an upstream issue is not implemented, and
the exact trigger that brings it back. Design-level gaps are stated explicitly here; they are not a
reason to call a completed design "not SOTA".

Rules:

- Every entry has an ID, a blocker, a **callback trigger**, and the evidence that closes it.
- When the blocking issue is marked `done`, the entry is executed in the same or immediately next
  part and **removed from this file**; its test names and evidence stay in `WORKLOG.md` and `tests/`.
  Completed entries are pruned so this file only lists remaining work (external blockers and
  user-declined items).
- A part may be `SOTA-design` while a BF entry is open; it becomes `SOTA-verified` only when the
  evidence lands.
- This file is read in `AGENTS.md` and updated in the same commit as the part that creates/retires
  an entry.

## Open entries

| ID | Gap | Type | Blocked by | Callback trigger | Evidence to close |
|---|---|---|---|---|---|

## External blockers

| ID | Gap | Type | Blocked by | Callback trigger | Evidence to close |
|---|---|---|---|---|---|
| BF-D1.4 | compaction 保留事实召回 ≥ 参考（D1.4；`TestLiveProbeRecallAfterCompaction` 已就绪，live 默认 skip） | benchmark | 用户明确排除 claude/codex/pi-go 参考二进制对比，且 free 模型 `length` 截断与限流导致无稳定参考召回数 | 用户提供稳定 provider 额度与一份参考召回数后，运行 live 探针并对比 | 探针题召回记录 + 参考同场景对比 |
| BF-0207-TUI | TUI 对 live/resumed 附件渲染占位行 | implementation | 0801 deferred UI 属于 AGENTS.md 硬约束 4 明确排除的 UI/TUI 范围，且用户将 TUI 排在最后暂不做 | 0801 TUI 落地且用户明确批准后 | PTY 断言两种路径的占位行 |
| BF-D5.4 | 50 回合峰值 RSS ≤ 参考（D5.4） | benchmark | 用户明确排除 claude/codex/pi-go 参考二进制，缺少同 50 回合场景的参考 RSS 数值 | 用户提供一份同场景参考 harness 的峰值 RSS 测量 | 50 回合 RSS 对比 JSON |
| BF-1002-05 | scorecard 每条 D5 beat 都引用一个存在的 benchmark 结果 | verification | D5.4 参考 RSS 数缺失（见 BF-D5.4），D5.3/D5.5 已有结果文件 | BF-D5.4 的参考数补齐后 | `bench::test_scorecard_beats_cite_results` 对应的 D5.4 引用落地 |
| BF-D9.5 | 每次发布公开基准结果 | verification | `scripts/release.sh` 已生成并签名 benchmark JSON，但公开发布 GitHub Release 属外部发布动作，需用户确认；且 D5.4 参考数仍缺 | 用户发布带基准产物的公开版本且 BF-D5.4 补齐 | 公开 release 的 benchmark 结果 URL + 校验签名 |

## Declined (user decision)

Rows the user explicitly voted down or excluded. Kept here for auditability, not as open work.

| ID | Gap | Decision | Basis |
|---|---|---|---|
| BF-0103-CATALOG | full model catalog | 不做 | 13 项新功能表决第 11 项 = 0；当前仅 qiniu/conatus-free 配置 |
| BF-0201-COST | 成本账 `cost_micros` 与本地定价表 | 不做 | 13 项新功能表决第 10 项 = 0；按项目既有决定只算 token |
| BF-REF-KEYS | 除 qiniu 外的其他付费 provider key | 不需额外测试 | Anthropic-wire 子集已用本地网关桥接 qiniu 实测（BF-0201-COUNTTOKENS-LIVE）；用户明确排除 claude/codex/pi-go 二进制对比 |
