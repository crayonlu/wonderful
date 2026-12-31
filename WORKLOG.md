# Worklog — what the AI did

This is an **append-only log of AI work**, not a release changelog. It exists so work can be
resumed from any machine or directory: a fresh agent reads the top entries and knows what was
already done, where, and what is next. Rules: `docs/004-spec-driven-development.md` § Worklog
protocol. Release notes (if ever needed) live separately in `RELEASE_NOTES.md`.

Format per entry (newest first; entries are append-only):

```
## YYYY-MM-DDTHH:MMZ — <agent/model> — <one-line summary>
- Where: <dir> · <branch> · <short sha>
- Did: ...
- Verified: ...
- Next: ...
```

---

## 2026-12-31T09:10Z — Agent — Land fork, session slash commands, and TUI key parity

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Merged swarm worktrees for `0873`–`0882`. `Manager.Fork` copies a flushed session DB; `_com.wonderful/session/fork` allocates a new id and refuses busy sessions. TUI `/fork` `/clone` `/delete` `/sessions` `/home` `/welcome` `/undo` `/title` stay local, unknown `/command` shows `Unknown command`, and empty-prompt `!`, scrollback `v`, Ctrl+;/Ctrl+', session Ctrl+T, vim `r`, and Shift+Tab plan mode landed. Submit now clears a stale notice so a later `/fork` is not mistaken for the previous unknown slash.
- Verified: named AC tests passed; `go test -race ./...` passed in the root, `server/`, and `tui/` modules. PTY `/delete` and unknown slash passed at 215×59 and 40×20. Live magpie 215×59 completed a turn, rejected `/not-a-real-command`, and `/fork` produced `2 idle` on the dashboard. Size-matrix and live gateway render also passed.
- Next: watch CI on the pushed commit.

## 2026-12-31T08:05Z — Agent — Keep failure banners when working roster arrives late

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: CI `tui (macos-latest)` failed `TestPTYE2EFailureRecoveryClearsErrorBanner` because a prompt error could arrive before the roster `working` snapshot, so the later idle transition cleared the banner. Landed `0872`: snapshot `errorSeq` at prompt submit and do not overwrite that snapshot on a late `working` update.
- Verified: `TestErrorBannerSurvivesLateWorkingSnapshot`, `TestAppErrorBannerClearsAfterSuccessfulTurn`, and the PTY recovery test passed locally.
- Next: push the race fix and re-watch CI.

## 2026-12-31T07:50Z — Agent — Scrollback copy, session export, and history panel

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Live 215×59 probing found `/export` leaking to the model, scrollback `y` doing nothing useful, and empty-prompt Up recalling history with no visible list. Landed `0869` so scrollback `y` copies the last assistant reply. Landed `0870` so `/export` writes Markdown and never becomes a prompt. Landed `0871` so empty-prompt Up opens a `Prompt history` panel.
- Verified: named AC tests passed; `go test -race ./...` passed in the root and `tui/` modules. Live 215×59 magpie PTY opened Prompt history, copied with `y`, and wrote `wonderful-export.md`.
- Next: remaining gaps include real `/fork` (current `session.fork` only records lineage) and `/delete`.

## 2026-12-31T07:35Z — Agent — Prompt stash, searchable help, thinking expand, PTY RI

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Landed `0865` Ctrl+S/Alt+S per-session draft stash with a `Stashed` composer caption and restore-after-send. Landed `0866` type-to-filter help. Landed `0867` scrollback Ctrl+E expands thinking only and drops follow-tail; prompt Ctrl+E still jumps to end of line. Landed `0868` because stash restore emits `ESC M` and the PTY grid had been ignoring reverse index, which made a correct restore look corrupted.
- Verified: named AC tests passed; `go test -race ./...` passed in the root, `server/`, and `tui/` modules. Live 215×59 magpie PTY stashed and restored `STASH_LIVE_DRAFT`, showed thinking, then Ctrl+E expanded the reasoning and stopped follow-tail.
- Next: keep closing remaining Grok gaps such as prompt history panel and copy-block.

## 2026-12-31T07:20Z — Agent — Stream reasoning live and widen desktop TUI chrome

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Live magpie `stream-json` previously emitted only `text_delta` because the engine accumulated `Delta.Reasoning` without publishing it. Landed `0863`: `ThinkingDelta` marshals as `thinking_delta`, the turn loop forwards each non-empty reasoning chunk, and server projection already maps that to `agent_thought_chunk`. Landed `0864`: user transcript rows paint a full-width theme band, overlays grow to 140 columns on terminals ≥120, and PTY e2e asserts thinking at 215×59 and 40×20 plus a desktop `/model` card wider than 84.
- Verified: named AC tests passed; `go test -race ./...` passed in the root, `server/`, and `tui/` modules. Live magpie `wf run --output-format stream-json` emitted 7 `thinking_delta` events. A real 215×59 PTY against magpie showed `· thinking: …` then `LIVE_TUI_OK`, and `/model` rendered a card wider than the old 84-col cap.
- Next: continue remaining Grok TUI gaps (prompt stash, searchable help) after this lands.

## 2026-12-31T06:55Z — Agent — Live PTY uses the real desktop size 215×59

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: The live gateway render had been using 120×36, which is smaller than this machine's actual terminal. Remeasured local ttys: desktop sessions are `215×59` at `3225×2065` px. Updated `0862` so live render runs at `215×59` and `40×20`.
- Verified: `TestPTYE2ELiveGatewayRender` passed at `215×59` and `40×20`. A zero-config live PTY at `215×59` showed the assistant line `PC_SIZE_OK` with the boxed composer intact.
- Next: commit and push the desktop live-size correction.

## 2026-12-29T14:48Z — Agent — Live gateway models and PTY size matrix (0861–0862)

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Real-path probe against the local OpenAI-compatible gateway showed zero-config still defaulted to `gpt-4o`, and `WF_MODEL` was not registered. Landed `0861`: custom `OPENAI_BASE_URL` now reads `GET /v1/models`, registers remote IDs plus `WF_MODEL`, and picks a remote default when `gpt-4o` is absent. Landed `0862`: PTY e2e now runs 215×59, 63×55, 80×24, 40×20, 48×28 and 72×22, plus an optional live-gateway render at 120×36 and 40×20.
- Verified: `go test -race ./tests/wfprovider ./tests/wfrun` and `(cd tui && go test -race ./tests/e2e ./tests/app)` pass; `check-issues` (109), `check-docs` (865), `check-file-size`, `check-ac-tests` (885). Live PTY with only gateway base URL + key completed turns at 120×36 and 40×20, including a zero-config run with no `WF_MODEL`. Size-matrix fake-SSE renders passed at every listed viewport.
- Next: commit and push `0861`–`0862` to `origin/main`.

## 2026-12-29T14:10Z — Agent — Real PTY e2e gate and defects it found (0857–0860)

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Ran a real `wf-tui` 120×36 PTY against a real `wf-server` and a fake OpenAI SSE provider. Model/`View()` tests were green, but the PTY loop found three product bugs and one harness gap. Landed:
  - `0858`: `session/load` now clears cached entries before Seq==0 replay, so Ctrl+R resume no longer duplicates the transcript.
  - `0859`: Dashboard `/quit` and `/exit` quit instead of becoming `Search: quit`; Dashboard Ctrl+P palette can filter and run `/quit`.
  - `0860`: a successful turn returning the session to idle clears the previous `! error:` ribbon.
  - `0857`: `screengrid` now handles DECSTBM / CSI S/T/X; `tui/tests/e2e` drives the real binaries on a PTY for resume, recovery, permission approve, and Dashboard `/quit`.
- Verified: `(cd tui && gofmt/vet/go test -race ./...)` all packages pass, including `tests/e2e` and `tests/screengrid`; `check-issues` (107), `check-docs` (865), `check-file-size`, `check-ac-tests` (880). Independent PTY repro after the fixes: resume reply count 1, error banner gone after recovery, Dashboard `/quit` exits.
- Next: commit and push `0857`–`0860` to `origin/main`.

## 2026-12-29T13:28Z — Agent — Clear dashboard roster ghosts after view switch (0856)

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Real PTY `--new` left a dashboard roster row (`<sid> ○ idle … now`) on the session screen. Empty rows were padded with unstyled spaces, so Bubble Tea skipped them; even after painting theme-background spaces, differential redraw still skipped the middle rows. Landed `0856`: `overlayBgLine` now strips trailing unstyled spaces and fills with theme background; Dashboard↔Session transitions emit `tea.ClearScreen`.
- Verified: `(cd tui && gofmt/vet/go test -race ./...)` all packages pass; `check-issues` (103), `check-docs` (865), `check-file-size`, `check-ac-tests` (869). Named tests `TestAppSessionEmptyLinesUseThemeBackground`, `TestAppViewSwitchRequestsClearScreen`, `TestAppOverlayClearsUnderlyingTranscript` pass. Real PTY 120×36 `--new` screen has no roster ghost; header chips sit on the title row.
- Next: commit and push `0856` to `origin/main`.

