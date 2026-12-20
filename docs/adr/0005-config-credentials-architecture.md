# ADR 0005 — Config & credentials: pure merge + strategy store + redacted value object

Status: accepted · 2026-12-20

## Context

BF-0103-06 requires: provider keys only from env/credential layer, `wf config dump` redacts, and no
key in logs. It sits at the seam of config (0002) and credentials (0505), but only the provider slice
is needed now.

## Decision

1. **Config is a pure function, not a state machine.** Layers are loaded by adapters (env/user/
   project/managed) into immutable maps; `Merge(layers) -> Resolved{values, sources, overridden}`
   is deterministic and has no transitions. No FSM is justified: no async lifecycle, no mode
   switches, no retries. A state machine will be used later for turn/session lifecycle, not config.
2. **Credential storage is a Strategy interface** (`wfcore.CredentialStore`). `EnvStore` is the first
   implementation; the 0600 atomic file store (0505) is a second strategy. Provider code depends on
   the interface, never on the store type.
3. **Secrets are a Value Object with redaction built in.** `wfcore.SecretHandle` stores the value
   privately; `String`, `Format` (`%v/%+v/%s`) and `GoString` (`%#v`) print
   `[REDACTED:credential:<id>]`. `Reveal()` exists only for the outbound transport call.
4. **Provider models are built by a Factory** (`Configure(config, store)`), not by the provider
   Stream path. Config holds only `CredentialRef` / `api_key_env`; a literal `api_key` is rejected.
5. **Layering uses fixed precedence, not Chain of Responsibility.** All layers are known and
   ordered (`env < user < project < managed`), so an explicit merge is simpler and testable.
6. **Errors are typed** (`WF63xx` for credential policy) and never include the secret value or the
   raw source line.

## Consequences

- `wf config dump --json` can show every leaf + source and still be safe to paste into an issue.
- Swapping `EnvStore` for the file store changes one wiring line.
- No FSM code, no implicit precedence, no secret strings in errors/logs.
- A future state machine lives at the engine/session layer where transitions are real.
