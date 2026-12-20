#!/usr/bin/env bash
# Build wf and run the reproducible benchmark harness.
# Output: benchmarks/results/<YYYY-MM-DD>-<sha>.json
set -euo pipefail
cd "$(dirname "$0")/.."
sha=$(git rev-parse --short HEAD)
date=$(date +%F)
mkdir -p benchmarks/results
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 go build -trimpath -o "$tmp/wf" ./cmd/wf
go run ./cmd/wfbench --binary "$tmp/wf" --out "benchmarks/results/${date}-${sha}.json"
echo "wrote benchmarks/results/${date}-${sha}.json"
