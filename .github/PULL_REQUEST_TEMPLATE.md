## What & why

<!-- One paragraph. Link the spec issue. -->

Closes #NNNN

## Spec deltas

<!-- Behavior changes vs. the issue's design section, if any. Contract changes MUST update the issue file in this PR. -->

## Acceptance criteria status

<!-- Copy the AC table from the issue, update status. -->

| AC | verification | status |
|---|---|---|
| AC-… | `test::name` | ⬜/✅ |

## Test evidence

```
$ cargo test …   # paste the relevant lines
```

## Risk & rollback

<!-- What could break; how to disable the plugin / revert. -->

## Checklist

- [ ] Changelog `[Unreleased]` entry added
- [ ] Issue file updated (AC status / design deltas)
- [ ] Plugin registered via inventory and toggle-gated; no privileged-core shortcut
- [ ] `cargo fmt --check && cargo clippy -D warnings && cargo test` pass
- [ ] `scripts/check-issues.sh && scripts/check-docs.sh` pass
