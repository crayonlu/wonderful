#!/usr/bin/env bash
# Reproducible, signed release build (issue 1001 / D9.4).
#
# Produces dist/wf-<version>-<os>-<arch>, its SHA256SUMS, and an Ed25519
# signature verifiable with the accompanying .pub key. Two independent builds
# must yield identical bytes before anything is written to dist/.
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:-}"
if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "usage: scripts/release.sh <vX.Y.Z>" >&2
  exit 2
fi

export CGO_ENABLED=0
export GOFLAGS=-mod=readonly
export GOTOOLCHAIN=local
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}"
ldflags="-s -w -buildid= -X github.com/crayonlu/wonderful/internal/wf.Version=$version"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

build() {
  go build -trimpath -buildvcs=false -ldflags="$ldflags" -o "$1" ./cmd/wf
}
build "$tmp/a"
build "$tmp/b"
if [[ "$(sha256sum "$tmp/a" | awk '{print $1}')" != "$(sha256sum "$tmp/b" | awk '{print $1}')" ]]; then
  echo "release: non-reproducible build" >&2
  exit 1
fi

mkdir -p dist
bin="wf-${version}-$(go env GOOS)-$(go env GOARCH)"
cp "$tmp/a" "dist/$bin"
# D9.5: every release carries a reproducible benchmark result alongside the
# binary. Set WF_RELEASE_SKIP_BENCH=1 only for local tooling smoke tests.
if [[ "${WF_RELEASE_SKIP_BENCH:-0}" != "1" ]]; then
  before="$(ls -1 benchmarks/results/*.json 2>/dev/null | sort | tail -1 || true)"
  ./scripts/bench.sh
  after="$(ls -1 benchmarks/results/*.json | sort | tail -1)"
  if [[ "$after" != "$before" ]]; then
    cp "$after" "dist/benchmarks-${version}.json"
  fi
fi
sums="dist/${bin}.SHA256SUMS"
(cd dist && sha256sum "$bin" > "${bin}.SHA256SUMS"
 if [[ -f "benchmarks-${version}.json" ]]; then sha256sum "benchmarks-${version}.json" >> "${bin}.SHA256SUMS"; fi)

# Use WF_RELEASE_KEY / WF_RELEASE_PUB if supplied; otherwise generate a keypair
# for this local release so the artifact is always signed and verifiable.
if [[ -n "${WF_RELEASE_KEY:-}" && -n "${WF_RELEASE_PUB:-}" ]]; then
  cp "$WF_RELEASE_KEY" "$tmp/wf.key"
  cp "$WF_RELEASE_PUB" "$tmp/wf.pub"
else
  go run ./cmd/wfsign gen-key -pub "$tmp/wf.pub" -key "$tmp/wf.key"
  cp "$tmp/wf.pub" "dist/wf-${version}.pub"
fi
sig="${sums}.sig"
go run ./cmd/wfsign sign -key "$tmp/wf.key" -file "$sums" -sig "$sig"
go run ./cmd/wfsign verify -pub "$tmp/wf.pub" -file "$sums" -sig "$sig"

if ! grep -q "^## $version" RELEASE_NOTES.md; then
  echo "release: RELEASE_NOTES.md has no section for $version" >&2
  exit 1
fi
tag="$(git describe --tags --exact-match 2>/dev/null || true)"
if [[ -n "$tag" && "$tag" != "$version" ]]; then
  echo "release: git tag $tag != $version" >&2
  exit 1
fi

echo "release: $bin"
echo "release: $sums (+ $sig)"