## 2026-12-29T12:32Z — Agent — Grok Build TUI parity: shortcuts bar, turn nav, resume picker, live-turn cancel (0849–0852)

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Materialized pinned `refs/` (`pi`, `grok-build`, `claude-code-analysis`, `deepseek-harness` already at `refs/LOCK.json` SHAs). Filed M10 specs `0849`–`0852` against grok-build user-guide/source citations, then implemented them in isolated worktrees and merged onto `main`.
  - `0849`: new `tui/shortcuts` contextual bottom bar (`SessionHints`/`DashboardHints`/`Bar`); session view keeps the status line and adds a shortcuts row; dashboard footer reuses the same renderer.
  - `0850`: `Tab` toggles prompt/scrollback focus; `Enter` expands tool cards; `Shift+Arrow`/`H`/`L` jump real `EntryUser` turns via `transcript.TurnStarts`; scrollback `Ctrl+U`/`Ctrl+D` half-page; prompt `PgUp`/`PgDn` scroll without changing the draft; session `Ctrl+\` returns to Dashboard.
  - `0851`: `Ctrl+P` command palette, `Ctrl+R`/`/resume` session picker over `session/list` + `session/load`, `Ctrl+M` model picker from scrollback, `/quit` `/exit`.
  - `0852`: working-turn `Ctrl+C` clears a non-empty draft first, otherwise `session/cancel` without quitting; idle keeps the 0838 double-`Ctrl+C` ladder; follow-up queue shows up to 3 previews. Esc during a working turn does not interrupt.
  - `scripts/check-issues.sh` / `create-issues.sh` now accept milestone `M10`.
- Verified: `refs/clone.sh` all `[ok]`; `(cd tui && gofmt/vet/go test -race ./...)` all packages pass; root and `server` `go test -race ./...` pass; `check-issues` (99), `check-docs` (859), `check-file-size`, `check-ac-tests` (855). Named AC tests for 0849–0852 pass.
- Next: real PTY smoke, then boxed composer / glamour / PTY chrome defects.

## 2026-12-29T12:52Z — Agent — PTY chrome fixes, boxed composer, glamour Markdown (0853–0855)

- Where: `/Users/crayonlu/Code/wonderful` · `main` · uncommitted
- Did: Real PTY 120×36 found slash Esc leaving `/` in the draft and `/quit` needing CR/LF Enter encodings. Filed and landed `0853`–`0855`.
  - `0853`: Esc on a slash/@ trigger draft clears it; empty focused `?` opens help; `/quit` `/exit` accept `enter`/`ctrl+m`/bare LF and exit the process.
  - `0854`: session composer is a rounded `╭─╮│╰─╯` box with the model caption on the bottom edge; narrow/short terminals fall back to the previous single-line composer.
  - `0855`: completed assistant Markdown renders through cached `charm.land/glamour/v2` v2.1.0 (`tui/markdown`); fences/bold/italic/code no longer leak markers.
- Verified: `(cd tui && gofmt/vet/go test -race ./...)` all packages pass; `check-issues` (102), `check-docs` (865), `check-file-size`, `check-ac-tests` (867). Real PTY smoke PASS: shortcuts bar, slash Esc clears draft, Ctrl+P, help, Ctrl+R, boxed composer, idle Ctrl+C clears draft, `/quit` exits. Default `golangci-lint run` still reports pre-existing errcheck/unused findings across the repo.
- Next: commit and push `0849`–`0855` to `origin/main`.

## 2026-12-29T03:36Z — Agent — Recheck overlay frames after slash-palette shrink (0848)
- Where: tui/tests/app · cursor/tui-overlay-fidelity-54ad · uncommitted
- Did: Replayed real PTY bytes for the remaining overlay defects. View() was already full-width and clean; Bubble Tea redraws a shrinking overlay with a scroll region plus CSI S. pyte.ByteStream handles CSI X/K and DECSTBM but ignores CSI S, which made slash rows look leftover. Added View() coverage for slash-then-/theme shrink and help over the empty dashboard.
- Verified: gofmt clean on touched Go files; tui tests/app and tests/toolkit -race; server TestSyntheticUserMessagesAreNotProjected; check-file-size; rebuilt dist/bin/wf-tui and wf-server. Real PTY 120x36 frames for session, slash, /theme after slash, /effort, and help are clean when CSI S is applied to the raw bytes.
- Next: Commit and open the review PR. Real PTY frames for session, slash, /theme, /effort, and help are clean once CSI S is applied.

## 2026-12-29T03:20Z — Agent — Overlay clear, hidden harness context, Markdown marker cleanup (0848)
- Where: tui/app, tui/textutil, tui/transcript, server/app · main · uncommitted
- Did: Spec 0848. Overlay and status rows are padded to the full terminal width with theme background. User transcript strips injected runtime-context / Skills blocks, and the server no longer projects synthetic user messages. Markdown bold/code/headings render without marker characters. Dashboard summaries use the same plain-text strip. Header chips omit zero counts.
- Verified: tui tests/app and tests/toolkit -race; server synthetic-user test; check-file-size. Real PTY review still shows leftover glyphs on the session rule/status rows and on /theme and /effort pickers after a taller slash palette. Those frames are not accepted yet.
- Next: Finish real-terminal clear of rows that shrink or change height, then re-capture session, slash, theme, effort, and help before commit.

## 2026-12-28T00:20+08:00 — Agent — Closed-set comboboxes for /model /theme and numbered wf init (0846–0847)

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: reproduced the real-server empty `/model` picker (`(no matching items)` because `cx.Models` was never wired) and `wf init` free-text `Provider [openai]:`. Landed `0846` (`AvailableModels` + real `model.list`, slash Tab/Enter opens pickers, `/model ` argument combobox, `/theme` list, custom Filter submit) and `0847` (numbered provider/model lists, prompt `Select number [N]:`).
- Verified: `tests/wfcli` `TestWFInit*`, `TestAvailableModelsFromEnvAndConfig`, TUI combobox + real-server `/model` E2E, full `tui`/`server` `-race`, `check-issues`/`check-docs`/`check-file-size`. Interactive `wf init` now lists 31 providers and accepts a number.
- Next: rebuild and smoke `wf init` / `/model` on a real terminal.

## 2026-12-27T23:12+08:00 — Agent — M9 + M9.5 daily-driver usability & full-chain server↔TUI wire parity (0839–0845)

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: audited the full cold-start & server↔TUI wire chain end-to-end and delivered all 7 M9/M9.5 issues (`0839`–`0845`, GitHub #84–#90), reaching 90/92 active issues `done` (0 open backfill items).
  - `0839` (`provider.zero-config-and-init`): added deterministic 7-vendor env auto-discovery (`internal/wfprovider/autodiscover.go`, `WF_NO_AUTODISCOVER=1`, `*_BASE_URL`/`WF_MODEL`, `APIKeyEnv`-only, explicit `config.toml` wins) and `wf init` onboarding wizard (`internal/wfcli/init.go`, `0600` TOML, overwrite guard, validated).
  - `0840` (`tui.zero-friction-start`): fixed Dashboard `n` and empty-Dashboard live `› <draft>▏` typing → auto `session/new` + `session/prompt`; added `wf-tui --new/--resume/--cwd [prompt...]` direct launch flags and actionable `WF2001` setup hints.
  - `0841` (`tui.interactive-pickers`): added centered rounded fuzzy `pickerModal` (`tui/app/picker.go`) for bare `/model` (`model.list` → `model.set`) and bare `/effort` (`low/medium/high/max` → `effort.set`).
  - `0842` (`tui.session-power-tools`): added pure `reducer.SetAllExpandedMsg` + `Ctrl+O` expand/collapse all tool & thinking cards, `Ctrl+F` inline transcript search & jump, and `/copy` (`/cp`) copying latest assistant reply via injectable `CopyFunc`.
  - `0843` (`release.install-and-reliability`): added `Makefile` & `scripts/install.sh` (co-located `wf`/`wf-server`/`wf-tui`), fixed `tests/wfshell/shell_test.go:142` empty-PID race (`-count=20 -race` clean), and added `TestInstalledThreeBinariesColdStartSmoke`.
  - `0844` (`cs.wire-parity-and-lifecycle`): fixed 8 real server↔TUI wire/lifecycle bugs (plan `outcome`/`decision` parity; immediate modal dismissal on local/remote close; real target/command in permission modal instead of `ToolCallID`; 15m `promptCtx()` for `session/prompt`; `_com.wonderful/workspace/pin` & `grouping` parity; clearing `failed` terminal state on new turn + 48-rune auto-title from first prompt; case-insensitive Rewind `S`/`F`/`U`, Confirm preview `Hint`, and automatic transcript reload via `ClearSessionEntriesMsg` + `session/load`) plus 3 rendering fixes in `tui/app/render_markdown.go` (`utf8.DecodeRuneInString` in `splitFirstRune`, leading space in `styleToolTitle`, no duplicate `· ·` prefix).
  - `0845` (`testkit.real-server-tui-e2e`): added `tui/tests/app/real_server_e2e_test.go` running real `app.Model` over Unix socket against a real `wf-server` subprocess + fake OpenAI SSE provider (zero-config dispatch/auto-title/pin, permission target/dismissal/write, `/status` + recovery from HTTP 500; passes `-count=3 -race`).
- Verified: `(cd tui && gofmt -l . && go vet ./... && go test -race -count=1 ./...)` (16 packages pass); `(cd server && gofmt -l . && go vet ./... && go test -race -count=1 ./...)` (9 packages pass); root `go test -race ./...` + 20x `TestStopJobKillsProcessGroup` pass; `./scripts/verify-m7.sh` → `M7-GATE: PASS (11 checks)`; `check-issues` (92), `check-docs` (840), `check-file-size` OK, `check-ac-tests` (827), `check-backfill` OK (0 open).
- Next: push to `origin/main` and close GitHub Issues #84–#90.

---

## 2026-12-27T21:20+08:00 — Agent — M8 full-stack SOTA polish complete (0834–0838)

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: specified and delivered all 5 M8 full-stack harness SOTA issues (`0834`–`0838`, GitHub #79–#83), bringing the repository to 83/85 active issues `done` (0 open backfill items).
  - `0834` (`server.event-fidelity`): projected `thinking_delta`, streaming `tool_progressed` (`_meta["com.wonderful/append"]=true`), `compaction_applied`, `error`, and tool `kind`/`rawInput`/summary in `server/app/types.go`; added full replay for `Thinking`, `ItemToolCall.rawInput`, and 32 KiB bounded `ItemToolResult` in `server/app/session_registry.go`; added 256 KiB tail-bounded streaming append, compaction/error handling, and pure `AppendEntryMsg` in `tui/reducer`.
  - `0835` (`server.status-telemetry`): exported `wfrun.ContextUsageReader` + `*runtime.ContextUsage()`, pure zero-subprocess `roster.ReadGitBranch` (repos, subdirs, detached HEAD 7-char SHA, worktree `gitdir:`), optional `contextPercent`/`gitBranch` in `RosterEntry` & `specs/server/roster-entry.schema.json` (100-session fan-out P95 `83µs`), and TUI status bar rendering with bold amber `NeedsInput` alarm at `>= 80%`.
  - `0836` (`tui.live-turn-control`): added `tui/app/live_control.go` — working parent `Ctrl+X` interrupt (`session/cancel`), non-slash `Enter` live steer (`_com.wonderful/session/steer` with `steer: <text>` notice, zero `session/prompt`), `Ctrl+J` / `/followup` queuing (`_com.wonderful/session/follow_up` with auto-cleared `↳ queued follow-up` badge), working composer placeholder, and slash precedence.
  - `0837` (`tui.op-feedback`): decoded `_com.wonderful/op/call` `{ok, result}` into `opResultMsg` with pure bounded `FormatOpResult` (`tui/app/op_format.go`), appending `EntryNotice`/`EntryCompaction` in transcript and immediately refreshing roster `ModelID`/`Title` on `model.set`/`session.rename`.
  - `0838` (`tui.ergonomics-and-cli`): enabled `tea.MouseModeCellMotion` + `tea.MouseWheelMsg` scrolling, atomic `tea.PasteMsg` bracketed paste with `[Pasted N lines]` collapse and lossless full submit, 4-level `Ctrl+C` safe escalation ladder (1500ms confirm), official `wf --help` banner, and zero-UI-import thin `os/exec` `wf tui` launcher (`internal/wfcli/tui.go`).
- Verified: `(cd tui && test -z "$(gofmt -l .)" && go vet ./... && go test -race -count=1 ./...)` (all 16 packages pass); `(cd server && go vet ./... && go test -race -count=1 ./...)` (all 9 packages pass); `go test -race -count=1 ./tests/wfcli/... ./tests/wfrun/...`; `./scripts/verify-m7.sh` → `M7-GATE: PASS (11 checks)`; `check-issues` (85), `check-docs` (840), `check-file-size` OK, `check-ac-tests` (801), `check-backfill` OK (0 open).
- Next: push to `origin/main` and close GitHub Issues #79–#83.

---

## 2026-12-27T20:42+08:00 — Agent — O(height) follow-tail + prefix-sum height index for 10k-entry transcript render (227x speedup)

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: eliminated the O(N) per-frame 10k-entry height scan in `tui/transcript` that caused `-race` CI spikes in `TestPerfBudgetsMet`.
  - Added `tui/transcript/height_index.go` (284 lines): incremental prefix-sum height table keyed by `(sessionID, width)` with allocation-free FNV-1a `entrySig` validation and `O(log N)` binary search for scrolled viewports.
  - Updated `tui/transcript/transcript.go` (388 lines): zero-alloc struct `blockKey{id, width}`, O(height) backwards walk for follow-tail (`top < 0`), and `RenderViewportLines` returning `[]Line` directly so `tui/app/render_session.go` (`styledViewport`) drops its O(N) entry loop too.
  - Updated `tui/tests/bench/bench_test.go` to assert P95 (per 0832 §3) while logging both P95 and worst; added `TestViewportExactAfterInPlaceMutations` in `tui/tests/transcript/transcript_test.go`.
- Verified: `BenchmarkRenderDetail10kEntries` dropped from `2.38ms / 2.17MB / 83,308 allocs` to **`10.4µs / 15.7KB / 52 allocs`** (227x faster); `TestPerfBudgetsMet -race` `p95=121µs worst=129µs`; `(cd tui && go vet ./... && go test -race -count=1 ./...)` all 16 packages pass; `./scripts/verify-m7.sh` → `M7-GATE: PASS (11 checks)`.
- Next: push to `origin/main` and confirm all 10 GitHub Actions check-runs pass.

---

## 2026-12-27T20:10+08:00 — Agent — Closed remaining local issues: 0003 telemetry, 0105 durable migrations, 0902 docs lint & 0205/0206/1101 status sync

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: completed the final 3 locally implementable issues across the repository and synced 3 all-green specs to `done` (78/80 active issues `done`; only external-blocked `0202` and `1002` remain per `BACKFILL.md`).
  - `0003` (`core.telemetry`): verified all 11 `wf doctor --json` summary fields with golden `tests/testdata/telemetry/doctor-summary.json` (`TestDoctorSummaryFixture`, `TestDoctorJSONReportsCountsAndP95`), exported `SchemaAttrs`/`Sanitize` and `Store.EmitUnchecked` with unknown-attr drop counting (`TestEmittedEventsRoundtripThroughSchema`, `TestSchemaRejectsUnknownAttr`), zero OpenTelemetry SDK dependency; marked `0003` `done`.
  - `0105` (`core.durable`): added ordered transactional `v0 -> vN` schema migration chain (`internal/wfdurable/migrate.go`), `wf_migration` version tracking, byte-level legacy-generation immutability, and typed `WF7010 schema_ahead` future-version rejection (`tests/wfdurable/migration_test.go`); marked `0105` `done`.
  - `0902` (`docs.lint`): extended `scripts/check-issues.sh` (title em-dash, metadata table, AC table structure) and `scripts/check-docs.sh` (`refs/LOCK.json` SHA drift detection, `--allow-missing-refs` / `--allow-drift`, wired in `.github/workflows/ci.yml` and `scripts/verify-m7.sh`), added full negative/positive test suite `tests/docslint/docslint_test.go` (AC-0902-1..7 ✅); marked `0902` `done`.
  - Synced `0205` (`context.prompt`), `0206` (`skills.md`), and `1101` (`plugin-system`) from `in-progress` to `done` (all ACs already ✅).
- Verified: `go vet ./...`; `go test -race -count=1 ./tests/wftelemetry/... ./tests/wfcli/... ./tests/wfdurable/... ./tests/docslint/...` all pass; `./scripts/verify-m7.sh` → `M7-GATE: PASS (11 checks)`; `check-backfill.py` OK (0 open).
- Next: push `main` to origin and close completed GitHub Issues.

---

## 2026-12-27T18:45+08:00 — Agent — SOTA UI/UX visual & interaction overhaul for wf-tui

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: completed a full visual hierarchy and interactive UX overhaul of `wf-tui` inside `tui/app/` (keeping low-level package goldens and 10k bench budgets intact).
  - Visual chrome (`chrome.go`, `render_dashboard.go`, `render_session.go`, `render_markdown.go`, `modal_chrome.go`): themed all views strictly via `m.cfg.Theme` + `lipgloss/v2` with clean `Mono` fallback (zero hardcoded ANSI). Added bold accent `◆ wonderful / …` header with semantic `awaiting`/`working`/`idle` chips and `↑ Scrolled · End to follow` detached pill; replaced dead dashboard toolbar text with an honest key strip, centered empty state, semantic row/pin/activity badges, delete-arm danger banner, muted divider, and real dashboard footer shortcuts (removing irrelevant `0% ctx` from Dashboard). Styled session transcripts semantically by `EntryKind` (user `▎` gutter & `[image: …]` badge, lightweight Markdown headings/fenced code/inline code/bold/bullets, dimmed thinking, semantic tool status & green/red inline diff lines, colored plan checkboxes, danger errors), animated live `<spinner> Working… <N>s · Ctrl+X interrupt` bar, framed 1–4 line composer with visible `▏` cursor and focus-aware placeholders. Framed `/` and `@` palettes in rounded cards anchored strictly above the composer divider; centered rounded-border modals below the header without erasing the top bar.
  - Interactions (`editor.go`, `help.go`, `keys.go`, `dashboard_ctl.go`, `update.go`): added CJK-safe per-session rune cursor editing (`←/→`, `Home`/`End`, `Ctrl+A/E/W/U/K`, `Backspace`/`Delete`, `Alt+Enter`/`Shift+Enter` newlines), real `?` / `/help` 2-column keybindings overlay (preserving literal `?` in `CtxPrompt`), `Tab` Dashboard peek toggle, and demand-driven 200ms working/delete-arm ticker (0% idle CPU).
  - Fixed a viewport scrolling offset bug in `styledViewport` (now slices `[res.Top, res.Top+body)` from `offset=0`, covered by `TestAppLongTranscriptFollowTailAndScrollback`), fixed Dashboard footer duplication, modal backdrop header preservation, Help left-column padding, and Ask modal option highlighting.
  - Added comprehensive UX tests in `tui/tests/app/ux_test.go`.
- Verified: `(cd tui && test -z "$(gofmt -l .)" && go vet ./... && go test -race -count=1 ./...)` (all 16 packages pass); `server/tests/boundary` pass; `./scripts/verify-m7.sh` → `M7-GATE: PASS (11 checks)`.
- Next: push to `origin/main`.

---

## 2026-12-27T17:45+08:00 — Agent — Full wf-tui SOTA C/S app wiring, 0207 TUI image placeholders & wf server launcher

- Where: `/Users/crayonlu/Code/wonderful` · `main`
- Did: wired all M7 TUI subsystems end-to-end into `wf-tui`, closed `0207` (`BF-0207-TUI`), and added the thin `wf server` launcher on top of `origin/main` (`1e68e8e`).
  - `tui/app/` (12 files, all ≤ 355 lines) + `tui/cmd/wf-tui/main.go`: connected `tui/client` (`TokenFunc` reload on reconnect), `tui/commands` (`op.list` discovery, live `/` palette & `@` autocomplete, `ResolveSlashInput` never leaking `/cmd` to model), `tui/keymap` (5 focus layers × Simple/Vim + `[ui]` TOML config), `tui/dashboard` (Esc ladder, `/` search, `Ctrl+G/T/X`, 2s delete confirm, `[/]` cycling, Enter on header opens first entry, `q` on empty dashboard exits), `tui/prompt` (`DraftStore` history + UTF-8/CJK input), `tui/transcript` (expanded inline `diffview.RenderDiffCard` keeping collapsed goldens and 10k render budget intact), `tui/planreview`, `tui/rewind`, `tui/subagents` (parent cards + read-only child detail + capability-gated cancel + nested Esc parent return), `tui/status` (real working turn timer), and 6 integration suites in `tui/tests/app/`.
  - `0207` (`BF-0207-TUI`): added metadata-only image block projection on live `session/prompt` and durable `session/load` replay (`server/app/image_content.go`, `rpc_session.go`, `session_registry.go`, `types.go`), pure `[image: ...]` placeholder formatting in `tui/reducer/content.go` (zero base64 leakage), `TestServerImagePlaceholderLiveAndResumed` & `TestUserMessageChunkImagePlaceholder`, marked `0207` `done` (`AC-207-06` ✅) and pruned `BF-0207-TUI` from `BACKFILL.md`.
  - `wf server`: added thin `os/exec` launcher (`internal/wfcli/server.go`, zero UI/server imports) + `TestWFServerSubcommandForwardsArgsAndExitCode`.
- Verified: `./scripts/verify-m7.sh` → `M7-GATE: PASS (10 checks)`; `tui` all 16 test packages `-race` pass; `server` all 9 test packages `-race` pass; `tests/wfcli` `-race` pass; `check-issues` (80), `check-docs` (840), `check-file-size` OK, `check-ac-tests` (765), `check-backfill` OK (0 open).
- Next: monitor GitHub Actions check-runs on pushed `main`.

---

## 2026-12-27T18:10+08:00 — WorkBuddy — wire the real TUI app and close M7 CI

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: replaced the 0805 stub `wf-tui` with a working client: `tui/app` connects or spawns
  `wf-server`, subscribes to the roster, reduces session updates, renders dashboard/detail,
  sends prompts (slash input resolves to typed ops), and answers permission / ask_user modals;
  `cmd/wf-tui` runs a raw-terminal loop with resize handling and an offline degraded mode.
  Also fixed the last CI-only failures: race-aware render gate (allocation-free transcript
  signatures, single-pass follow-tail render), hub slow-subscriber measurement (publish only),
  usage-ledger SQLITE_BUSY retry, and checkpoint polling in the rewind busy test.
- Verified: `go test -race ./...` green in root (926), server (79) and tui (88);
  `scripts/verify-m7.sh` → `M7-GATE: PASS (10 checks)`; CI on `1e68e8e` all 10 jobs success.
- Next: M7 complete; remaining backlog is the post-M7 roadmap.

---

## 2026-12-27T17:30+08:00 — WorkBuddy — M7 TUI milestone implemented end to end (0812–0833)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: completed the C/S server + TUI milestone (0812–0833): server roster/lifecycle/subagents/control/daemon,
  TUI transport/reducer/transcript/dashboard/prompt/diff/plan/rewind/theme/commands/subagent panel, the C/S + PTY
  testkit with chaos F1–F7, performance budgets and the release/acceptance gate.
  - Real bugs fixed along the way: server gate judged transitive edges; `transport.Dial` tied conn lifetime to the
    dial ctx; provider Init dropped the Scope config path; roster never broadcast `working`; concurrent `Conn.Call`
    reused ids; `session/list` didn't recompute the roster; `tool_id` vs `toolId` event decode; rewind shadow store
    read the session id from the process env instead of Scope; hub property test misused `Subscribe` for CatchUp.
  - Delivery: `scripts/release-server-tui.sh` (double-build reproducibility + Ed25519 signature),
    `scripts/verify-m7.sh` (isolated HOME, builds/lints/S1–S4, prints `M7-GATE: PASS (n checks)`),
    `scripts/bench-server-tui.sh`; CI gains `server`, `tui` and `m7-gate` matrix jobs.
- Verified: `M7-GATE: PASS (10 checks)` locally; server module `go test ./...` 79 passed / 18 packages;
  tui module 79 passed / 35 packages; chaos suite incl. 5s fuzz (160k execs); all four repo lints green.
- Next: push and confirm the new CI jobs are green (0833 AC-5).

---

## 2026-12-27T16:00+08:00 — WorkBuddy — M7 Wave C complete: 0812/0813/0815/0817/0818 green with real integration tests

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: finished the C/S server layer and closed 0812–0818.
  - Fixed four real defects found while running `tests/server`: `gate.ModuleEdges` judged transitive dependency edges
    (root `internal/wfrun → wfapproval/wfask/wfplan`) instead of only the server module's own direct imports;
    `transport.Dial` tied the connection lifetime to the dial context (a cancelled dial timeout killed every later call);
    `provider.goai.Init` passed `context.Background()` to `InitFromEnv`, dropping the Scope config path (server sessions
    resolved zero models); `wfrun.TurnDriver` had no state-change notification so `roster/changed` never reported
    `working` until the turn ended — added `SessionSeams.OnStateChange`, wired to `recomputeRoster`.
    Also fixed `transport.Conn.Call`/`Request` id allocation (racy duplicate ids under concurrent calls) and
    `session/list` now recomputes the roster so durable sessions appear after a restart; `wf-server` gained
    `--relay-idle-exit` and on-demand exit now requires zero clients as well as zero residents.
  - `tests/server`: added roster lifecycle, session lifecycle, control bridge and daemon suites including real
    `wf-server` subprocess tests (`ConnectOrSpawn`, relaunch drain, SIGKILL recovery); fixed the subagent tests' client
    capabilities/attach setup and added `spawnViaDriver`. `wf-server`/harness now import `internal/plugins/all` and bind
    `wfcli.HeadlessRun = wfrun.Run` so nested subagent runs work.
  - Marked `0812/0813/0815/0817/0818` done with ACs ✅.
- Verified: `go vet ./...` and `go test -race ./...` in `server/` → 69 passed / 17 packages (25 in `tests/server`);
  root `go test ./tests/wfrun/...` passes; `check-issues` (80), `check-ac-tests` (683), `check-docs` (840), `check-file-size` OK.
- Next: TUI client issues 0819 onward.

---

## 2026-12-27T14:20+08:00 — WorkBuddy — M7 Wave C (part 2): server app layer, roster, session lifecycle, subagents, control bridge, daemon (0812–0818, in progress)

- Where: `/Users/crayonlu/Code/wdf` · `main` (uncommitted)
- Did: built the C/S application layer on top of the 0810/0811/0814/0816 building blocks and implemented the
  remaining Wave C issues:
  - `server/app` (new package): `server.go` (JSON-RPC router, prompt off the read loop, drain gate on
    `session/prompt`, roster/subagent/interaction broadcasts), `rpc_session.go` (new/load/resume/close/delete,
    singleflight `SessionRegistry` runtime creation, capture-then-replay `session/load` with
    `_com.wonderful/isReplay`, live-only `session/resume`, `since_seq` catch-up, durable→ACP replay
    projection, roster recompute), `interactions_wire.go` (per-session `ACPPermissionBridge`, ACP
    `session/request_permission` reverse requests, neutral `SessionSeams` for `ask_user`, unknown
    `optionId` rejected without auto-approve, cancel/timeout paths), `subagents.go` (ACP
    `subagent_update` mapping, `clientCapabilities.subagents` gate, late-attach announcement backfill
    before child frames, child `session/cancel` → `idle/cancelled`), `control.go`
    (`_com.wonderful/op/call` → `wfcontrol.Dispatch` with per-session `ControlCtx`, `SlashToOp`
    that never forwards slash text to the model), `daemon.go` (connect-or-spawn with 10 s handshake
    budget and bounded log tail, idle reap, drain that waits for turns then flushes durable logs,
    `relaunch` strictly-newer version guard, `CompareVersion`, `ShouldReclaimZombie` 30 s +
    strictly-older rule).
  - `server/roster` (new): 6-state `DeriveActivity` (needs_input > working > idle > terminal >
    inactive), pure `MergeRoster` (child-subagent rows excluded, dedup, pinned/priority/time ordering),
    diff-only `Tracker.Apply/Replace` so `roster/changed` is emitted only on real deltas.
  - `server/cmd/wf-server` (new): daemon entry (flock via `transport.Listen`, dashboard store,
    transport hooks, drain-on-shutdown, idle reaper, `--relay-on-demand` auto-exit).
  - Core seams added so the server never imports engine internals: `wfcore.ScopeSessionDir` +
    Scope-aware `wfsession.LoadSettingsContext`; `wfrun.ToolInvoker.InvokeTool` (host tool invocation
    on a live graph); `wfrun.SessionSeams.OnSubagent` with neutral `SubagentEventView`;
    `TurnDriver.ActiveJobs()` and `LastAssistantSummary()` for roster evidence; `wfsubagent.AddSink`
    (multi-observer, so hooks and the server both see lifecycle events without displacing each other).
  - `specs/server/roster-entry.schema.json` + `examples.json` realigned to the 0812 contract
    (`activity`, `resident`, `isWorktree`, `lastChangeUnixMs`, `origin`, `isSubagent`).
- Bugs found and fixed by writing the tests (not by inspection):
  - EventHub: a subscriber-scoped delivery `Seq` was conflated with the hub-global sequence needed by
    `since_seq`. Split into `Seq` (strictly monotonic per subscriber, replay first) and `HubSeq`
    (ring position), added a dedicated `replayQ` so replay always precedes live frames, and
    `releaseCaptureLocked` was silently reusing hub seqs (non-monotonic delivery) — now assigns
    delivery seqs on append.
  - Transport: the server-side `Conn` never bound the listener's auth token, so *every* handshake was
    rejected; auth errors were also emitted without an id (strict clients could not parse them).
  - Transport: `map[string]any{"id": rawID}` marshalled `[]byte` as base64, corrupting request ids.
  - Transport: `Conn.Call`/`Conn.Request` took the same mutex twice (deadlock) and
    `SessionRegistry.Driver` deferred an unlock and then unlocked again (double-unlock panic).
  - Transport: response frames must carry an id — the auth rejection path now echoes the request id
    when one exists and closes silently when it does not.
- Verified: `go build ./...` (root) and `go build`/`go vet` in `server/` both clean; `gofmt` clean.
  Green with `-race`/`-count=1` in `server/`: `tests/wire`, `tests/hub`, `tests/transport`,
  `tests/interactions`, `tests/store`, `tests/roster`.
- Not yet green (so 0812/0813/0815/0817/0818 stay `proposed`):
  - `tests/boundary` `TestServerImportsOnlySeams` fails on a **gate defect**, not a code defect: the
    classifier flags transitive edges of the approved seam package `internal/wfrun`
    (`wfrun → wfapproval/wfask/wfplan`). The rule must judge only the direct imports made by `server/`
    packages; the real direct set is `wfcli, wfcontrol, wfcore, wfcore/message, wfdurable, wfrun`.
  - `tests/server` (end-to-end suite: capability gate, late-attach ordering, child-control rejection,
    session lifecycle, control bridge, daemon) has not run yet — `go test` demands `go mod tidy`
    because `server/go.mod` is missing direct requires (`modernc.org/sqlite`, `x/sys`, testkit deps).
- Next: (1) narrow the boundary rule to direct imports and re-run `tests/boundary`; (2) add the
  missing `server/go.mod` requires without `go mod tidy` over the network; (3) run `tests/server` and
  close 0812/0813/0815/0817/0818 only on green evidence; (4) commit + push Wave C.

---

## 2026-12-27T13:50+08:00 — WorkBuddy — M7 Wave C (part 1): EventHub, transport/auth, InteractionRegistry, WorkspaceStore

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented 0810 (`server/hub` per-session sequenced multicast, Capture-buffer `CatchUp` replay/live isolation,
  bounded adjacent `text_delta` coalescing at 32 KiB, explicit `LaggedError` eviction for slow subscribers, non-blocking
  publishers), 0811 (`server/transport` Unix socket with flock single instance that never touches socket on lock failure,
  0700 dir / 0600 socket/token, peer UID check via `GetsockoptXucred`/`SO_PEERCRED`, 5s default initialize token handshake
  with `_meta["com.wonderful/auth"]`, single-frame `SyncWriter` and reverse request routing), 0814 (`server/interactions`
  CAS first-answer-wins registry with `answer` callback executed outside the lock, idempotent losers, `OnClose` broadcast
  hook and `CancelSession`), 0816 (`server/store` SQLite dashboard metadata with 256 member transaction eviction of
  oldest unpinned, strict RANK_GAP pin reorder, `origin` immutability, read-only newer-schema refusal and corrupt-file
  header guard that never deletes or truncates). Also fixed a `json.RawMessage` base64 marshalling bug caught by tests.
- Verified: `go test -race` in `server/` for `tests/hub`, `tests/transport`, `tests/interactions`, `tests/store` all pass;
  `check-ac-tests.py`, `check-issues.sh`, `check-docs.sh`, `check-file-size.sh` OK.
- Next: 0812 Roster, 0813 Session lifecycle, 0815 subagents, 0817 control bridge, 0818 daemon lifecycle.

---

## 2026-12-27T13:35+08:00 — WorkBuddy — M7 Wave B: explicit engine seams (0806–0809)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented the four explicit agent-internal insertion seams (ADR 0010).
  0806 RuntimeScope: `wfcore/scope.go` (`WithScopeValue`/`ScopeValue`/`ScopeString`, `ScopeSessionID`/`ScopeWorkspace`/
  `ScopeConfigPath`), `InstantiateContext(ctx)` + `PluginCtx.Context()`, migrated plugin config/session/workspace env
  reads to Scope and removed all `os.Setenv` from `internal/wfrun` (`preparePolicy` returns effective config path
  via Scope; `wfcredentials` and `wfconfig` honour Scope). 0807 TurnDriver: `internal/wfrun/runtime.go` implements
  persistent `TurnDriver` (`OpenRuntime`, `SubmitPrompt` FIFO serialization, `Steer`/`FollowUp`/`Interrupt` on stable
  ChainID, manual `Compact`, `BindControlSeams` backing the previously WF8103 `turn.steer`/`turn.interrupt`/
  `context.compact` ops); `wfrun.Run` is now a thin wrapper (no behaviour change). 0808 AskBridge: `wfask.Service.SetHandler`
  + `ScopeAskHandler` + unknown-answer-id rejection (`WF3703`); `SessionSeams.Ask` neutral DTOs so server never imports
  `wfask`. 0809 ApprovalBridge: `wfapproval.SessionApprover` via `ScopeApprovalApprover` (per-graph, package-global
  `SetFrontendHook` kept only as fallback); `internal/wfrun/permission.go` ACP optionKind mapping + bounded per-session
  `ApprovalMemory` (`allow_always` directory scope exact-child matching, unknown option retry without auto-allow).
  Also fixed real concurrent-session SQLite contention exposed by 32-graph stress tests: memory index, usage ledger
  and session search index now set `busy_timeout`/`journal_mode=WAL` via DSN *before* WAL switching (previously
  `PRAGMA journal_mode=WAL` ran before `busy_timeout`, causing SQLITE_BUSY on concurrent startup).
- Verified: 32-graph concurrent isolation + 32-graph approval isolation under `-race` (2 runs), all 0806–0809 AC tests
  pass; regression across 13 core test packages passes (skipping only the host sandbox's pre-existing nested
  sandbox-exec test `TestE2ERunShellSandboxed`).
- Next: Wave C server core (0810–0818).

---

## 2026-12-27T12:50+08:00 — WorkBuddy — M7 Wave A: 0803 wire contract, 0804 module boundary, 0805 TUI foundation

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented the first three M7 issues. 0803: `specs/server/{frame,methods,roster-entry,error-data}.schema.json` +
  `examples.json` (88 positive/negative cases across 26 methods) and `server/proto/frame.go` (cancel-safe 4-byte
  length-prefixed frames, strict JSON-RPC 2.0 envelope, `_com.wonderful/` extension rule). 0804: independent
  `server/` and `tui/` modules (`tui/go.mod` has zero root/server dependency), `server/gate` dependency classifier +
  negative-fixture self-check, extended `scripts/check-ac-tests.py` to scan both new modules. 0805: `tui/` toolkit
  on verified `charm.land/bubbletea/v2` v2.4.1 + `lipgloss/v2` v2.1.1 + `bubbles/v2` v2.2.2 + `glamour/v2` v2.1.0,
  ANSI/CJK-safe `textutil`, `theme` quantisation, pure `view.Render`, alt-screen PTY smoke binary. Calibrated
  ADR 0009 / docs/012 to `x/ansi v0.12.0` + pinned `ultraviolet` (v0.12.2 and glamour's older ultraviolet hit
  sum.golang.org Bad Gateway on this proxy).
- Verified: `server` wire 11/11 + boundary 5/5 pass; `tui` toolkit 7/7 pass (500-case Unicode/ANSI truncation
  property, 3-size golden, real PTY q-exit); `scripts/check-ac-tests.py`, `check-issues.sh`, `check-docs.sh`,
  `check-file-size.sh`, `check-backfill.py` OK.
- Next: Wave B (0806–0809 explicit engine seams).

---

## 2026-12-27T01:30+08:00 — WorkBuddy — C/S Server & TUI 全流程调研、选型 ADR 与 31 个 M7 规格 issue（无实现代码）

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: 按用户要求先做调研与全流程可验收交付设计、不开发代码。撰写 ADR 0007（C/S 拓扑与双独立 module 边界）、
  ADR 0008（ACP v1 子集 + 官方 `_`/`_meta` 反向 DNS 扩展 + 4 字节长度前缀帧）、ADR 0009（bubbletea v2 / lipgloss v2 /
  bubbles v2 选型，实测版本与许可证，排除已废弃 bubbletea v1 与 tview @master）、ADR 0010（RuntimeScope 消除进程级 env
  串扰、TurnDriver/AskBridge/SessionApprovalBridge 显式插入点）。更新 `docs/011`、`docs/008`（M7）、`docs/012`、
  `specs/SPEC_LOCK.json`（ACP 官方页 2026-12-27 检索）与 `AGENTS.md` 约束 4（core 仍零 UI）。新建 issues `0803`–`0833`
  共 31 个十节规格（127 条可机械核对 AC、depends-on 无环、引用行号全部经本地校验），更新 `issues/index.md`、
  deferred 指引和 `scripts/create-issues.sh`（M7 milestone 与 `area:server` label）。
- Verified: `check-issues.sh` OK (80 issues, 596 named AC tests)；`check-docs.sh` OK (840 citations)；
  `check-file-size.sh` OK；`check-backfill.py` OK；已用 `create-issues.sh`（新增可选文件参数以避免标题漂移旧 issue 重复建）在 GitHub 创建 #48–#78 共 31 个 issue，milestone `M7 Server and UI`。
- Next: 等用户审阅 M7 规格与选型后按 `depends-on` 顺序进入实现（首期 0803–0809 + 0811）。

---

## 2026-12-27T00:45+08:00 — WorkBuddy — prune completed entries from BACKFILL.md

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: removed all 81 `## Closed entries` rows from `BACKFILL.md` per the user's request; the ledger
  now contains only `## Open entries` (empty), `## External blockers` (5) and `## Declined` (3).
  Updated `scripts/check-backfill.py` (pruned-completed contract, summary line) and
  `scripts/check-review-round2.py` (a cited BF is satisfied by BACKFILL.md or its closure evidence
  in WORKLOG.md) plus `docs/scorecard-status.md` D9.1.
