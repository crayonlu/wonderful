#!/usr/bin/env bash
# bench-server-tui.sh — produce the M7 C/S + TUI benchmark evidence JSON
# (issue 0832). Usage: scripts/bench-server-tui.sh [output.json]
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${1:-$root/benchmarks/results/$(date +%Y-%m-%d)-cs-server-tui.json}"
mkdir -p "$(dirname "$out")"
sha="$(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo unknown)"

tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT

(
  cd "$root/server"
  go test ./tests/bench/ -run '^$' \
    -bench 'BenchmarkHandshakeAndInitialize|BenchmarkRosterBroadcast100Sessions' \
    -benchtime=10x -count=1
) >"$tmp" 2>&1
(
  cd "$root/tui"
  go test ./tests/bench/ -run '^$' -bench BenchmarkRenderDetail10kEntries -benchtime=5x -count=1
) >>"$tmp" 2>&1

python3 - "$tmp" "$out" "$sha" <<'PY'
import datetime, json, platform, re, subprocess, sys

log = open(sys.argv[1], encoding="utf-8").read()
names = {
    "BenchmarkHandshakeAndInitialize": "handshake_ns_op",
    "BenchmarkRosterBroadcast100Sessions": "roster_broadcast_ns_op",
    "BenchmarkRenderDetail10kEntries": "render_10k_ns_op",
}
metrics = {}
for line in log.splitlines():
    m = re.match(r"^(Benchmark\S+?)(?:-\d+)?\s+\d+\s+([\d.]+)\s+ns/op", line)
    if not m:
        continue
    key = names.get(m.group(1))
    if key:
        metrics[key] = float(m.group(2))
try:
    gover = subprocess.run(["go", "version"], capture_output=True, text=True).stdout.strip().split()[-1]
except Exception:
    gover = "unknown"
doc = {
    "date": datetime.date.today().isoformat(),
    "git_sha": sys.argv[3],
    "host": {
        "os": platform.platform(),
        "cpu": platform.processor() or "unknown",
        "mem_gb": 0,
        "go_version": gover,
    },
    "suite": "cs-server-tui-bench",
    "metrics": metrics,
}
json.dump(doc, open(sys.argv[2], "w"), indent=2)
print("wrote", sys.argv[2])
PY
