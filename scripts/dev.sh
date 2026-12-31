#!/usr/bin/env bash
# dev.sh — fast local rebuild & install for rapid TUI / server / CLI iteration.
# Usage:
#   ./scripts/dev.sh              # rebuild & install all (wf, wf-server, wf-tui)
#   ./scripts/dev.sh --tui        # rebuild & install wf-tui only
#   ./scripts/dev.sh --server     # rebuild & install wf-server only (and stop stale daemon)
#   ./scripts/dev.sh --cli        # rebuild & install wf only
#   ./scripts/dev.sh --restart    # stop any running wf-server so wf-tui spawns fresh binary
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
bin="${PREFIX:-$HOME/.local}/bin"
mkdir -p "$bin"

export CGO_ENABLED=0
export GOTOOLCHAIN=local

want_cli=0
want_server=0
want_tui=0
restart_server=0

if [[ $# -eq 0 ]]; then
  want_cli=1; want_server=1; want_tui=1; restart_server=1
else
  for arg in "$@"; do
    case "$arg" in
      --cli) want_cli=1 ;;
      --server) want_server=1; restart_server=1 ;;
      --tui) want_tui=1 ;;
      --restart) restart_server=1 ;;
      -h|--help)
        sed -n '2,8p' "$0"
        exit 0
        ;;
      *)
        echo "dev.sh: unknown arg $arg" >&2
        exit 2
        ;;
    esac
  done
fi

built=()
if [[ $want_cli -eq 1 ]]; then
  ( cd "$root" && go build -o "$bin/wf" ./cmd/wf )
  built+=("wf")
fi
if [[ $want_server -eq 1 ]]; then
  ( cd "$root/server" && go build -o "$bin/wf-server" ./cmd/wf-server )
  built+=("wf-server")
fi
if [[ $want_tui -eq 1 ]]; then
  ( cd "$root/tui" && go build -o "$bin/wf-tui" ./cmd/wf-tui )
  built+=("wf-tui")
fi

if [[ $restart_server -eq 1 ]]; then
  pkill -x wf-server 2>/dev/null || true
fi

echo "dev.sh: installed ${built[*]} -> $bin"