- Verified: `check-backfill.py` OK (5 external-blocked, 0 open), `check-review-round2.py` OK,
  `check-issues.sh`, `check-docs.sh`, `check-file-size.sh` OK.
- Next: push and verify CI.

---

## 2026-12-27T00:40+08:00 — WorkBuddy — reconcile BACKFILL ledger and scorecard status

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: closed the implementable backlog (approval frontend, Linux Landlock + per-host seccomp net,
  hook event producers, memory vector adapter, google-interactions/pi-messages wire adapters,
  13-family fixtures, Anthropic count_tokens via local qiniu gateway, reproducible signed release).
  Moved the 5 genuinely external-blocked items (`BF-D1.4`, `BF-0207-TUI`, `BF-D5.4`, `BF-1002-05`,
  `BF-D9.5`) into `## External blockers` with concrete blockers + callback triggers and matching
  non-green issue ACs; recorded user-declined items (`BF-0103-CATALOG`, `BF-0201-COST`, `BF-REF-KEYS`)
  in `## Declined`. Updated `docs/scorecard-status.md` to 42 green / 2 red, 7/9 dimensions green.
- Verified: `python3 scripts/check-backfill.py` OK (81 closed with tests, 5 external-blocked, 0 open);
  `check-issues.sh`, `check-docs.sh`, `check-file-size.sh`, `check-review-round2.py` all OK.
- Next: full gate set, Linux R9000P verification, push to origin and CI check-runs.

---

## 2026-12-27T00:30+08:00 — WorkBuddy — close BF-D9.4: reproducible signed release engineering (1001)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: pinned `go 1.27.5` in `go.mod` + CI (`GOTOOLCHAIN=local`, `go version` gate); made
  `internal/wf.Version` injectable; added `scripts/release.sh` (locked flags, reproducible double
  build with sha256 comparison, `SHA256SUMS`, Ed25519 signature, release-notes/tag checks) and
  pure-Go `cmd/wfsign` (gen-key/sign/verify); added `RELEASE_NOTES.md` bootstrap section.
- Verified: `go test ./tests/wfrelease/` 5/5 pass; `./scripts/release.sh v0.0.0` end-to-end
  produced `dist/wf-v0.0.0-darwin-arm64`, `SHA256SUMS`, `.sig`, `.pub` and verified the signature.
- Next: reconcile remaining benchmark/reference external-blocker rows and final gates.

---

## 2026-12-27T00:25+08:00 — WorkBuddy — close BF-0201-COUNTTOKENS-LIVE: local Anthropic gateway over qiniu

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: added `internal/wftestkit/anthropic_gateway.go`, an OpenAI-compatible → Anthropic Messages /
  count_tokens gateway (stateless, no secrets logged; 429 backoff for the free tier). Added
  `tests/wfprovider/count_live_gateway_test.go:TestLiveCountTokensViaAnthropicGateway`: configures
  `kind=anthropic` pointing at the gateway, runs a real Anthropic-wire generation and then the real
  `POST /v1/messages/count_tokens` on the same prompt via `wfcore.TokenCounter`.
- Verified: with `WF_LIVE_BASE_URL=https://api.qnaigc.com/v1`, `WF_LIVE_MODEL=qiniu/conatus-free`
  and the stored qiniu key: `count=40 prompt_usage=40 ratio=1.00 text="pong"` (PASS).
- Next: 1001 release engineering (BF-D9.4), remaining external-blocker ledger rows.

