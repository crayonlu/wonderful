# specs/ — external specification lock

`SPEC_LOCK.json` records the authoritative external specs (OpenAI, Anthropic, MCP, ACP, JSON-RPC,
JSON Schema, SSE, AGENTS.md) and the date they were last checked. Rules are in
`docs/010-spec-tracking.md`.

- Nothing in here is vendored text; it is a lock of URL + retrieval date (+ sha256 once captured).
- Before a milestone exits, re-fetch, update `retrieved_at`, and note the change in
  `docs/007-references.md`.
- Any protocol claim in an issue cites `spec:<name>@<date>` or the official URL + date.
