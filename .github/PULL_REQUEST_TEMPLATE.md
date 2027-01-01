## What & why

<!-- Short summary of the problem and change. For L2 changes include Problem / Plan / Verification. -->

## Verification

- [ ] `gofmt -l` clean (excluding `third_party/`)
- [ ] `go vet ./...` and `go test -race ./...` pass in every touched module
- [ ] Real runtime/visual check (TUI rendering/interaction or live model run when applicable)
- [ ] ADR added in `docs/adr/` if changing `wf-core` public interfaces, `wf.server.v1`, or adding a third-party dependency
