#!/usr/bin/env bash
# Materialize the pinned reference sources under refs/ (gitignored).
# Idempotent: skips checkouts that already exist at the pinned SHA.
set -euo pipefail

cd "$(dirname "$0")"
LOCK="LOCK.json"

get() { # name -> url,sha
  local name="$1"
  local url sha
  url=$(python3 -c "import json;print(json.load(open('$LOCK'))['refs']['$name']['url'])")
  sha=$(python3 -c "import json;print(json.load(open('$LOCK'))['refs']['$name']['sha'])")
  if [ -d "$name/.git" ]; then
    local cur
    cur=$(git -C "$name" rev-parse HEAD 2>/dev/null || echo none)
    if [ "$cur" = "$sha" ]; then
      echo "[ok]   $name @ $sha"
      return
    fi
    echo "[sync] $name ($cur -> $sha)"
    git -C "$name" fetch --depth 1 origin "$sha" && git -C "$name" checkout -q "$sha"
    return
  fi
  echo "[clone] $name @ $sha"
  git clone --filter=blob:none --no-checkout "$url" "$name"
  git -C "$name" fetch --depth 1 origin "$sha"
  git -C "$name" checkout -q "$sha"
}

for name in pi grok-build claude-code-analysis deepseek-harness; do
  get "$name"
done
echo "done."
