# 015 — Prompt Wire Verification via MITM Gateway and grok-build Comparison

Date: 2026-12-25. Related: `0205-context-prompt`, `0101` message model, `0206` skills, `0203` memory.

## 1. Method: real requests through a local logging gateway

A local Node.js HTTP gateway (`127.0.0.1:18923`) intercepted `POST /v1/chat/completions`, persisted
every raw request body (with `authorization` redacted in logs) and streamed SSE responses, then
forwarded unchanged to `https://api.qnaigc.com/v1` (`qiniu/conatus-free`). `wf run` pointed its
`provider.goai` `base_url` at the gateway using a file-based `WF_CONFIG` and `api_key_env`.

Three scenarios were exercised against real model inference:
1. Multi-step tool turn (`read notes.txt`) followed by a cross-process resume on the same session id.
2. Parallel tool calls (two `read` calls in one model response).
3. `--plan` mode session.

## 2. What real traffic revealed (invisible to scripted fake providers)

Fake SSE providers emit canned `tool_calls` regardless of how the request is shaped, so they never
check whether the outbound message sequence is legal on a strict chat-completions gateway.

1. **Split assistant/tool-call wire messages (fixed).** Canonical `ItemAssistant` and each
   `ItemToolCall` were mapped 1:1 to `provider.Message{Role: assistant}` by `ToGoAIMessages`. Real
   requests contained consecutive `assistant` objects — one with text and none with a single
   tool call — for a single parallel batch. goai only runs `NormalizeToolMessages` on Anthropic and
   Bedrock, never OpenAI chat-completions.
   **Fix:** `ToGoAIMessages` (`internal/wfcore/message/goai_bridge.go`) now merges an assistant
   message with its consecutive `ItemToolCall` items into one assistant message (text/reasoning
   parts first, tool-call parts after), groups consecutive `ItemToolResult` carriers (goai expands
   each `PartToolResult`), and drops pure-reasoning/empty assistant bubbles that would serialize as
   `{}`-style objects on OpenAI-compatible wires. Empty `Arguments` default to `{}`.
   **Wire result after fix:** `[system, rc, user, assistant(text + 2 tool_calls), tool, tool]`, with
   exact `tool_call_id` pairing verified on every captured request.

2. **Dynamic context placement (improved).** `<runtime-context>` used to be appended after the
   user's prompt on every run, leaving the boilerplate block as the final message the model read
   before answering. `Session.Context()` (`internal/wfdurable/view.go`, `flatWithSeqs`) now keeps
   only the newest runtime-context block (log stays immutable for audit) and pins it immediately
   after `system` — the same slot as grok-build's `<user_info>` first-user-message prefix. The last
   user message on the wire is now always the user's real latest prompt.

3. **Verified stable across real processes.** Captured `system` sha256 for `gw-v2` was identical
   across the first run and the resumed run (`6a65f9f1bd12…`), exactly one `<runtime-context>`
   block per request, memory lines from `MEMORY.md` present inside `<runtime-context>`, native
   `tools` array populated (20 tools) with no duplicate text `## Tools` block, and Anthropic-style
   tag-neutralization applied to instruction files.

4. **Rate-limit retries observed.** Eight upstream HTTP `429` responses
   (`free_campaign_global_limit`) on the plan session were retried with backoff and succeeded on
   the ninth attempt (`200`). Retry layer is `provider.goai`'s typed policy (`WithMaxRetries(0)` on
   goai itself).

## 3. How grok-build assembles prompts

Sources (pinned in `refs/grok-build`):
- `crates/codegen/xai-grok-agent/src/prompt/context.rs` — `PromptContext` renders the system prompt
  from a base template (`PromptMode::Extend`) or caller template (`PromptMode::Full`), plus
  `prompt_body` and `TemplateOverride` (None / Codex apply-patch / Custom). `PromptAudience`
  switches primary vs subagent base templates (subagents get a compact template and no persona
  catalog).