---

## 2026-12-27T00:15+08:00 — WorkBuddy — close BF-0106-EXOTIC and BF-0103-LIVE13: exotic wire adapters + 13-family fixture matrix

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented the last two wire families in the local goai fork:
  `third_party/goai/provider/googleinteractions` (stateless `interactions:createPerUserQuota`,
  typed steps, `step.*`/`interaction.completed` SSE, usage `total_input - cached` /
  `total_output + thought`) and `third_party/goai/provider/pi` (`POST /messages`,
  `{model,context,options}`, `text/thinking/toolcall_*`/`done` SSE, pi message/toolResult
  replay). `internal/wfprovider/config.go:Configure` passes the resolved wire to `Build`;
  `google` accepts `google-interactions` and `compat` accepts `pi-messages`. Added
  `tests/wfprovider/wire_fixtures_test.go:TestWireFixtures` covering all 13 wire families
  through `Configure -> Stream` with canonical text/usage/user-message assertions.
- Verified: `cd third_party/goai && go test ./...` exit 0; `go test ./tests/wfprovider/`
  green including `TestWireFixtures` (13/13 subtests). Docs 012 and issue 0106 updated
  (AC-2/AC-5 ✅, status done).
- Next: BF-0201-COUNTTOKENS-LIVE (local Anthropic gateway), remaining ledger rows.

---

## 2026-12-26T17:45Z — WorkBuddy — close BF-0204-VECTOR: optional memory vector retrieval adapter

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: `internal/wfmemory/vector.go` adds the `Embedder` seam, an OpenAI-compatible `HTTPEmbedder`
  (`POST /embeddings`, model/input batch, bearer from `api_key_env`), the `entries_vec` table
  created only when `[plugins.options.memory.search.vector] enabled = true`, vector upsert on
  every `replaceFile`, and cosine recall merged after FTS hits in `Store.Search` (fail-open on
  embedder errors; default off keeps zero vector objects in the index). Issue 0204 contract
  updated (AC-10).
- Verified: `go test ./tests/wfmemory ./tests/wfsessearch ./tests/wfsearch ./tests/wfconfig`
  green; recall comparison `TestVectorRecallComparison` (FTS-only 0/3 → vector 3/3),
  `TestVectorAdapterDisabledByDefault`, `TestVectorSearchFindsSemanticMatch`,
  `TestVectorDegradesToFTSOnEmbedderFailure`, `TestHTTPEmbedderRoundTrip`.
- Next: BF-0106-EXOTIC, BF-0103-LIVE13.

---

## 2026-12-26T17:20Z — WorkBuddy — close BF-0601-EVENTS: wire the seven missing hook event producers

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: `wfhooks.Engine` gained PostToolUseFailure/Notification/TaskCreated/TaskCompleted/
  TeammateIdle/SubagentStart/SubagentStop; the hooks plugin fires PostToolUseFailure for
  `IsError` results (PostToolUse stays success-only); `wfask.Service.SetNotifier` fires
  Notification on ask_user; `wfteam.Board.SetObserver` + durable post-commit fire
  TaskCreated/TaskCompleted/TeammateIdle (board Create/Update moved to `update.go`, notices in
  `notify.go`); `wfsubagent.Runtime.SetSink` fires SubagentStart/Stop; `wfrun.wireHookEvents`
  connects all three in the orchestration layer. Issue 0601 contract updated (item 8 + AC-06).
- Verified: `go test ./tests/wfhooks ./tests/wfask ./tests/wfsubagent ./tests/wfteam` green;
  `TestE2EPostToolUseFailureFires`, `TestE2ENotificationFiresOnAskUser`,
  `TestE2ETeamBoardHooksFire`, `TestE2ESubagentHooksFire` pass in `tests/wfrun`.
- Next: BF-0204-VECTOR, BF-0106-EXOTIC.

---

## 2026-12-26T16:40Z — WorkBuddy — close BF-0502-LANDLOCK + BF-0502-NET-PERHOST: Linux sandbox stacks Landlock and a seccomp per-host net supervisor

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: Linux sandbox parity with the 0502 design. `internal/wfsandbox/landlock_linux.go`
  applies a Landlock ruleset (read `/`, `/proc`, `/sys`, `/run`; write `/dev`, `/tmp` and the
  policy's writable roots; handled bits derived from the kernel ABI); `seccomp_linux.go` adds a
  `SECCOMP_RET_USER_NOTIF` filter on `connect`/`sendto`/`sendmsg` (plus `io_uring_setup` → EPERM,
  foreign arch → KILL) whose supervisor reads the tracee sockaddr with `process_vm_readv` and
  answers CONTINUE only for allowlisted `ip:port`; `exec_linux.go` re-execs the binary as
  `__wf_sandbox_exec` (bound to `/tmp/.__wf_sandbox_exec` inside bwrap) with a
  `__wf_sandbox_child` handshake via `pidfd_getfd`; `bwrap.go` wires both layers and fails closed
  (`WF6100`) when seccomp user-notif is unavailable.
- Verified: R9000P (kernel 7.0, Landlock ABI 8): `go test -count=1 ./tests/wfsandbox/` green
  (`TestLandlockWrapperConfinesWrites`, `TestLandlockWrapperSecondRoot`,
  `TestBwrapArgsStackLandlockWrapper`, `TestConformanceNetAllowlistPerHost`,
  `TestConformanceNetAllowlistResolvesHostname`, `TestNetAllowlistPolicyAcceptedOnLinux`);
  `go test -run 'TestE2ERunShellSandboxed|TestE2ENoTtyDeniesWithoutAllowlist|TestE2ENoTtyAllowlistExecutes' ./tests/wfrun/` green.
- Next: BF-0601-EVENTS, BF-0204-VECTOR, BF-0106-EXOTIC.

---

## 2026-12-26T15:55Z — WorkBuddy — close BF-0501-FRONTEND: approval frontend channel (ApprovalSink + ACP session/approval)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented the approval frontend channel. `wfapproval.SetFrontendHook` lets an in-process
  frontend open Broker tickets without a tty and routes each `ApprovalRequested` to the hook;
  `wfrun.Run` installs/restores the hook when `HeadlessRequest.ApprovalSink` is set; `wfacp.Server`
  gained `RequestApproval` (`session/approval` notification) and the `session/approval_resolve`
  RPC (drives `Broker.Resolve`); `wf acp` wires `ApprovalSink` to `RequestApproval`. Issue 0501
  contract updated (item 8/10 + AC-06).
- Verified: `go build ./...`; `go test ./tests/wfapproval ./tests/wfacp ./tests/wfcli ./tests/wfrun`
  — `TestFrontendHookAllowsWithoutTTY`, `TestFrontendHookDenyBlocksTool`,
  `TestNoFrontendHookKeepsHeadlessDeny`, `TestApprovalRoundTrip`, `TestAcpCLIApprovalRoundTrip`,
  `TestRunApprovalSinkAllowsWrite`, `TestRunApprovalSinkDeniesWrite` all pass.
- Next: BF-0502-LANDLOCK, BF-0502-NET-PERHOST, BF-0601-EVENTS, BF-0204-VECTOR, BF-0106-EXOTIC.

---

## 2026-12-26 — Grok — plugin system: on-demand tool retrieval, permissions, plan/info/manifest

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented issue 1101's five directions.
  D1 tool folding: `ToolDoc` carries `Description`/`Source`, `RegisterFrom` records provenance,
  and the registry folds externally sourced tools behind `search_tools` at `fold_threshold`
  (default 32; negative disables). D2 permissions: `PluginMeta.Permissions` declared by
  `mcp.client`, `tool.shell`, `tool.web`, `env.ssh`, `provider.goai`, `credentials.file`;
  `[plugins] trusted` + `policy.plugin_trust` gate MCP servers in `Init` with `WF1013`
  (`warn` emits `PluginUntrusted`). D3 `wf plugins plan` explains preset/enable/dependency/
  disabled/kernel per plugin. D4 `wf plugins info <id>` and `wf plugins manifest --json`.
  D5 recorded the decision as `docs/adr/0006-external-plugins-via-mcp.md`.
- Verified: `go test ./...` green; real-graph MCP test folds and re-activates a tool through a
  real subprocess server; `wf plugins info/audit/manifest/plan` smoke-tested on the built binary.
- Next: `BF-1101-ACTIVATION` (persist retrieved tools across resume), `BF-1101-TOOL-DESC`
  (move built-in descriptions onto the tools).

---

## 2026-12-23 — Grok — full-surface dogfooding on qiniu/conatus-free

- Where: `/Users/crayonlu/Code/wdf` · `main` · installed `~/.local/bin/wf`
- Did: ran every CLI surface (30/30 matrix) plus real-model tasks covering
  read/write/edit, todo, background jobs + wait_job, web_fetch, config-driven
  web_search, ask_user, skills, memory, spill/recall, compaction, sandbox,
  hooks, plan gate, MCP tools, attachments (vision), subagents, rewind,
  workflow, schedule and `wf op`.
- Fixed ten real defects the scripted suite could not see:
  1. `Request.Tools` was never populated → no tool schema on the wire; the model
     emitted text pseudo-tool-calls (P0).
  2. stream-json carried no tool lifecycle.
  3. qiniu reports disjoint cache usage → `wf usage` printed 133.7% hit rate.
  4. `mcp.client` lacked `Requires: tool.registry` → WF6600 on startup.
  5. hooks hard-failed on an unknown Claude event (`StopFailure`) instead of
     warning, contradicting the issue's own risk mitigation.
  6. compaction trigger used a message-only estimate → never fired with a real
     system+tools overhead.
  7. rewind checkpoints were not session-scoped → two sessions overwrote each
     other's same-id snapshots.
  8. `subagent.inproc` registered no spawn/wait tools and had no runner.
  9. spawned subagents were always reported `aborted` because the tool-batch
     context dies when the spawn call returns; usage was also dropped.
  10. `wf schedule` had no `remove`; `wf plugins graph` ignored the user config;
      `wf --help` was stale.
- Verified: CLI matrix 30/30; real-model runs produce correct files, tests pass,
  plan gate stops and resumes, sandbox denies outside writes, MCP and subagents
  return real model output, compaction entries appear, rewind restores content.
- Next: commit; CI; then `1001 release`.

---

## 2026-12-23 — Grok — dogfooding round on qiniu/conatus-free

- Where: `/Users/crayonlu/Code/wdf` · `main` · local install at `~/.local/bin/wf`
- Did: installed the static binary and ran real agent tasks against
  `qiniu/conatus-free` (`https://api.qnaigc.com/v1`), credentials in
  `~/.wf/credentials` (0600). Fixed three real defects the fake-provider suite
  had hidden:
  - **P0**: `wfcore.Request` had no `Tools`, so no tool schema ever reached the
    provider; the model answered with text pseudo-tool-calls. The engine now
    fills `Request.Tools` from the registry catalog and `provider.goai` sends
    `goai.WithTools`; regression test asserts `tools` on the wire bytes.
  - stream-json never carried tool lifecycle: `ToolStarted/ToolFinished` now
    reach the agent sink with `name`, and ACP maps the name to `tool_call.title`.
  - qiniu reports disjoint cache usage (`prompt` excludes cache,
    `total = prompt+cache+output`), which produced `HIT% 133.7`; usage
    normalization now detects the arithmetic, and `wf usage` marks legacy rows.
- Verified live: bug-fix task (`calc.py`, edit + run_shell + SUMMARY.md,
  tests pass), durable resume on the same session, sandbox denying an outside
  write while allowing an inside one, plan gate stopping at
  `plan_awaiting_approval` then `--approve` implementing and passing `go test`,
  `wf search`, `wf op list/describe`, `wf continue --dry-run`, memory add/read/
  search.
- Next: commit fixes; then `1001 release` (D9.4).

---

## 2026-12-23 — Grok — 0004 and 0702 done; D8.5 partial (Grok live)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did:
  - `0004 core.control` (`internal/wfcontrol`): 41-op `wf.control.v1` catalogue
    with `ops.snapshot`, strict JSON Schema validation (`WF8102`), unknown op
    (`WF8101`), capability gate (`WF8104`), explicit `WF8103` when a runtime seam
    is not attached, durable `control` entries with `ReplayState == StoredState`,
    line-delimited wire `ServeJSONLines`, `core.control` plugin in headless
    (not disableable), CLI `wf op list|describe|call|serve`. Slash prompts are
    plain text (e2e `TestHeadlessSlashInputIsText`).
  - `0702 interop.acp-sdk` (`internal/wfacp`): ACP v1 server with `initialize`,
    `session/new`, `session/prompt` (ordered updates before response), `session/
    cancel` (generation gate drops late deltas), `session/close`; per-session
    serialization; `-32601`/`-32603` errors; byte-exact `map.golden`. `SDKServer`
    routes `op/list` and `op/call` through `wfcontrol.Dispatch`.
  - D8.5 `ExternalRunner` (`internal/wfsubagent`): claude/codex/grok non-interactive
    CLI commands in a process group, timeouts kill the group; `MultiRunner`
    routes by `SpawnReq.External`; missing binary is `WF5107`. Live Grok Build
    verified through `Runtime` (`WF_LIVE_SUBAGENT=1`).
- Verified: full local suite green; lint gates pass. D8 is 5 green / 1 partial
  (D8.5 needs real `claude` and `codex` binaries — neither is installed here).
  Scored 38 green / 3 partial / 3 red.
- Next: provide claude/codex binaries to close D8.5, or wire ACP to the real
  engine (`BF-0702-WFRUN`).

---

## 2026-12-23 — Grok — 0502 sandbox.default done (D6 all green)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: added OS-level confinement for run_shell.
  - `internal/wfsandbox`: macOS Seatbelt via `sandbox-exec` SBPL (deny default,
    read allowed, writes only to canonicalized roots, network deny by default,
    per-host allowlist resolved to IP rules); Linux bwrap (`--ro-bind / /` +
    `--bind` writable roots + fresh tmpfs/dev/proc + `--unshare-net`).
  - Policy from `CapabilityMask`: no `fs-write` means no writable roots; network
    opens only when both the plugin declares it and the config allows it.
  - `off` without `approval.mode = yolo` is `WF6101` at startup; backend failure
    is `WF6102` and the command never runs unsandboxed.
  - Wired into `wfshell.Service` (`SetSandbox`) and verified end to end through
    `wf run` on macOS and on R9000P (Ubuntu, kernel 7.0, bwrap present).
  - CI `sandbox` matrix job (ubuntu + bubblewrap, macOS) plus bubblewrap in `go`.
- Verified: full suite green locally and on Linux; probe matrices pass on both
  platforms; `BenchmarkConfine` 17.7 µs (macOS) / 159 µs (Linux). Scorecard 36
  green / 2 partial / 6 red, D6 now fully green.
- Differences recorded honestly: Linux runs bwrap only (Landlock not layered →
  BF-0502-LANDLOCK); per-host net allowlist on Linux refuses rather than opening
  all traffic (BF-0502-NET-PERHOST).
- Next: D8 remaining (0702 ACP, 0004 control) or D1.1 wire-equality.

---

## 2026-12-23 — Grok — 0501 approval.policy done (D6.2 green)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: added the approval policy plugin and its guard.
  - `internal/wfapproval`: pure `Decide` (deny > ask > allow), `Broker` tickets,
    `Allowlist` with doublestar globs, stdin answerer on a tty, `WF6001/6002/6003`,
    `ApprovalRequested/Resolved/Denied` events, `BenchmarkDecide` 4.5 ns.
  - `mode = "ask" | "yolo"` under `[approval]`; default is ask + headless deny.
  - `Decide` is pure; the guard assigns the ticket and blocks, so the tool never
    runs before an answer.
  - Fixed a real composition bug: `wfplan` used `SetWriteGuard`, which wiped the
    approval guard because `tool.todo` is in the headless preset and initialised
    after approval. Both now use `AddWriteGuard`.
  - Fixed `ci`/`coding` presets referencing the non-existent `approval.ask`.
- Verified: full suite green; race on six packages; binary e2e covers PTY yes,
  no-tty deny and allowlist; audit golden, preset golden and config catalog
  regenerated.
- Next: `0502` sandbox (D6.1) to close D6.

---

## 2026-12-23 — Grok — 0603 mcp.client done (D8.3 green)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: added the MCP client with two transports and injected its tools.
  - `internal/wfmcp`: NDJSON stdio (bounded frames → `WF6603`) and Streamable
    HTTP (JSON or SSE `data:` bodies, `Mcp-Session-Id`, one 401 token refresh);
    `initialize` handshake before any RPC, exponential reconnect 1s→30s with a
    5-attempt budget (`WF6604`), per-server semaphore, `mcp__<server>__<tool>`
    names capped at 64 chars with a sha256 suffix, reversible `mcp_...` pin ids,
    `WF6602` for servers that differ only by `-`/`_`.
  - Results go through the existing registry choke point, so redaction then
    24 KB shaping/spill apply to MCP output like any other tool.
  - `mcp.client` is opt-in (not in the headless preset): it spawns processes and
    touches the network. A server that fails to join is reported via
    `McpServerFailed` and skipped rather than failing the run.
- Verified: full suite green; `tests/wfmcp` 14 tests including a real stdio
  server process and an httptest HTTP server; `BenchmarkToolInjection` 68.6 µs
  for 100 tools; audit golden and config catalog regenerated.
- Next: `0501` approvals / `0502` sandbox (D6), or `0702` ACP (D8.4).

---

## 2026-12-23 — Grok — 0601 hooks.claude-compat done (D7 green)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: added the Claude-compatible hook dispatcher and wired it into the tool
  pipeline, the engine and `wf run`.
  - `internal/wfhooks`: 18 events with Pascal/snake/camel + grok aliases, Claude
    `settings.json` and TOML configs, serial chains with chained `updatedInput`,
    fail-open on spawn error / timeout / bad JSON, `HookFired`/`HookFailed`
    events, `sh -c` runner with exit 0 / 2 / other semantics.
  - Gating is limited to `PreToolUse` (tools), `PreCompact` (skip compaction) and
    `Stop` (another turn, capped at 3); the other 15 events only contribute
    context.
  - Tool pipeline: new `PreTool` seam (before repair/validate, so rewritten args
    are schema-checked) and `AddPostTool` (after redaction/shaping, additions
    re-redacted).
  - Engine: `TurnCtx.ModelHook` and `TurnCtx.CompactHook`.
  - Plugin is opt-in (`coding` preset or `enable = [...]`), project
    `.claude/settings.json` needs `--trust-project`.
- Verified: full suite green; race on seven packages; `BenchmarkDispatch`
  2.19 µs; binary e2e proves deny, rewrite, fail-open and redaction of the deny
  reason; audit golden and config catalog regenerated.
- Next: `0603` MCP client, then `0501`/`0502` for D6.

---

## 2026-12-22 — Grok — 0602 core.policy done; merged config reaches plugins

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: implemented the pre-graph policy stage and closed `BF-D7.3` + `BF-0002-PLUGINCFG`.
  - `internal/wfpolicy`: parses managed `[requirements]` (`plugin_abi`, `lock`,
    `values` with quoted dotted keys), injects forced values as the last managed
    rank, rejects any lower-layer write to a locked key with `WF6501`, and pins
    the project trust gate (`WF6503` when `.wf/` exists untrusted).
  - `wfconfig`: exported `Layers`, `ApplyLayer`, `SetPath`/`GetPath`; added
    `LayerRemote` and `Options.Locked` so policy owns the lock error instead of
    colliding with 0002's `WF1011` pins. Managed files are now optional (a
    missing `/etc/wf/managed.toml` no longer fails every run) but still fail
    closed when present-and-broken.
  - `wfrun`: policy runs before the graph, writes the merged table to a 0600
    temp file and points `WF_CONFIG` at it, so every plugin reads all four
    layers; installs a read-only guard via the new `AddWriteGuard` (composes with
    the 0305 plan gate) and records `wf.policy` provenance in the session.
  - `wf run --trust-project`; `wf policy show|locks [--json]`; `WF6500`–`WF6503`.
