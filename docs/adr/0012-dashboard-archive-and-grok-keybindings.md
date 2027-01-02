# ADR-0012: Dashboard session archive RPC and Grok Build-aligned keybindings

Status: accepted
Date: 2027-01-03

## Context

Grok Build's `Agent Dashboard` separates **archiving** from **deleting**:

- On a Dashboard row, `Ctrl+X` (twice within 2s on an idle row, or clicking `[✗]` twice) **archives**
  the session: it leaves the dashboard list, but its history is preserved and `/resume` can bring
  it back (`~/.grok/docs/user-guide/23-dashboard.md`, section "Completing or closing a session").
- `Ctrl+X` on a working row cancels the running turn (never deletes).
- Permanent deletion lives in `/delete` (inside the session) or `d` then `y` inside the `/resume`
  picker (`~/.grok/docs/user-guide/17-sessions.md`).
- Dashboard search is `Ctrl+/` (tolerating `Ctrl+_` / `Ctrl+7` on terminals without Kitty keyboard
  protocol), rename is `Ctrl+R`, pin is `Ctrl+T`, grouping is `Ctrl+G`, and `Tab` toggles focus
  between the list and the dispatch input.

Until now `wf` TUI's Dashboard invented its own bindings (`/` for roster search, `Delete` twice for
hard-delete, `Tab` for peek, `Ctrl+X` disabled on idle rows, `Ctrl+R` opening the resume picker), and
`wf-server` had no non-destructive archive mechanism (`session/delete` removes the `.db` files).

## Decision

### 1. Non-destructive archive via existing workspace store + one additive RPC

- `server/store` `members` table gains `archived INTEGER NOT NULL DEFAULT 0` (idempotent migration on
  `Open`; `SchemaVer` stays 1 because the change is a pure additive column with default). `Member`
  gains `Archived bool`, and `(*Store).SetArchived(id, archived)` upserts a member row so non-pinned
  on-disk sessions can be archived too.
- New read-safe RPC `_com.wonderful/workspace/archive` with params `{ "sessionId": string, "archived": bool }`
  routed through `handleWorkspaceOp` alongside `_com.wonderful/workspace/pin`. It persists the flag in
  `dashboard/workspace.db` (0600) and calls `recomputeRoster()`; it never touches the session `.db`
  history files and is idempotent.
- `RosterEntry` gains `archived` (omitted/false when not archived). Archived sessions **stay** in the
  server roster snapshot and `session/list`, so `session/list` consumers (`/resume`) still find them.
  The TUI dashboard view skips rows with `Archived == true`, and renders a small `· archived` hint in
  the `/resume` picker for archived rows.
- Reopening or prompting an archived session (`session/load`, `session/resume`, `session/prompt`)
  automatically clears its archived flag (`SetArchived(id, false)`) and recomputes the roster, so a
  resumed session returns to the Dashboard automatically — matching Grok's `/resume brings it back`.

### 2. Keybindings follow Grok Build's official tables

- Dashboard: `Ctrl+/` (also `ctrl+_`/`ctrl+7` wire forms) toggles live search, `Ctrl+R` renames the
  selected row, `Ctrl+T` pins, `Ctrl+G` toggles grouping, `Ctrl+X` cancels a working turn or arms
  double-press archive on an idle row, `Tab` toggles list/dispatch focus, `Ctrl+\` toggles back to the
  session view, `Ctrl+N` double-press within 1s creates a new session, `/` types literal `/` into the
  dispatch prompt (opening slash completion), and `Esc` steps back without clearing a typed draft.
  Hovering/clicking the right-side `[✗]` target on a row performs the same two-step archive.
- `/resume` picker: opens list-focused (like Grok Build's `Resume session` modal) with `/` to search,
  `Enter` to resume, and `d` then `y` to permanently delete. `Ctrl+R` inside a session still opens
  this resume picker (Grok's `Agent-Level` binding).
- Global/session: `Ctrl+O` copies the latest reply (`/copy`), `Ctrl+M` toggles multiline in the focused
  prompt and opens the model picker from scrollback, `Ctrl+V` (macOS/Linux) pastes clipboard image or
  text (same as Grok's image paste table), `Ctrl+Q` double-press within 1s quits, and `←` on an empty
  focused session prompt opens the Dashboard.

## Consequences

- Archived sessions are hidden from Dashboard without data loss and recoverable via `/resume`.
- No new third-party dependencies. `StoreContract` interface shape is unchanged (`SetArchived` is a
  concrete method on `*store.Store`, and `s.opts.Store` is typed `*store.Store`).
- Dashboard-specific `n` quick-new is kept as an additional non-conflicting convenience alongside
  Grok's `Ctrl+N`.
