#!/usr/bin/env bash
# release-server-tui.sh — reproducible, signed C/S server + TUI artifacts
# (issue 0833 AC-1). Usage: scripts/release-server-tui.sh [vX.Y.Z]
set -euo pipefail
cd "$(dirname "$0")/.."

version="${1:-v0.0.0-m7}"
if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+ ]]; then
  echo "usage: scripts/release-server-tui.sh [vX.Y.Z]" >&2
  exit 2
fi

export CGO_ENABLED=0
export GOFLAGS=-mod=readonly
export GOTOOLCHAIN=local
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}"

dist="${WF_RELEASE_DIST:-dist}"
mkdir -p "$dist"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

sha() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

build() { # module-dir package output
  ( cd "$1" && go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$3" "$2" )
}

for name in wf-server wf-tui; do
  case "$name" in
    wf-server) dir=server; pkg=./cmd/wf-server ;;
    wf-tui) dir=tui; pkg=./cmd/wf-tui ;;
  esac
  build "$dir" "$pkg" "$tmp/$name.a"
  build "$dir" "$pkg" "$tmp/$name.b"
  a="$(sha "$tmp/$name.a")"
  b="$(sha "$tmp/$name.b")"
  if [[ "$a" != "$b" ]]; then
    echo "release-server-tui: non-reproducible build for $name ($a vs $b)" >&2
    exit 1
  fi
  cp "$tmp/$name.a" "$dist/$name"
  echo "release-server-tui: $name sha256=$a"
done

sums="$dist/cs-tui-SHA256SUMS"
( cd "$dist" && if command -v sha256sum >/dev/null 2>&1; then sha256sum wf-server wf-tui > "$(basename "$sums")"; else shasum -a 256 wf-server wf-tui > "$(basename "$sums")"; fi )

key="$tmp/wf.key"
pub="$tmp/wf.pub"
if [[ -n "${WF_RELEASE_KEY:-}" && -n "${WF_RELEASE_PUB:-}" ]]; then
  cp "$WF_RELEASE_KEY" "$key"
  cp "$WF_RELEASE_PUB" "$pub"
else
  go run ./cmd/wfsign gen-key -pub "$pub" -key "$key"
  cp "$pub" "$dist/cs-tui.pub"
fi
go run ./cmd/wfsign sign -key "$key" -file "$sums" -sig "$sums.sig"
go run ./cmd/wfsign verify -pub "$pub" -file "$sums" -sig "$sums.sig"

echo "release-server-tui: $dist/wf-server $dist/wf-tui (+ $sums, signed)"