- Verified: `go test ./...` green; race on the six touched packages green;
  `BenchmarkMerge` 60.7 µs (target < 5 ms); `TestE2EProjectOverrideExitsWF6501`
  proves no provider request is sent; `TestReplayConfigProvenanceInSessionHeader`
  proves the audit record survives a reopen.
- Next: `0601` hooks (the last red D7 criterion), then `0603` MCP client.

---

## 2026-12-22 — Grok — 0505 credentials.file closed (D6.4 green)

- Where: `/Users/crayonlu/Code/wdf` · `main`
- Did: finished the two open 0505 ACs and closed BF-D6.4.
  - AC-01: mode is asserted on open, on every read and after every write; a
    `sync`/`rename` failure rolls back both the file and the in-memory map, and
    the old 0600 file stays byte-identical (`FailWriteForTest` seam). Added
    `[plugins.options."credentials.file"]` settings plus `strict_mode`, which
    turns the startup repair into a hard `WF6301` while the next start is clean.
  - AC-02: resolved values are registered with `redact.default` under the
    non-secret origin `credential:<ref>`, so an accidental echo becomes
    `[REDACTED:credential:N]` before shaping; the vault persists only origin
    labels and `Restore` calls back into the store (`SecretOriginResolver`).
  - New `wf credentials add|list|remove|check`; values enter through stdin only.
  - New kernel types: `CredentialResolved` capability event,
    `SecretRegistrar`, `SecretOriginResolver`; placeholder kind now follows the
    origin (`credential` vs `env`).
- Verified: `go test -race ./...` all pass; 10 new tests in `tests/wfcredentials`
  plus 2 CLI tests (16 in that package total); `BenchmarkResolve` 1.29 µs/op;
  lint gates (file size, AC names, issues, docs) pass. Scorecard 32 green /
  2 partial / 10 red.
- Next: `0602 core.policy` (closes BF-D7.3), then `0501`/`0502`.

---

## 2026-12-22 — Grok — 0002 closed

- Did: added the schema-vs-validator property test; all 0002 ACs are green.
  `0002 core.config` is done (four layers, managed pins, interpolation, trust,
  strict validation, catalog, preset golden, layers CLI). Scorecard D7.3 green
  (31/3/10). Remaining non-blocking polish: precise schemas for no-option
  plugins and the `wf config layers` naming convergence.
- Verified: `go test -race ./...` 542 passed / 80 packages; all lint gates pass.
---

## 2026-12-22 — Grok — core.config second increment (0002)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfconfig, wfcli, wfcore
- Did: per-plugin config schemas (provider/tokens/redact/session/schedule/team/
  workflow, permissive `{}` for no-option plugins), `ValidateValue` with
  WF1008/WF1009/WF1010, option validation wired into `Validate`, a deterministic
  `docs/config-catalog.json` with `wf config catalog --check|--write`, preset
  expansion golden (`tests/testdata/presets.golden`), corrupt-TOML and
  unreadable-managed regressions, and load determinism. AC-1/2/4/5/6/7/8/9/10/11
  now green; AC-3's rapid property test remains.
- Verified: `go test -race ./...` 541 passed / 80 packages; `check-ac-tests`
  379 named tests; docs/issues/file-size lint pass.
- Next: AC-3 property test, precise schemas for the remaining plugins, and CLI
  naming unification; then 0505/0602.

---

## 2026-12-22 — Grok — core.config first increment (0002)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfconfig, wfcli, wferr
- Did: four ordered TOML layers (env < user < project < managed) with per-leaf
  provenance, managed pins (WF1011), only ${VAR}/$VAR interpolation (managed is
  verbatim), project-trust gating, strict unknown-key/preset/plugin-id validation
  (WF1008/WF1012), redacted dump and a `Secret` type. Added
  `wf config layers validate|dump|get|catalog` while keeping the existing
  provider-config `wf config validate|dump` behaviour.
- Verified: `tests/wfconfig` 6 tests + two layers CLI tests; `go test -race ./...`
  533 passed / 80 packages; lint gates pass.
- Next (0002 remainder): per-plugin ConfigSchema + catalog --check, preset graph
  golden, WF1010/type schema tests, and the final CLI naming.

---

## 2026-12-22 — Grok — Open 0106, start config work

- Where: /Users/crayonlu/Code/wdf · main · issues, docs
- Did: opened `0106 provider.wire-adapters` to track the 11 missing provider families
  and their fixture matrix (the real blocker behind BF-0103-LIVE13); linked it from
  the index, roadmap and BACKFILL. Next: 0002 core.config.
---

## 2026-12-21 — Grok — Team board durable log and tools (BF-0405-DURABLE)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfteam, wfdurable, tests/wfteam
- Did: `wfteam.Durable` appends every board mutation as a `team` entry and
  `LoadDurable` replays the log into a board; the `team.taskboard` plugin now
  requires `session.sqlite` + `tool.registry`, binds the durable board, and
  registers `team_task_create/list/update` on the tool registry. A stale
  revision surfaces as WF5502 through the tool surface.
- Verified: `TestDurableBoardReplays` (revision/status survive replay) and
  `TestTeamToolsThroughRegistry` (create/list/claim + stale rejection + two
  durable entries); `go test -race ./...` 525 passed / 78 packages; audit golden
  regenerated; lint gates pass.
- Next: BF-0103-LIVE13 needs adapter wiring for 11 families (only openai/anthropic
  constructors exist), so it is a separate increment; then 0002 config.

---

## 2026-12-21 — Grok — Wave 0: close directly-buildable backfills

- Where: /Users/crayonlu/Code/wdf · main · scripts, internal/{wfcore,wfdurable,wfredact,wfsubagent,wfsessearch,wfcli,wfrun}, tests
- Did: closed 17 BACKFILL entries that needed no new issue. AC lint now resolves all 363 green AC
  names to Go tests; core coverage rose to 85.3%; a 26-plugin inventory golden audits the built-in
  set; every implemented kind is registered (subagent.inproc was missing); retry honors Retry-After
  within budget; 8-way subagent p95 stays at 1.01x; replay requests are byte-identical; SIGKILL
  mid-stream resumes; 50 turns stay at 24MB Sys; entropy secrets are redacted and env-origin
  placeholders restore across processes without persisting values; durable v0→v1 migration keeps
  entry bytes; `wf workflow` and `wf schedule` CLIs land; session search updates per run.
- Verified: `go test -race ./...` 523 passed / 78 packages; `go vet`, docs/issues/file-size and the
  new AC lint pass. Scorecard 30 green / 3 partial / 11 red.
- Remaining directly-buildable: BF-0103-LIVE13 (12-13 SSE fixtures) and BF-0405-DURABLE
  (team board → 0105 log + tool surface); both are full increments on their own.

---

## 2026-12-21 — Grok — Live Conatus run, CI YAML, continue bug fixes

- Where: /Users/crayonlu/Code/wdf · main · .github/workflows, internal/wfrewind, wfcontinue, wfrun, wfcli, tests
- Did: fixed the CI workflow YAML (an unquoted step name contained a colon). Ran the live Conatus free
  provider test (end_turn, 53 tokens) and a real `wf run` (stop, 1916 tokens). Live testing exposed
  three defects: the shadow-git tree sorted plain names instead of git's `dir/` order (WF7202 on any
  workspace with `a/` and `a.txt`), continue treated the injected `<runtime-context>` as the user's
  request, and `wf continue --auto` injected the message twice while its prefix hash was empty.
  Also fixed: `wf run` leaked `WF_SESSION_ID` across in-process runs; auto now stops when
  `ask_user` ran; redelivery executes tool batches instead of falling back.
- Verified: `go test -race ./...` 502 passed / 77 packages; live `wf run` stop/exit 0/usage 1916,
  live `wf continue --dry-run` shows the real objective with a stable 64-char prefix hash, live
  `--auto --max-turns 1` produced a real assistant turn; `TestTreeOrderingWithDirPrefix`,
  `TestResendExecutesToolBatch`, `TestAskUnderHeadlessRun` (AskedUser), `TestViewFromDurableSession`
  (dynamic context skipped). Lint gates pass.
- Next: BF-0402-CLI (workflow CLI), BF-0403-DAEMON (cron tick), BF-0405-DURABLE.

---

## 2026-12-21 — Grok — Continue wiring: durable view, snapshot, CLI (0404)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfcontinue, wfcli, wfrun, wfengine, wfcore
- Did: `ViewFromSession` now extracts the resolver view from durable entries and the
  `wf.plan`/`wf.todo` documents (plan checkboxes from the plan file, handoff from the last compaction,
  last failure from tool results); `Inject` appends exactly one user message. Request snapshots are
  stored in the session's `wf.continue` document via a new `TurnCtx.OnRequest` hook, and a successful
  turn marks them committed. `--resend` redelivers the stored canonical body through the provider
  without appending any message; a tool-call response falls back to `WF5407`. New `wf continue`
  supports `--list/--from/--pick/--auto/--max-turns/--resend/--dry-run/--explain/--json`; `--auto`
  reuses the injected headless runner and hashes session growth for no-progress detection. Also fixed
  `wf run` leaking `WF_SESSION_ID` between in-process runs.
- Verified: `go test -race ./...` 500 passed / 77 packages; new `TestViewFromDurableSession`,
  `TestSnapshotRoundtrip`, `TestResendSnapshot`, and four `TestContinue*` CLI tests; lint gates pass.
- Next: BF-0404-ASK (auto cannot see ask_user yet), BF-0404-RESEND-TOOLS (tool-call redelivery), or
  0002 config.

---

## 2026-12-21 — Grok — Continue resolver, bounded auto loop, request redelivery (0404)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfcontinue, wfcore, wferr, tests/wfcontinue
- Did: `continue` resolves unfinished work deterministically (goal > todo > plan > last request >
  failure > handoff > assistant > rewind) and scores candidates with five fixed factors. Completion
  needs structural evidence (goal/todo/plan), so an assistant saying "done" never counts. `Auto`
  bounds the loop (default 5, cap 20) and stops on no progress, repeated failure, compaction, budget,
  ask_user or error. `Select` filters by cwd/git-root, 7-day window, non-subagent/archived/dismissed,
  with 0.65 single-candidate and 0.60+0.15 gap rules. `DryRun` renders the one user message and proves
  the prefix hash is unchanged. `ResumeLastRequest` redelivers the exact snapshot body only when no
  progress was committed, the digest matches and the failure is retryable (otherwise WF5407).
  `Locker` rejects a second continuation of the same session (WF5404).
- Verified: `tests/wfcontinue` 20 tests + `BenchmarkResolve` (206ns, no model calls); `go test -race
  ./...` 493 passed / 77 packages; lint gates pass.
- Next: BF-0404-WIRE / RESEND / CLI; the resolver reads a host-extracted View today.

---

## 2026-12-21 — Grok — Workflow DAG, scheduler/goal, team task board (0402/0403/0405)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfworkflow, wfschedule, wfteam, wfcore, wferr, tests
- Did: `workflow.dag` validates a restricted AST (cycle WF5201, unknown dep WF5202, non-AST WF5203),
  layers the DAG and runs same-layer nodes concurrently with a width cap; verifier nodes are forced
  to the read-only kind and a missing/invalid verdict fails closed (WF5205); state is written
  atomically and resume skips done nodes only when the graph hash matches (WF5204).
  `schedule.cron` persists rules and goals in one atomic JSON, supports at/every/cron/daily/weekly
  with a 60s floor, delivers each fire once, and enforces the goal state machine (blocked needs a
  reason WF5304, round cap becomes blocked/round-limit, infra pause disarms until resume WF5306).
  `team.taskboard` is a CAS task board: stale revisions WF5502, dependency readiness/cycles WF5504,
  advisory write-scope warnings, reassignment to configured members only (WF5505), tombstones and a
  256-task limit (WF5506), with event replay.
- Verified: `go test -race ./...` 470 passed / 75 packages. New suites: `tests/wfworkflow` (9 +
  benchmark), `tests/wfschedule` (8 + benchmark), `tests/wfteam` (9 + benchmark); results in
  `benchmarks/results/2026-12-21-{workflow,schedule,team}.json` (1.16ms per 8-wide layer ≈6.9×,
  66µs per 256-rule tick, 13µs per 256-task list). Lint gates pass.
- Next: BF-0402-CLI, BF-0403-DAEMON, BF-0405-DURABLE; 0404 continue.

---

## 2026-12-21 — Grok — Secret redaction at the tool choke point (0504)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfredact, wftool, wfcore, wferr, tests/wfredact
- Did: `redact.default` (secret-redactor kind, enabled by default) replaces Anthropic/OpenAI/AWS/
  GitHub/Google/Slack/JWT/PEM secrets plus configured env values with stable
  `[REDACTED:kind:n]` placeholders. `Registry.invokeOne` and `errResult` both pass through the
  redactor, so success output, tool errors and panics are covered and the shaper/spill only ever see
  redacted text. `Restore` round-trips on the write-back path and fails closed with WF6202 for an
  unknown placeholder; counts carry kinds only. `enabled=false` yields an identity redactor and
  `Config.Warning()` returns WF6201.
- Verified: `tests/wfredact` 11 tests (kinds, stability, idempotence, restore, counts, disabled,
  env values, registry result/error/shaper); `go test -race ./...` 444 passed / 69 packages; lint
  gates pass. Scorecard D6.3 green (22 green / 7 partial / 15 red).
- Next: 0402 workflow DAG, 0403 scheduler, 0405 team task board.

---

## 2026-12-21 — Grok — Incremental session index reconcile (0204 AC-9)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfsessearch, wfcli, wfcore, tests/wfsessearch
- Did: `Reindex` is now an incremental reconcile instead of delete-all/insert-all. It stats each
  session file, skips unchanged `mtime+size`, extracts changed files, compares the content hash and
  only upserts when the content differs; rows for removed files are deleted. `Rebuild` stays as the
  explicit full path (recovery/diagnosis). `wf search` reconciles before every query by default, with
  `--rebuild` for a full pass and `--no-refresh` to use the cache as-is. The schema adds
  `source_mtime`/`source_size` and migrates existing cache DBs in place.
- Verified: `tests/wfsessearch` adds `TestIncrementalReindexSkipsUnchanged`,
  `TestIncrementalReindexUpdatesOneSession`, `TestIncrementalReindexDeletesRemovedSession`,
  `TestRebuildMatchesIncremental`; `go test -race ./...` 432 passed / 67 packages; lint gates pass.
- Next: BF-0204-VECTOR (vector adapter) and BF-0204-PUSH (event-driven updates once 0105 exposes
  the hook).

---

