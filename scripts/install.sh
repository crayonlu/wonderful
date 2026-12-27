#!/usr/bin/env bash
# install.sh — build and install wf, wf-server and wf-tui into <prefix>/bin (0843).
# Usage: ./scripts/install.sh [--prefix DIR]   (default: ${PREFIX:-$HOME/.local})
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
prefix="${PREFIX:-$HOME/.local}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --prefix)
      [[ $# -ge 2 ]] || { echo "install.sh: --prefix requires a directory" >&2; exit 2; }
      prefix="$2"
      shift 2
      ;;
    --prefix=*)
      prefix="${1#--prefix=}"
      shift
      ;;
    -h|--help)
      echo "Usage: ./scripts/install.sh [--prefix DIR] (default: \$HOME/.local)"
      exit 0
      ;;
    *)
      echo "install.sh: unknown argument $1" >&2
      exit 2
      ;;
  esac
done

[[ -n "$prefix" ]] || { echo "install.sh: empty prefix" >&2; exit 2; }
export CGO_ENABLED=0
export GOTOOLCHAIN=local

bin="$(cd "$root" && mkdir -p "$prefix/bin" && cd "$prefix/bin" && pwd)"

( cd "$root" && go build -o "$bin/wf" ./cmd/wf )
( cd "$root/server" && go build -o "$bin/wf-server" ./cmd/wf-server )
( cd "$root/tui" && go build -o "$bin/wf-tui" ./cmd/wf-tui )

for name in wf wf-server wf-tui; do
  [[ -x "$bin/$name" ]] || { echo "install.sh: $bin/$name is not executable" >&2; exit 1; }
done

version="$("$bin/wf" version)"
[[ -n "$version" ]] || { echo "install.sh: wf version self-check failed" >&2; exit 1; }

echo "installed: $bin/wf $bin/wf-server $bin/wf-tui ($version)"
echo "PATH: export PATH=\"$bin:\$PATH\""
echo "quickstart: export OPENAI_API_KEY=... && wf run --prompt \"hello\"   # or: wf init"