- `crates/codegen/xai-grok-agent/src/prompt/user_message.rs` — `UserMessageContext` builds the
  **first user message prefix**: `<user_info>` (OS kernel/release, shell basename, cwd, git root,
  local date, terminals folder), `<rules>` (workspace vs user rules with `name` path attribute),
  budgeted `<agent_skill>` XML skill listing, and MCP server listing. Session-scoped fields are
  computed once at session start and again on compaction.
- `crates/codegen/xai-grok-shell/src/session/acp_session_impl/reminders.rs` — date-rollover
  `<system-reminder>`: the startup `<user_info>` date is deliberately left unchanged to preserve
  the prompt cache; when local midnight passes, a one-shot reminder announces the new date.
- `crates/codegen/xai-grok-sampling-types/src/conversation.rs` — `ConversationItem.system_reminder`
  and `user_meta` carry explicit `SyntheticReason` tags (`SystemReminder`, `CompactionMeta`,
  `LengthContinue`, `GoalSummary`, …) so downstream code never counts them as real user prompts or
  compacts them as primary signal.
- `crates/codegen/xai-grok-tools/src/reminders/mod.rs` — cross-cutting reminders appended to tool
  outputs (`LspDiagnosticsReminder`, `SkillDiscoveryReminder`, `TaskCompletionReminder`), with
  reported completion IDs tracked to avoid surfacing the same completion twice.
- `todo_gate` (`reminders.rs` in `acp_session_impl`): a pure function that nudges the model with a
  reminder and forces another turn when it tries to stop with pending or unbacked in-progress
  todos (capped per prompt).

## 4. Comparison and dispositions

| Area | grok-build | wonderful today | Disposition |
|---|---|---|---|
| System prompt freeze | Static base template + build-time sections; `<user_info>`/date in first user message | `FrozenPrefix` (identity/policy/AGENTS.md) + `CacheKey`/`PrefixHash` | On par |
| Dynamic preamble placement | `<user_info>` prefix in first user message | Newest `<runtime-context>` pinned right after `system` | Now aligned (this change) |
| Tool call grouping on wire | Typed per-backend serializer | Fixed to group assistant + tool calls on all wires | Fixed + wire test |
| Reminder tag injection | `neutralize_reminder_tags` on content and file path (any case, hyphen/underscore) | Only escaped leading `<` per line | **Fixed**: `neutralizeHarnessTags` in `wfprompt` |
| Date rollover | One-shot `<system-reminder>` after midnight, prefix stays cached | Date is in dynamic `<runtime-context>` (only updates when re-run appends a block) | `BF-0205-DATE-ROLLOVER` |
| Reminder classification | `SyntheticReason` enum on user items (skip for real-prompt counting) | Special-cased `ID == "runtime-context"` / `<runtime-state>` checks | `BF-0205-REMINDER-KIND` |
| Skill listing budget | Budgeted XML (`overflow_indicator` + explicit overflow row) | Token-count budget, rejects over-budget with `WF4105` | Keep ours (fail-closed is intentional); overflow row noted |
| Todo gate on stop | Pure gate nudges unfinished todos (capped) | None — agent stops when model emits no tool call | `BF-0205-TODO-GATE` |
| Cross-cutting tool reminders | LSP diagnostics / new-skill / background-task completion attached to tool outputs | `FollowUps`/`Reminders` on `ToolResult` seam exists; only shell uses it | Seam ready; producers can opt in without architecture change |

Regression tests added:
- `TestParallelToolCallsSerializeAsSingleAssistantTurn` (`tests/wfmessage/bridge_grouping_test.go`)
  drives `ToGoAIMessages` through goai's real serializer over HTTP to a local SSE server.
- `TestConsecutiveUsersStayDistinctOnOpenAI` (`tests/wfmessage/bridge_grouping_test.go`).
- `TestInstructionFilesNeutralizeInlineHarnessTags` (`tests/wfprompt/config_defaults_test.go`).