## 2026-12-21 — Grok — Anthropic exact count + session search (0201 AC-9, 0204)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfprovider, wfcontext/tokens, wfengine, wfsessearch, wfmemory, wfcli, wfrun
- Did: `provider.goai` now supports `kind="anthropic"` and implements `wfcore.TokenCounter` via
  `POST /v1/messages/count_tokens`; the engine asks for an exact count only when the projection
  reaches `count_tokens_threshold_pct` (default 60), primes the meter with it, and falls back to the
  estimate on failure. The count is authoritative but not billed, so the account stays untouched.
  Added `wf search` and `memory.search`: a rebuildable session FTS index
  (`~/.wonderful/index/sessions.sqlite`) with content-synced triggers, bm25 title weight 10, cwd
  filter, UUID-prefix substring match, CJK LIKE fallback, tie-break `updated_at DESC, session_id
  ASC`, corruption quarantine and a 300s reindex lease. Session docs decode through the 0105 codec;
  `wf.agent` now persists `cwd` so the filter is real. Memory search gained the same CJK fallback.
- Verified: `go test -race ./...` 426 passed / 67 packages. New tests: `TestAnthropicCountTokens`
  (path/headers/body), `TestExactCountOnlyNearWindow`, `TestPrimeUsesExactCountWithoutBilling`,
  `tests/wfsessearch` 8 tests (title rank, cwd, CJK, UUID, reindex equality/tie-break, corruption,
  lease, no vector table), `TestMemoryRankPrefersMoreMatches`, `TestCJKSearchFallsBackToLike`,
  `TestSearchJSON`. Lint gates pass.
- Next: BF-0204-VECTOR (vector adapter) and BF-0201-COUNTTOKENS-LIVE (real Anthropic key); 0204's
  incremental index waits on a 0105 event hook.

---

## 2026-12-21 — Grok — Token surface reprice, structural density (0201 follow-up)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfcontext/tokens, wfcore, wfengine, tests/wftokens
- Did: borrowed the parts of the reference harnesses that improve token counting only (no pricing).
  The anchor is now `{provider total, message-surface price}`: `Projected` applies a signed
  `currentSurface - anchorSurface` delta, so a compaction shrinks the projection immediately while
  the provider anchor stays valid; only a model switch, rewind or reset invalidates it. `Observe`
  prefers the provider's `totalTokens` (pi), falling back to prompt+completion. Pricing adds 4-token
  role framing and 4-token block framing per message (deepseek) and prices tool-call JSON at two
  bytes per token (Claude Code). Cache attribution for the first post-compaction call uses the new
  `NoteCompaction`, which no longer drops the anchor. Waterlines become eligible again after the
  projection drops below them.
- Verified: `go test -race ./...` 412 passed / 65 packages; `TestCompactionRepricesWithoutDroppingAnchor`
  proves the anchor survives compaction with a negative delta and that a model switch is stale;
  `TestProjectedEqualsAnchorAfterObserve` covers the signed delta path. `go vet`, `check-docs`,
  `check-file-size`, `check-issues` pass.
- Next: BF-D5.3 reference comparison; optional Anthropic `count_tokens` exact path (Claude Code's
  approach) without BPE tables.

---

## 2026-12-21 — Grok — Token meter and usage ledger (0201)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfcontext/tokens, wfcore, wfprovider, wfengine, wfrun, wfcli
- Did: new `context.tokens` plugin (`token-meter` kind) with one calibrated estimator for two
  separate readings: `Projected` (anchor prompt+completion + CJK-aware estimate for the tail; drives
  waterlines and is never accounted) and `Observe` (provider truth; the only input to the session
  account and ledger). Ratio/overhead calibration: median of 8 samples + EMA, ratio clipped to
  [0.05,1.0], overhead ≤ 0.5×window. Persistent `~/.wonderful/usage.sqlite` with
  `usage_daily`/`cache_daily` keyed by `(day, model)`, main-loop vs side buckets, `partial` cost
  semantics, six cache-miss kinds. Budget caps (`max_session_input/output/spend`) gate the next
  request with `WF4110`; unreadable ledger is `WF4112` and `wf usage` says "unavailable" instead of
  printing zero. Engine calls budget/projection before each request and observes after it; a
  committed compaction invalidates the anchor. Also fixed a cross-wire bug: Anthropic/Bedrock report
  cached tokens outside `input_tokens`, so the canonical prompt now adds them (OpenAI/Google already
  include them). New `wf usage --json|--day|--model` command.
- Verified: `go test -race ./...` 412 passed / 65 packages; `tests/wftokens` covers ratio convergence
  (±5%), projection equality, estimate-never-accounted, budget refusal before the provider call,
  cache-miss attribution table, ledger accumulation across connections, `WF4112` unreadable ledger,
  waterline once-per-crossing; `tests/wfrun` binary proves `usage --json` equals sqlite and an
  unreadable ledger exits non-zero without a zero account. `go vet`, `check-docs`,
  `check-file-size`, `check-issues` all pass.
- Next: BF-D5.3 needs a reference binary for the ≤ comparison; cost account (BF-0201-COST) waits on
  provider cost fields or a local price table. Otherwise 0204 memory search or 0002 config.

---

## 2026-12-21 — Grok — Image attachments and shadow-git rewind (0207, 0503)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfattach, wfrewind, wfdurable, wfcore, wfrun, wfcli
- Did: 0207 `attach.image` ingests images and PDF pages: MIME allow-list, decode-bomb guard,
  truncated-JPEG/CRC checks, 2000px downscale, PNG/JPEG budget search, SHA-256 refs stored in
  `message.ItemUser.Attachments` and replayed as `data:` URLs; rejected files leave a visible
  placeholder. PDF rendering is a pluggable backend (poppler by default). 0503 `rewind.shadowgit`
  keeps a bare shadow git per workdir, checkpoints every user turn, restores files/conversation/both,
  discloses four kinds of irreversible side effects as structured events, supports exact undo, and
  refuses to claim success when the scan is incomplete (WF7204). Conversation rewind is an
  append-only `KindRewind` entry; the projection ignores everything after it.
- Verified: `go test -race ./...` all green (29 packages). `tests/wfattach` (8) covers limits,
  corruption, budget, PDF ranges and provider blocks; `tests/wfrewind` (6) covers roundtrip, git
  isolation, disclosures, undo, fail-closed and truncation; `tests/wfrun` proves image replay across
  runs and that a rewind removes the abandoned turn from the next request.
  Benchmarks: `benchmarks/results/2026-12-21-attach-rewind.json` (attach 49.6 ms, checkpoint 3.8 ms).
- Next: 0207 TUI placeholder (BF-0207-TUI, blocked on 0801), or 0201 token meter.

## 2026-12-21 — Grok — SKILL.md discovery with progressive disclosure (0206)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfskill, wfprompt, wfcli, wfrun
- Did: `internal/wfskill` discovers skills from `builtin://` (compile-time constants), `~/.wf/skills`
  and `<project>/.wf/skills` up to the git root, with builtin < user < project precedence and
  realpath dedupe. Frontmatter requires name/description/when; a missing description falls back to
  the first body paragraph with a warning. Only summaries (name/description/when/path/sha256) enter
  the prompt, as a Dynamic segment registered through the 0205 factory, so the frozen prefix never
  changes. `load_skill` returns the body on demand and verifies the digest. Budget overflow is
  WF4105, a template override that loses the 0205 placeholders is WF4106.
- Verified: `go test -race ./...` 373 green. `tests/wfskill` covers precedence, frontmatter rules,
  summary-only prompt, digest-checked loading, budget, overrides, determinism and a 200-iteration
  random-catalog property; `tests/wfrun` proves the first request has summaries only and the second
  has the body. Benchmark: `benchmarks/results/2026-12-21-skills.json` (18 skills, 849 summary
  tokens, 10 µs render).
- Next: reference-baseline comparison (BF-0206-REF), or 0207 attachments.

## 2026-12-21 — Grok — Prompt factory and frozen prefix (0205)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfprompt, wfrun, wfcore
- Did: `internal/wfprompt` makes the system prompt a factory: anything registers a `Factory`
  (process-wide `RegisterFactory` or runtime `Assembler.Add`, same-name replaces) and the assembler
  sorts segments by (order, name), freezes identity/policy/instructions/tool schemas into
  `FrozenPrefix`, and keeps per-turn material (date, model, memory) in `Dynamic`. Instruction files
  are discovered from the git root down to the workspace, `@path` imports inline with depth/cycle/
  escape checks and per-file SHA, untrusted `<` tags are escaped, and template overrides must keep
  their required placeholders. `wf run` now sends the assembled prefix as the system prompt and the
  dynamic block as a second user message, so `messages[0]` never changes.
- Verified: `go test -race ./...` 358 green. `tests/wfprompt` covers ordering/digest, dynamic
  stability, discovery order, imports, schemas, overrides, escaping; `tests/wfrun` proves
  `messages[0]` is byte-identical across compaction and across resumed runs. Benchmark recorded in
  `benchmarks/results/2026-12-21-prompt.json` (1069 B bare, 6870 B with AGENTS.md, 22 µs/assembly).
- Next: reference-baseline comparison (BF-0205-REF), or 0206 skills as a registered factory.

## 2026-12-21 — Grok — Markdown memory with an approval inbox (0203)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfmemory, wfcli, wfcore
- Did: `internal/wfmemory` implements `memory.markdown-fts`: Markdown files are the truth
  (`MEMORY.md` index + `topics/*.md`), SQLite FTS5 is a rebuildable index. Model-originated writes go
  through `inbox.jsonl` as `add/update/delete` proposals that only a human accept/reject applies;
  `remember` is the explicit direct path. Added SafeJoin (traversal, NUL, %2e, symlink escape),
  entrypoint truncation (200 lines then 25 KB), dedup by normalized text, audit table with
  before/after sha, session-scope isolation, corrupt-index quarantine + rebuild, and the `memory`
  tool. CLI: `wf memory add|read|search|review|reindex|log`.
- Verified: `go test -race ./...` 348 green. `tests/wfmemory` covers AC-1..9 plus truncated inbox
  lines and corrupt-index recovery; `tests/wfmemory/cli_test.go` proves a write in one process is
  readable/searchable in another and survives `reindex`.
- Next: 0205 prompt assembly (inject the truncated entrypoint, BF-0203-INJECT), or 0503 rewind.

