# ADR-0011: Session image pipeline, on-demand image RPC, and TUI image/hover rendering

Status: accepted
Date: 2027-01-02

## Context

1. `session/prompt` currently decodes only text blocks into `drv.SubmitPrompt(text)`. An ACP
   `{type: "image"}` block triggers a metadata-only placeholder notification (`publishPromptImage`,
   `0207 AC-207-06`), but its bytes/path are never passed to the model runtime — the user sees an
   `[image: ...]` line even though the model never received the image.
2. `0207 AC-207-06` forbids placing raw base64 image bytes inside broadcast `session/update`
   notifications. That contract is preserved.
3. Users expect TUI media parity: paste an image from clipboard (`Alt+V`), attach image files
   (`@path.png` or `/attach`), render preview thumbnails in the terminal, and preview on hover
   or click without flooding the event stream.
4. Bubble Tea v2.4.1 (already the TUI framework) natively provides `View.Images` with automatic
   Kitty graphics / iTerm2 / Sixel selection and half-block fallback, plus `tea.MouseModeAllMotion`
   and `tea.MouseMotionMsg`. Reusing it avoids hand-writing any terminal graphics protocol.

## Decision

### 1. Ingest `session/prompt` image blocks into the runtime (`wf.server.v1` behavior fix, no frame change)

- `handlePrompt` in `server/app/rpc_session.go` (`collectPromptImagePaths` in `prompt_attach.go`)
  collects image attachments for each `type: "image"` block:
  - First check `_meta["com.wonderful/localPath"]` (absolute local path from the sending TUI).
  - Otherwise accept non-empty `data` (base64): decode with a 16 MiB cap into a server temp file
    (removed after the turn), never logging or rebroadcasting it.
  - Otherwise accept a local path in `uri` (`file://` or plain path, resolved against session `cwd`),
    rejecting missing/non-regular files via the existing `wfattach.Ingest` checks (16 MiB input cap,
    64 MP decode cap, format allowlist, downscale + re-encode budget).
- A new concrete method `SubmitPromptWithAttachments(ctx, prompt, attachments []string, sink)` on
  `*runtime` in `internal/wfrun` reuses `r.req` defaults and calls `runLocked` so `userMessage` runs
  `attach.image.Ingest` and persists `ImageRef` on the user turn. `TurnDriver` interface is unchanged;
  `handlePrompt` discovers this via optional interface assertion (mock drivers fall back to text).
- Outgoing `session/update` image notifications stay metadata-only and unchanged (`uri`, `_meta`
  sha256 prefix/width/height, zero base64).

### 2. Additive read-only RPC `_com.wonderful/session/image`

- Request: `{ "sessionId": string, "sha256"?: string, "path"?: string }`.
- Lookup is **strictly scoped to attachments already persisted on that session** (`ImageUser.Attachments`
  via `controlSessionOf(drv).Entries(...)`, resuming a disk session if needed). Matches `Sha256` prefix
  (8+ hex chars or full digest) or `filepath.Base(OriginalPath) == filepath.Base(path)` fallback. It
  **never** reads arbitrary filesystem paths supplied by the client, avoiding path traversal and
  cross-session leakage.
- Response: `{ "data": base64 string, "mimeType": string, "width": number, "height": number }`
  (bytes are the already compressed/downscaled `ImageRef.Bytes`, max 8 MiB). Errors use `WF8110`
  (invalid params) and `WF8111` (image not found on session).

### 3. TUI media rendering, clipboard, and hover

- Reuse Bubble Tea's native `tea.Image` in `View.Images` (Kitty / iTerm2 / Sixel with automatic
  half-block fallback) to draw image previews in:
  - a **click-to-open pinned preview modal** (click an `[image: ...]` badge, attachment chip, or hover
    card) with `Enter`/`o` open in system viewer, `y` copy PNG to system clipboard, `p` copy local
    path, `Esc` or clicking `[✗]` close;
  - a **hover preview card** floating above the transcript/composer chip bar (click to pin).
- Hover uses `tea.MouseModeAllMotion` only when explicitly enabled (`ui.hover_preview = true`, default
  `false` to preserve `CellMotion` default and avoid motion traffic over slow links), configurable in
  `/settings` (`Media hover preview`) and via `WF_HOVER_PREVIEW`. Hover preview uses a 120 ms settle
  timer (instant for cached images), hides immediately on mouse leave or key press, and never draws
  over decision modals.
- Image fetching/decoding runs off the UI thread (`tea.Cmd`), caches bounded (`imgCache` ≤ 16
  decoded images), decodes with pixel/file-size guards (≤32 MiB file, ≤64 MP), and never stores base64
  in UI state.
- Media input in TUI:
  - `Alt+V` (session or Dashboard composer) pastes image from system clipboard via `pngpaste` or
    built-in `osascript` AppKit PNG/TIFF conversion on macOS, or `wl-paste`/`xclip` on Linux, saving to
    a per-TUI temp dir cleaned on exit; falls back to text clipboard insert if clipboard has no image.
  - Bracketed paste of local image file path(s) attaches them as image chips instead of raw path text.
  - `/attach <path>` (alias `/img`) or `@image.png` tokens in prompt text attach local image files.
  - Attached images render as a removable chip row above the session composer (hover chip previews;
    `Backspace` on empty draft or clicking `×` removes a chip; Dashboard shows an attached-image
    caption and carries chips into the new session's first prompt).
  - Sending sends ACP `image` blocks (`uri` basename, `mimeType`, `name`, `_meta["com.wonderful/localPath"]`
    absolute path) alongside the text block, keeping broadcast placeholders short and metadata-only.
- Markdown standalone images (`![alt](path)`) in assistant text remain rendered as styled image badges
  by existing markdown renderer and are hoverable/clickable via `ParseImageRefs`.

## Consequences

- Model turns now genuinely receive attached images (fixing silent drop); persisted `ImageRef`s survive
  restart and preview on replay via the session-scoped RPC.
- `0207 AC-207-06` broadcast metadata-only guarantee is unchanged.
- No new third-party Go modules (`golang.org/x/image` already in dependency graph; Bubble Tea built-in).
- Default `CellMotion` mouse mode unchanged unless `ui.hover_preview` enabled.