## 2026-12-21 — Grok — Four-layer context compaction (0202)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfcontext, wfdurable, wfengine, wfrun, wfcore
- Did: `internal/wfcontext` implements `context.compact`: L0 spill (reuses tool.output's spill/recall),
  L1 prune (turn/token/tool protection, batched), L2 summary (pi-style cut point that never splits a
  tool pair, fixed Markdown skeleton, `length` rejected as WF4202), L3 `<runtime-state>` + optional
  handoff file. 6-level failure ladder with precompute cache, failure breaker, cancellation and a
  pure plan/apply split. Durable `KindCompaction` entries project as
  [head user, summary, runtime-state, tail]; a later reset voids them. Engine compacts before each
  request and re-derives from the log.
- Verified: `go test -race ./...` 334 green. `tests/wfcontext` (18) covers cut-point invariants,
  apply purity, all six ladder levels, precompute cache hit, breaker, cancellation, determinism, L0
  spill; `tests/wfrun` proves end-to-end that the post-compaction request keeps `messages[0]`
  byte-identical, carries the summary and drops the pruned prefix; `tests/wfdurable` covers
  projection/reopen/reset. Live probe harness added but blocked on conatus free-model output cap and
  rate limits (BF-D1.4).
- Next: 0203 memory store, or 0503 rewind (D1.5).

## 2026-12-21 — Grok — Plan approval gate in headless runs (0305)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfplan, wfengine, wfheadless, wfcli, wfrun
- Did: `wf run --plan` enters Planning and seeds `plan.md`; `--approve` sets `Gate.SetAutoApprove`
  (replacing the `WF_PLAN_APPROVE` env hack). `plan.md` is the only writable target while the gate is
  closed. An unapproved submit returns `WF3604` with `ToolResult.StopTurn=plan_awaiting_approval`; the
  engine commits the tool batch and ends the turn with that reason, which maps to exit 0 and
  `run_result.plan_approved=false`. `wf run` now also honours `[plugins]` preset/enable/disable from
  WF_CONFIG. Added `ExitPlanAwaitingApproval`, `StopReasons()` (exhaustive exit-code test).
- Verified: `go test -race ./...` 309 green; `tests/wfrun` covers blocked write, plan-file write,
  awaiting-approval stop and approved continuation in-process and through the real binary.
  AC-305-03 green; BF-0305-HEADLESS closed.
- Next: 0202 compaction (D1.3/D1.4/D3.4/D4.3), or 0503 rewind.

## 2026-12-21 — Grok — Wire `wf run` to the real graph; close 0701 and 0306

- Where: /Users/crayonlu/Code/wdf · main · internal/wfrun, wfcli, wfengine, wfcore, wfask
- Did: `internal/wfrun` boots the new `headless` preset (engine/provider/session/credentials/tools),
  appends the prompt to the durable conversation, runs one turn and maps the outcome. Added
  `TurnOutcome.Usage` (summed per request), `TurnCtx.Retries`, `--retries`, `WF8003`, session-id
  propagation, and a text-delta agent-event path. Engine fixes the testkit exposed: `MaxTurns` now
  bounds total requests (tool loops stopped only by the guard before), guard reminders are values
  (a pointer broke the next request with WF2003), and the engine resolves provider/registry after
  the whole graph initialises (optional deps are not ordered edges).
- Verified: `go test -race ./...` 304 green (15 in `tests/wfrun`, 5 of them real-binary e2e:
  stop/error/max_turns exit codes, non-zero usage, ask non-TTY event pair). Live qiniu/conatus-free
  through the built binary: `{"stop_reason":"stop","exit_code":0,"text":"pong","usage":{"total_tokens":76}}`.
  AC-0701-1..7 and AC-306-01..08 green; BF-0701-BINARY and BF-0306-BINARY closed.
- Next: 0305 AC-03 (`wf run --plan/--approve`), then 0202 compaction.

## 2026-12-21 — Grok — Implement 0901 testkit; fault matrix exposed two provider bugs

- Where: /Users/crayonlu/Code/wdf · main · internal/wftestkit, internal/wfprovider, tests/wftestkit
- Did: `internal/wftestkit` — scripted fake provider serving OpenAI chat-completions and Anthropic
  Messages SSE on one loopback port (`Step` queue, `cut_after_bytes`, `chunk_delay_ms`,
  `repeat_last`, request recording), SSE builders for text/tool-call/usage on both wires, a strict
  gateway (token budget, system prefix, tool pairing, message count → 400), a real-binary runner
  with a PTY variant and a HOME/XDG/TMPDIR sandbox that drops proxy vars, and replay fixture
  normalization (`E2E_UPDATE=1`). SSE fixtures + a replay golden under `tests/testdata/`.
  The matrix found three real defects, all fixed: goai retried quota 429s like rate limits, a
  `tool_use` turn was reported as `end_turn` because the finish reason lives on `ChunkStepFinish`,
  and a ctx-cancelled stream looked like a clean end. Retry is now a typed policy in
  `provider.goai` (quota fail-fast, 429/5xx/transport retry, no replay after emitted output,
  Retry-After honored), with goai's own retry disabled.
- Verified: `go test -race ./...` 293 green (27 in `tests/wftestkit`); live qiniu/conatus-free run
  passed against the real endpoint after the retry change; check-issues/docs/file-size OK.
  AC-0901-1..7 green; BF-D4.4 closed; 0103 gains AC-07.
- Next: wire `wf run` to the provider graph to close BF-0701-BINARY, then 0202 compaction.

## 2026-12-21 — Grok — Audit issue/AC sync against the code

- Where: /Users/crayonlu/Code/wdf · main · issues/, BACKFILL.md, docs/012, docs/scorecard-status.md, tests/wfweb
- Did: verified every AC row that cites a Go test name against the actual `func Test…`/`Benchmark…`
  symbols; rewrote 76 verification cells in 12 issues (0001, 0101–0104, 0301–0306, 1002) from
  plan-style snake_case names to the real tests. Split the binary-only claims out of green ACs:
  0306 gains AC-306-08, 0701 gains AC-0701-7, both ⬜ behind BF-0306-BINARY / BF-0701-BINARY.
  Added `TestWebFetchOutputIsShapedAndSpilled` and closed 0307 AC-07, so 0307 is done. Marked 0401
  done (real ACP/SDK launcher stays BF-D8.5). Moved two malformed BF rows into the open table and
  added BF-0701-BINARY / BF-0105-MIGRATE; re-baselined scorecard-status to 16 green / 5 partial /
  23 red; added D3.5, D8.1, D8.2 evidence; docs/012 records errgroup and fuzzy; index count 44.
- Verified: `go test ./...` 266 green, `go vet`, check-issues (44), check-docs (737), check-file-size.
  Found and recorded one real gap: **0901 testkit is not implemented** (no fake provider/PTY/fault
  matrix), so D4.4/D9.1 remain red.
- Next: 0901 testkit, then wire `wf run` to the provider graph to close BF-0701-BINARY.

## 2026-12-21 — Grok — Implement 0701 interop.headless

- Where: /Users/crayonlu/Code/wdf · main · internal/wfheadless, wfcli, wfcore
- Did: `internal/wfheadless`: OutputFormat (plain/json/stream-json), StopReason enum, RunResult, single `ExitCode` mapping (0/1/2/3/130), `Writer` (OnAgent + Result) with dense `seq` NDJSON `wf.event.v1` and terminal `run_result`; `wfcore.ExitMaxTurns`/`ExitBudgetExceeded`; engine returns max_turns after the loop; `wf run --prompt --output-format` CLI with injectable HeadlessRun. Added WF8001/WF8002.
- Verified: `go test -race ./...` (headless format/seq/exit code tests, wfcli run tests). Lints.
- Next: wire wf run to the real provider graph (preset sdk), 0901 kill/resume e2e.

## 2026-12-21 — Grok — Finish 0401: subagent tools, task records, depth, bench

- Where: /Users/crayonlu/Code/wdf · main · internal/wfsubagent
- Did: five subagent tools (`spawn_task`, `wait_task`, `send_task`, `stop_task`, `list_tasks`) via `NewTools`; `Options.Tasks` creates a `wftask` subagent task per spawn and completes/fails it; `MaxDepth` gate (`WF5105`) and `Depth` on Info; benchmark `BenchmarkSubagentSpawnWait1/8` (per-subagent ~2.5µs→~2.0µs at 8 concurrent); tests for tools surface, task records, depth.
- Verified: `go test -race ./...` 257 green; lints pass. AC-401-01..08 updated to the real tests; remaining caveat: real ACP/SDK launchers are backend labels only.
- Next: 0701 headless + 0901 kill/resume e2e.

## 2026-12-21 — Grok — Plan/todo/ask documents and subagent runtime core

- Where: /Users/crayonlu/Code/wdf · main · internal/wfplan, wfask, wfsubagent
- Did: `wfplan.DurableGate`/`DurableTodos` persist plan/todo as `wf.plan`/`wf.todo` documents on transitions; `wfask.Durable` records questions+outcome as `wf.ask`; new `internal/wfsubagent` runtime core: global 8 / per-parent 4 quota (`WF5102`, no queue), paired start/stop events, kind read-only defaults, worktree dir isolation and reclaim, timeout→aborted / budget→max_tokens, external backend `Send`→`WF5106`, random quota test.
- Verified: `go test -race ./...` 255 passed (durable plan/todo/ask, subagent quota/events/worktree/timeout/budget). Lints pass. AC-305-07 / AC-306-07 green; 0401 in-progress.
- Next: 0401 tool surface + task records; 0701 headless; 0901 kill/resume e2e.

## 2026-12-21 — Grok — Wire wf.live and task records into engine.default

- Where: /Users/crayonlu/Code/wdf · main · internal/wfcore, internal/wfengine, internal/wftask
- Did: added `wfcore.TurnLive` (RunStarted, GenerationStarted, AssistantDelta, AssistantCommitted, ToolStarted, ToolFinished, TurnEnded) and `TurnCtx.Live`; `engine.default` drives it per step (stream deltas, tool calls, turn end). `wftask.Observer` implements it: generation/tool task records + `wf.live` updates via deferred commits; deferred doc updates now coalesce by document key so streaming doesn't grow the pending list.
- Verified: `TestEngineWritesLiveAndTaskRecords` (2 generation tasks done, 1 tool task done, live tool slot done, run cleared), full `go test -race ./...` 246 green. Lints pass.
- Next: 0305 plan/todo, 0306 ask, 0401 subagent on document/task; then 0701 headless + 0901 kill/resume e2e.

## 2026-12-21 — Grok — Deferred commits (PR 5), wf.live and task records

- Where: /Users/crayonlu/Code/wdf · main · internal/wfdurable, internal/wftask
- Did: `CommitOptions{Persist,WithinMS}` + `Session.CommitWith`/`Flush`: doc-only deferred commits publish immediately and store on Flush/WithinMS/Close, entries/subs fall back to immediate. Added `internal/wftask`: durable `Task` records (generation/tool/compaction/subagent; phase, checkpoint, status, owner abort cascade) and `wf.live` document (run, generation partial, tool slots, compactions, failure) via deferred commits.
- Verified: `go test -race ./...` new tests for deferred visibility/flush/fallback, task lifecycle/checkpoint, abort cascade, live persistence after reopen. All lints.
- Next: wire `wf.live` + task records into `engine.default`; then 0305/0306/0401 migration and 0701 headless.

## 2026-12-21 — Grok — Incremental read path and idle unload (PR 2)

- Where: /Users/crayonlu/Code/wdf · main · internal/wfdurable
- Did: `LoadOptions`/`IncrementalStorage`, SQLite `LoadIncremental` (windowed 512-entry tail per conversation, extended to the newest reset, docs/subs/meta) and `EntriesBefore` paging; Memory equivalents. `Session` builds the index from the tail, trims on publish while keeping the newest reset, pages older entries on a cache miss, and exposes `EntriesPage`. `Manager` gained `OpenManagerWithOptions`, attach/detach/pin, `Reap` idle unload, `maxOpenSessions` eviction, and stats. `Session.Touch`/`LastUsed` feed the reaper.
- Verified: `go test -race ./...` 239 green, including reset-floor context equality, no-reset paging, idle reopen, resident-cap eviction, and memory paging. All lint scripts pass.
- Next: PR 5 deferred commits + `Flush`, then `wf.live`/task records (AC-0105-08).

## 2026-12-21 — Grok — Implement coordinator and admission/publication split

- Where: /Users/crayonlu/Code/wdf · main · internal/wfdurable
- Did: added `Coordinator` (process-wide bounded admission, non-blocking enqueue, per-store FIFO batches with ticket ordering, `Wait`/`WaitSync`, counters) and `BatchStorage.CommitBatch` for Memory/SQLite (one transaction, savepoints). Session now reserves `Seq`/ID bases under the line, runs `fn` against the reservation view (`pendingReq`), releases the line, then waits off-line; `CommitSync` keeps the line across `WaitSync` for `Recover`. Added per-conversation index + `Context` cache; `Close` waits for in-flight commits. Added WF7007/WF7012 and tests for concurrent admission, batch ordering, queue-full, pending cleanup.
- Verified: `go test -race ./...` 234 green; all lint scripts pass.
- Next: incremental load/paging/idle unload (PR 2 remainder), deferred commits (PR 5), then ownership/catalog/lifecycle.

## 2026-12-21 — Grok — Reviewed multi-session design (design skill loop)

- Where: /Users/crayonlu/Code/wdf · main · docs
- Did: ran the built-in `design` skill (writer → reviewer → revise) on durable multi-session execution. The loop converged to 0 open issues after 7 review rounds (25 → 7 → 2 → 2 → 1 → 2 → 0). Final design covers capacity/SLOs, admission/publication split, reservation view + `CommitSync`, incremental read path, ownership/`flock`, durability levels, lifecycle, observability, security, alternatives, and a 13-PR plan. Landed a 300-line decision record at `docs/014-durable-multisession.md` and the full reviewed document at `docs/design/durable-multisession-full.md`.
- Verified: `go test -race ./...` 230 green; docs/file-size/issue lints pass. Key correction: materialized tables are the source of truth; `wf_commits` is an audit index (docs/013 drift fixed).
- Next: implement PR 1 (read-path index + context cache), then PR 2–5 (incremental load, coordinator, off-line commit, deferred commits).

## 2026-12-21 — Grok — Multi-session throughput (one SQLite DB per session)

- Where: /Users/crayonlu/Code/wdf · main · working tree
- Did: added `wfdurable.Manager` (one SQLite file per session, validated ids, list/close/reopen) and switched `session.sqlite` to a session directory (`dir` + `session_id`, legacy `path`/`WF_SESSION_DB` still works). Reduced SQLite write amplification: `wf_commits` now stores compact record IDs instead of duplicating full entries, and meta rows for `next_entry`/`next_submission` update only when those IDs advance.
- Verified: `go test -race ./...` 229 green; `TestParallelSessionsHaveIndependentWriters` (8 sessions × 40 commits, reopen) passes; benchmarks on M5: one session ~44–49 µs/commit, shared parallel ~41–45 µs, 8 sessions parallel ~26–28 µs.
- Next: group commit within one session (per-key publication gates), then `wf.live`/tasks.

## 2026-12-21 — Grok — Concurrency audit and race hardening

- Where: /Users/crayonlu/Code/wdf · main · working tree
- Did: made `Session.Recover` atomic inside the commit lock (concurrent recoveries close a turn once); deep-copied `Entries`/`Document` reads; guarded one running turn per chain with `WF9005` and reset per-run interrupt/guard state; moved parallel tool batches to `golang.org/x/sync/errgroup`; split `engine.go` control code to stay under the file budget. Added `tests/wfdurable/concurrency_test.go` (concurrent commits, SQLite reopen, single-close recovery, snapshot readers, close rejection) and `tests/wfengine/concurrency_test.go` (one run per chain + concurrent steer/follow-up).
- Also: `tool.output` cleanup and `recall` now share a per-token delete guard, so a file cannot be unlinked between the "not being read" check and `os.Remove`.
- Verified: `go test -race ./...` 229 green; gofmt/vet and all lint scripts pass; CI already runs `-race`.
- Next: `wf.live` + task records, then migrate plan/todo/ask/subagent.

## 2026-12-21 — Grok — Durable core + storage-first engine (0105/0102)

- Where: /Users/crayonlu/Code/wdf · main · working tree
- Did: new `internal/wfdurable` (atomic mutation line: Entry/Document/Submission, Seq, commit-before-apply) with Memory and SQLite (WAL, one transaction per commit, `wf_commits` log + materialized tables) backends; deterministic context derivation (tool-result placement, missing-result synthesis, orphan WF4002, reset); idempotent interrupted-turn recovery; idempotent requestID submissions; `wf.agent` model/effort. Engine now accepts `TurnCtx.Log` (`wfcore.TurnLog`), recovers before deriving messages, commits assistant/tool-results/turn-end before continuing, and forwards `Effort`. Added `session.sqlite` plugin and `ConversationLog`. New `docs/013-durable-engine.md` defines the SOTA bar; rewrote 0105 as `core.durable`, added AC-0102-06.
- Verified: `go test ./...` 223 green, including `tests/wfdurable` (SQLite reopen, request==committed-context, missing-result synthesis/reset, idempotent recover, requestID dedup, engine commit order/effort) and `tests/wfsession` plugin reopen. `go vet`, docs/file-size/issue lints pass.
- Next: `wf.live` document + task records (generation/tool/compaction, ownership, sleeps), then migrate plan/todo/ask/subagent onto documents/tasks.

## 2026-12-21 — Grok — Backfill 0305/0306 replay evidence

- Where: /Users/crayonlu/Code/wdf · main · working tree
- Did: added `wfplan` op-transcript replay (`Replay`/`ReplayJSON`/`ReplayGate` + `CheckInvariant`) and `wfask` `Service.ReplayAsk` replay harness. New tests: `tests/wfplan/replay_test.go` (restore todo+plan from ops and JSON form, unapproved write guard, 20k-case property that no random transcript reaches Approved without Enter→Submit→Approve, determinism) and `tests/wfask/replay_test.go` (answered outcome replay, headless no-response replay, 4-outcome transcript property). Closed BF-0305-REPLAY and BF-0306-REPLAY; marked AC-305-06 and AC-306-06 green.
- Verified: `go test ./...` 215 green (11 new); `go vet`, docs/file-size/issue lints pass. Binary non-TTY tests remain blocked by 0701 headless `run` and stay deferred.
- Next: 0105 session store (D1.1/D4.2), then real cross-harness comparison.


- Where: /Users/crayonlu/Code/wdf · main · working tree
- Did: `internal/wfoutput` with denoise (ANSI/OSC, `\r` progress, ≥3 duplicate lines, control bytes, small-output bypass), head+tail shaping by bytes or lines, sha256 spill tokens with 0600 files and 0700 dir, background 7-day/256MB cleanup that skips active tokens, `recall` tool (offset/limit or RE2 grep, result re-shaped), and config `[plugins.options.tool.output]`. Registry now redacts before shaping and exposes `ToolShapeSetter`; `tool.output` installs the shaper and registers `recall`. Added WF3901–WF3904.
- Verified: `go test ./...` 211 green, including 19 `tests/wfoutput` tests (spill content/mode, redaction-before-spill, line and byte limits, UTF-8 proptest, recall errors, cleanup age/budget/held files, plugin registration). `go vet`, docs/file-size/issue lints pass.
- Next: 0305/0306 replay backfill, then 0105 session (D1.1/D4.2) or 0202 compaction (D3.4).


## 2026-12-21 — Grok — Split web into 0307 web_fetch + 0309 generic web_search

- Where: /Users/crayonlu/Code/wdf · main · working tree
- Did: split `issues/0307-tool-web.md` into `0307-tool-web-fetch.md` (SSRF-guarded fetch) and `0309-tool-websearch.md` (generic config-driven provider). Researched Tavily/Brave/Exa/SerpAPI/Bing/SearXNG response shapes and designed one `search.http` adapter with `results_path`/`title_path`/`url_path`/`snippet_path` mapping. Implemented `internal/wfweb`: `AddressPolicy` (netip classification, per-hop validation, dial-time IP pinning), redirect loop with cross-host notice, size/timeout/URL limits, `html-to-markdown/v2` conversion with script/style/comment stripping, `expirable` LRU+TTL cache, generic `HTTPProvider` (query/json/form modes; header/bearer/query/body auth), `web_fetch`/`web_search` tools, conditional registration. Added `wfcore.SearchHit/SearchQuery/SearchResponse/SearchProvider` and WF3808–WF3812 codes.
- Verified: `go test ./...` 189 green before new tests, `go test ./tests/wfweb` 47 green (SSRF ranges, redirects, cache TTL/LRU, truncation, six provider shapes, four auth locations, credential store, domain filter, tool registration). `go vet`, `check-docs`, `check-file-size`, `check-issues` pass.
- Next: 0308 output shaping → closes BF-0307-SHAPE; then 0305/0306 deferred replay evidence.


## 2026-12-20 — Grok — Implement 0306 tool.ask
- Where: /Users/crayonlu/Code/wdf · main
- Did: internal/wfask headless policies (no_response/deny/default_answer/timeout), interactive timeout/cancel, structured AskOutcome, QuestionAsked/Answered events, RequiresUserInteraction true + registry serialization; ask_user plugin registration; tests/wfask and registry serialization.
- Verified: go test ./tests/wfask ./tests/wftool green; AC-01..05 ✅; AC-06 replay backfilled.
- Next: 0307 web (or 0308 output).

- Where: /Users/crayonlu/Code/wdf · main
- Did: internal/wfplan explicit PlanGate Off→Planning→Awaiting→Approved/Rejected, tool-layer Guard WF3602, todo merge/replace + duplicate WF3501 + in_progress warning, plan.md validation, enter/exit/status tools; guard installed via ToolGuardSetter into tool.registry; tests/wfplan (state machine, guard, todo, plan file, registry integration).
- Verified: go test ./tests/wfplan green; AC-01/02/04/05 ✅; AC-03/06 backfilled (0701/0105).
- Next: 0306 ask.

- Where: /Users/crayonlu/Code/wdf · main
- Did: internal/wfsearch grep (output modes/context/multiline/head limit), glob doublestar, list_dir budget BFS, fuzzy filename search with degraded fallback, gitignore/.ignore walk, stable sorting; tool.search plugin registers grep/glob/list_dir/filename_search; tests/wfsearch.
- Verified: go test ./tests/wfsearch green; check lints.
- Next: 0305 todo/plan.

- Where: /Users/crayonlu/Code/wdf · main
- Did: internal/wfshell: process-group start (Setsid/Setpgid), SIGTERM→SIGKILL, WaitDelay, foreground→background promotion, hard timeout, head/tail+spill (24KB default), job table (running never evicted), run_shell/wait_job/stop_job plugin registered in tool.registry; tests/wfshell (auto-bg, timeout, spill, cwd, jobs, WaitDelay, process-group child, plugin).
- Verified: go test ./tests/wfshell green; D3.2 green; scorecard 12/44.
- Next: 0304 search.

- Where: /Users/crayonlu/Code/wdf · main
- Did: internal/wffs service + read/write/edit tools; six match tiers, CRLF-preserving replacement, edits[] all-or-nothing/overlap, canonical symlink/.. /NFC path keys + sorted locks, freshness stamps, atomic writes, tool.fs plugin registers read/write/edit into tool.registry; tests/wffs 11 tests incl. untouched-byte loop.
- Verified: go test ./tests/wffs green; D3.1 green; scorecard 11/44.
- Next: 0303 shell/jobs.

- Where: /Users/crayonlu/Code/wdf · main
- Did: 0104 three closed event domains, bounded EventBus (lag counter, stale generation gate), stable wf.event.v1 marshal, engine AgentSink mapping; 0301 Tool interface extension (parallel safety/capability/read-only), tool.registry pipeline (schema via jsonschema v6, typo suggestion, repair, safe partition, deny/panic/timeout, shaping/redaction/telemetry), engine uses ToolRegistry when injected; plugin registration + presets; issues done.
- Verified: go test -race ./... 87+? (events/tools/engine green); check lints.
- Next: 0105 session/replay, then 0302 fs tools.

- Where: /Users/crayonlu/Code/wdf · main
- Did: reshaped wfcore TurnEngine (ChainID/Steer/FollowUp/Interrupt/ExitReason); added internal/wfengine state machine with outer follow-up + inner step, unique steer injection after tool batch, interrupt cancellation + synthetic result closure, deterministic WF9001/WF9002 loop guard, parallel tools with call-order results, typed events; provider provides itself via PluginCtx; engine linked in plugins/all; tests/wfengine 5 AC.
- Verified: go test -race ./... green (engine/provider/credentials); D2 5/5 green; check lints OK.
- Next: 0104 events or 0301 tools; D5.4 still needs 50-turn fixture.

- Where: /Users/crayonlu/Code/wdf · main
- Did: found provider imported concrete wfcredentials and no CredentialStore plugin kind; added `KindCredentialStore`, `credentials.file` plugin + FileStore (0600, atomic, repair WF6301, Refresh, env fallback), provider now `wfcore.Get[CredentialStore](cx)` only; optional dep credentials.file; full-graph DI test; docs/002/map updated; BF-0505-FILE closed; 0505 AC-03/04 ✅.
- Verified: race tests/provider+credentials OK; check-issues/docs/file-size OK.
- Next: BF-D2 (0102) or BF-D5.3 (0201).

- Where: /Users/crayonlu/Code/wdf · main
- Did: ADR 0005 (pure config merge, CredentialStore Strategy, SecretHandle Value Object, provider Factory; no FSM for config); wfcore CredentialRef/CredentialStore/SecretHandle (all fmt verbs redacted); wfcredentials.EnvStore; wfprovider ProviderConfig load/dump/Configure (literal key -> WF6303, refs/env only); provider.Init loads WF_CONFIG; `wf config dump/validate`; tests for redaction, env store, config, provider Authorization.
- Verified: BF-0103-06 closed; 0103 AC-01..06 ✅, issue done; tests green; check-issues/docs/file-size OK.
- Next: BF-D2 (0102) or BF-D5.3 (0201); file credential store stays BF-0505-FILE.

- Where: /Users/crayonlu/Code/wdf · main
- Did: added `BACKFILL.md` (42 deferred entries with blocker/callback/evidence); docs/006 claim levels; docs/004/AGENTS confidence-reporting; docs/scorecard-status SOTA-D section; 0103/1002 now declare `SOTA-design` with explicit backfill IDs. No more "not SOTA because untested" for completed designs; missing evidence goes to BACKFILL.
- Verified: check-issues/check-docs/check-file-size OK; docs only.
- Next: 0002+0505 to close BF-0103-06, then 0102.

- Where: /Users/crayonlu/Code/wdf · main
- Did: docs/004 + AGENTS + CONTRIBUTING now require finish-to-bar and autonomous push (no user push prompts); added `internal/wfbench`, `cmd/wfbench`, `scripts/bench.sh`, result `benchmarks/results/2026-12-20-*.json`, tests in `tests/wfbench`; grok binary auto-detected for reference cold start.
- Verified: wf cold_start 4.5ms, TTFT overhead 0.096ms, grok 7.7ms; go test ./tests/wfbench OK; 1002 AC-2/3/6 ✅, AC-1/4/5 blocked on real same-scenario/reference + engine/subagent work.
- Next: 0103 AC-06 (config/credentials) then 0102.

- Where: /Users/crayonlu/Code/wdf · main
- Did: built `internal/wfprovider` (one Provider plugin over goai; `provider.LanguageModel`; canonical ↔ goai mapping; WF2xxx error mapping; catalog + retired WF2005; `wf models --json`); linked via `internal/plugins/all` + cmd/wf; enriched wfcore Request/Delta/Usage; tests under tests/wfprovider (fake SSE, retry/quota, unknown wire/model, wire/model match, retired, usage, live qiniu).
- Verified: go test -race ./... 66 passed/15 packages; live provider test passed against qiniu/conatus-free; go vet/gofmt/check-issues(43)/check-docs(725)/check-file-size OK.
- Next: AC-06 (config/credentials) with 0002/0505; then 0102 turn engine.

- Where: /Users/crayonlu/Code/wdf · main
- Did: rewrote `issues/0103` as `provider.goai`（一个统一 Provider，底层 goai 覆盖 13 wire family / 25+ 厂商；`provider.openai-chat` 降为旧配置别名）；同步更新 `issues/index.md`、`docs/002-architecture.md`、`docs/003-plugin-abi.md`、`docs/008-roadmap.md`、`docs/012-library-decisions.md`，以及 0001/0002/0301/0505 的交叉引用；删除旧 0103 文件。
- Verified: check-issues(43)/check-docs(725)/check-file-size OK；尚无代码实现。
- Next: 实现 `provider.goai`（统一 Provider + canonical 映射 + live qiniu 测试）。

- Where: /Users/crayonlu/Code/wdf · main
- Did: added tests/wfmessage/live_test.go (env-gated, only qiniu/conatus-free; non-stream + stream; asserts goai OnRequest == Project); generated tests/testdata/message/projection-v1.json golden; added FuzzValidateTurnNoOrphan; added canonical→goai mapping (ToGoAIMessages); documented live gate.
- Verified: live non-stream passed (finish=stop, tokens=65, text="pong"), live stream passed; all non-live tests 56 passed/12 packages; go vet/gofmt/check-issues/check-docs/check-file-size OK. Key kept only in /tmp (not in repo).
- Next: still SOTA gate 0/9 (2/43 active issues done); live evidence closes D1.1/D1.2 part for 0101.

- Where: /Users/crayonlu/Code/wdf · main
- Did: moved WF error types to shared internal/wferr (breaks wfcore<->message import cycle); wfcore.SessionStore now uses message.SessionEvent/message.Projection, removed duplicate placeholder SessionEvent/Projection; conformance mocks updated; 0001 text notes the canonical types; docs/002 map adds wfcore/message.
- Verified: go test -race ./... green; go vet/gofmt/check-issues(43)/check-docs(737)/check-file-size OK.
- Next: no more drift; SOTA gate still 0/9 dims (2/43 active issues done).

- Where: /Users/crayonlu/Code/wdf · main
- Did: expanded message.WireFormat to all 13 current families (openai-completions/responses/azure/codex, anthropic, bedrock-converse, google-generative-ai/vertex/interactions, mistral, pi-messages, ollama, cohere-v2) + AllWireFormats(); enriched canonical Content/AssistantBlock/ItemUnknown for all shapes; added goai bridge internal/wfcore/message/goai_bridge.go; ADR 0004 picks github.com/zendev-sh/goai v0.11.0 (MIT, 25+ providers) as wire adapter substrate; docs 010/012 updated; 2 new tests.
- Verified: go test -race ./... 52 passed 11 packages; go vet/gofmt/check-issues/check-docs(737)/check-file-size OK.
- Next: same.

- Where: /Users/crayonlu/Code/wdf · main
- Did: new internal/wfcore/message package: canonical Message/Item sum type, SystemPrompt frozen bytes, TurnBuilder (pairing; WF4001), ValidateTurn/IsPaired, Project (pure; never drops), Generation validation (WF4004), Codec interface + registry (canonical wire boundary), ErrorToolResult; WF4001-4004 new codes; updated 0101 for no-drop + unified Codec + code-range fix; tests/wfmessage (10 tests).
- Verified: go test -race ./... 50 passed in 11 packages; go vet/gofmt/check-issues/check-docs/check-file-size OK.
- Next: 0102 turn engine (depends 0101,0103) after 0103; alternatively 0002 config.

- Where: /Users/crayonlu/Code/wdf · main
- Did: created `status:done` label; #1 label proposed→done, state CLOSED (completed), title fix; #40 title drift fixed; roadmap marks 0001 DONE. Next: 0101 core.message (depends only 0001; blocks 5); alternates: 0002, 0901 (parallel).
- Verified: gh issue view #1 closed with status:done; checks OK.
- Next: implement issue 0101 core.message.

- Where: /Users/crayonlu/Code/wdf · main
- Did: manifest deep-copy (no shared slices), one registry snapshot per resolve, shared per-Running service registry so PluginCtx.Provide/Get cross plugin boundaries (the injection seam was broken), added 16 hardening tests (all capability gates both ways, ctx identity, shutdown order/idempotent, disable/kernel rules, preset errors, duplicate Register, manifest immutability); updated issue 0001 + docs/003 for RequiresOptional/Default.
- Verified: go test -race ./... 39 subtests, coverage 78.6% -> 85.7%; go vet/gofmt/check-issues/check-docs/check-file-size OK.
- Next: still 0101 core.message.

- Where: /Users/crayonlu/Code/wdf · main
- Did: built internal/wfcore plugin registry (Plugin/PluginMeta/PluginKind/CapabilityMask, package-init `Register`, NewResolvedGraph, GraphManifest, Instantiate rollback, capability gating WF1007), conformance suites (internal/wfcore/conformance), wfcli `wf plugins list|graph|check|diff`, wfsession graph header/replay guard WF7001; tests live in tests/{wfcore,wfcli,wfsession}; docs/009 + AGENTS: tests must be in top-level tests/ tree.
- Verified: go test -race ./... (22+ tests), go vet, gofmt, check-issues/check-docs/check-file-size all OK.
- Next: issue 0101 core.message (message model & invariants).

- Where: /Users/crayonlu/Code/wdf · main
- Did: answer the ordering question; fixed the M1 Next pointer in WORKLOG (0001 is the zero-dep root; 0004 depends on 0102+0105 and is not first).
- Verified: check-issues / check-docs / check-file-size OK.
- Next: implement issue 0001 when approved.

## 2026-12-20 — Grok — Worklog stands in for changelog; release notes split out
- Where: /Users/crayonlu/Code/wdf · main
- Did: renamed `CHANGELOG.md` → `WORKLOG.md`; rewrote docs/004/009, CONTRIBUTING, AGENTS.md, PR
  template for the worklog protocol; added `RELEASE_NOTES.md`; updated issue 1001 to say
  RELEASE_NOTES (release-only), not CHANGELOG.
- Verified: check-issues / check-docs / check-file-size OK; go vet + go test -race OK.
- Next: resume M1 — start with 0001 core.registry (zero-dep root; blocks 0002/0003/0101/0102/0104), then 0101; 0901 testkit in parallel.

## 2026-12-20 — Grok — switch Rust → Go; translate all docs to English
- Where: /Users/crayonlu/Code/wdf · main · 30c4624
- Did: go.mod + cmd/wf + internal/wf scaffold; removed Cargo; CI to setup-go; docs 009/012 Go
  libraries; ADR 0001-go; converted all 45 issue designs to Go; translated all docs/AGENTS to English
  (issues stay Chinese by user decision).
- Verified: gofmt, go vet, go test -race, check-issues (43), check-docs (736), check-file-size OK;
  CJK count in docs = 0.
- Next: same.

## 2026-12-20 — Grok — pre-development standards (AGENTS.md, reuse-first, file size, no UI)
- Where: /Users/crayonlu/Code/wdf · main · 0a8e34e
- Did: added AGENTS.md; docs 009 engineering standards, 010 spec tracking (specs/SPEC_LOCK.json),
  011 scope (core+extensions only; moved 0801/0802 → issues/deferred), 012 library decisions;
  docs/009 reuse-first; scripts/check-file-size.sh + CI; reuse notes in issues.
- Verified: lint suite OK; cargo-era checks then green.
- Next: language decision revisit.

## 2026-12-20 — Grok — slash-command audit and headless control interface (0004)
- Where: /Users/crayonlu/Code/wdf · main · 23670d2, 64e87d4, 674898f
- Did: expanded 0802 from 9 to full 60+ slash catalog; added 0004 core.control typed ops
  (`wf.control.v1`); made 0802 TUI-only; D8.6; deferred UI out of core.
- Verified: check-issues 45, check-docs OK; GitHub #45 created, #40 updated.
- Next: pre-development standards.

## 2026-12-20 — Grok — repo bootstrap: refs, docs, 45 research-grounded issues, GitHub
- Where: /Users/crayonlu/Code/wdf · main · 92c4607 (+2f7db99, 49036a0)
- Did: initial repo (docs 000–008, 3 ADRs, 44 issue specs → later 45), refs lock for pi /
  grok-build / claude-code-analysis / deepseek-harness; private GitHub repo crayonlu/wonderful,
  labels/milestones + 44 issues filed.
- Verified: check-issues / check-docs (722 citations), cargo stub built; gh issue list 44.
- Next: slash-command audit.

## 2026-12-25 — pre-release review against pi and grok-build (boards 2, 6, 10, 11, 14, 13)

Worked the gap boards in `REVIEW.md` order, one commit per board, gate green after each.

- **Board 2 (tool protocol)** — added `wfcore.ToolProgress`/`ProgressSink` with a ctx seam, `ToolProgressed` agent event, `ToolResult.FollowUps` persisted in the same durable entry via `FollowUpLogger`, `Reminders` appended to content; `run_shell` streams throttled `output_chunk` frames.
- **Board 6 (MCP)** — `annotations.readOnlyHint` now classifies tools read-only and unannotated remote tools are `ParallelUnsafe`; `Spec.Headers`/`HeaderEnv`; `internal/wfoauth` implements OAuth 2.1 (RFC 9728/8414/7591/7636 + refresh) wired through `SpecWithStore`.
- **Board 10 (code mode)** — `internal/wfcodemode` + `tool.codemode` on pure-Go goja; nested calls traverse the registry and never enter the model context; enabled in coding/headless presets.
- **Board 11 (remote env)** — `internal/wfremote` + `env.ssh`: pinned target, single-argument `sh -lc`, optional remote wrapper, process-group timeout.
- **Board 14 (telemetry)** — `internal/wftelemetry` (0003): metadata-only `wfcore.TelemetrySink`, SQLite store with fail-open drop counting, JSONL/OTLP export without the SDK, engine emits tool/llm/turn spans.
- **Board 13 (redaction, found during the confirming pass)** — the durable log stored assistant text, tool arguments, tool results and user prompts verbatim; `Session.SetRedactor` now redacts before `Append`, wired from `redact.default` in `wf run`.
- **Board 8 (subagent, found during the confirming pass)** — a panicking runner leaked a quota slot; bookkeeping moved into a defer.

New issues `0310`, `0311`; `0604` closed; `0003` advanced to in-progress. Deferred with callbacks: `BF-0003-DOCTOR`, `BF-0003-SCHEMA`, `BF-0003-RETENTION`, `BF-0604-CLI`, `BF-0106-EXOTIC`.

## 2026-12-25 — prompt assembly defaults & runtime-context dedup fixes

- Fixed `wfprompt.LoadConfig` dropping `include_memory` / `include_tool_schemas` defaults via TOML bool zero values (`*bool` override struct).
- Defaulted `include_tool_schemas` to false now that native `Request.Tools` carries tool schemas on wire; text block remains opt-in.
- Deduplicated injected `<runtime-context>` user messages in `Session.Context()` projection (log stays immutable); aligned `firstKeptSeq` via shared `flatWithSeqs` and excluded `runtime-context` from compaction head selection.
- Added unit and `wfrun` end-to-end regression tests; verified two key fixes with mutation testing.

## 2026-12-25 — MITM gateway wire verification & grok prompt comparison

- Ran `wf run` against a local Node.js logging gateway forwarding to real qiniu (`qiniu/conatus-free`); verified real HTTP request bodies for tool turns, cross-process resume, parallel tool calls, and plan mode.
- Fixed `ToGoAIMessages` splitting assistant text and tool calls into adjacent assistant messages: now merges assistant + tool calls (text/reasoning before tool-call parts), groups consecutive tool results, drops empty/pure-reasoning assistant bubbles, and defaults empty tool-call arguments to `{}`.
- Pinned the single newest `<runtime-context>` block immediately after system in `Session.Context()` so the last user message is always the real prompt; aligned `firstKeptSeq` with the same flattening helper.
- Added `neutralizeHarnessTags` in `wfprompt` (borrowing grok-build's `neutralize_reminder_tags`) to escape inline/case-variant harness tags in instruction files.
- Documented grok prompt assembly comparison in `docs/015-prompt-wire-and-grok-comparison.md`; logged `BF-0205-DATE-ROLLOVER`, `BF-0205-REMINDER-KIND`, `BF-0205-TODO-GATE`.

## 2026-12-25 — goai fork, SSE parallel-call fix, and fillable backfill items

- Forked goai into `third_party/goai` with a `go.mod` replace; CI gains a fork test step and the local lint/gofmt gates exclude upstream code.
- Fixed `BF-0103-SSE-NOINDEX` in the fork: parallel tool calls that omit or reuse `tool_calls[].index` no longer merge (key map per wire index + fresh call on new id/name); regression tests in goai and `tests/wfprovider`.
- Fixed the fork's JSON tag-name predicate to match Go 1.27 `encoding/json` (`BF` follow-up; upstream parity test was red).
- Fixed `F33`: `wfconfig.PluginOptionsFromTable` resolves both literal and nested plugin option sections; telemetry and codemode loaders use it (options no longer vanish under `wf run`).
- Filled `BF-0603-STDERR` (bounded MCP stderr tail in transport errors), `BF-0003-DOCTOR` (`wf doctor [--json]`), `BF-0505-LOCK` (advisory flock + reload-before-write for credentials).
- Split `internal/wfprovider/provider.go` (errors and tool descriptions into their own files) to stay within the file-size budget.
- Fixed `F35`: ACP per-session prompts now run in arrival order (ticket + `sync.Cond` instead of a racing mutex); CI green after the fix.
- Mutation checks (evidence in `{SCRATCH}/mutation.log`): disabling the fork's index remap, the dual-form config lookup, and the credential lock each makes its regression test fail; restoring them passes.
