#!/usr/bin/env bash
# verify-m7.sh — one-shot M7 (C/S server + TUI) delivery gate (issue 0833).
#
# Modes:
#   (default)               run the full gate: builds, lints, S1–S4 e2e scripts
#   --isolation-check       prove the gate uses an isolated HOME/socket/sessions
#   --boundary-check-only   run only the module-boundary check (used by tests
#                           with WF_M7_TUI_GOMOD pointing at a broken fixture)
set -euo pipefail
cd "$(dirname "$0")/.."

mode="${1:-}"
root="$(pwd)"
# Reuse the existing Go caches: an isolated HOME must not make Go download
# read-only module copies into the scratch dir (they break cleanup).
gomodcache="$(go env GOMODCACHE)"
gocache="$(go env GOCACHE)"
export GOMODCACHE gocache
iso="$(mktemp -d)"
cleanup() { chmod -R u+w "$iso" 2>/dev/null || true; rm -rf "$iso" 2>/dev/null || true; }
trap cleanup EXIT
export HOME="$iso/home"
export WF_SERVER_SOCKET="$iso/server.sock"
export WF_SESSION_DIR="$iso/sessions"
mkdir -p "$HOME" "$WF_SESSION_DIR"

checks=0
pass() { checks=$((checks + 1)); echo "ok: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

boundary() {
  local gomod="$1"
  [[ -f "$gomod" ]] || fail "missing $gomod"
  if grep -qE '^[[:space:]]*(require|replace)[[:space:]].*github\.com/crayonlu/wonderful([[:space:]]|$)' "$gomod"; then
    fail "tui/go.mod depends on the root/server module: $(grep -nE '^[[:space:]]*(require|replace)' "$gomod" | tr '\n' ' ')"
  fi
}

case "$mode" in
  --isolation-check)
    [[ "$HOME" == "$iso/home" ]] || fail "HOME was not isolated"
    [[ "$WF_SESSION_DIR" == "$iso/sessions" ]] || fail "session dir was not isolated"
    echo "M7-ISOLATION: PASS $iso"
    exit 0
    ;;
  --boundary-check-only)
    boundary "${WF_M7_TUI_GOMOD:-tui/go.mod}"
    echo "M7-GATE: PASS (1 checks)"
    exit 0
    ;;
esac

# 1) Builds and vet for both modules.
( cd server && go build ./... && go vet ./... ) && pass "server build+vet"
( cd tui && go build ./... && go vet ./... ) && pass "tui build+vet"

# 2) Repository lints.
bash scripts/check-issues.sh >/dev/null && pass "check-issues"
bash scripts/check-docs.sh --allow-missing-refs >/dev/null && pass "check-docs"
bash scripts/check-file-size.sh >/dev/null && pass "check-file-size"
python3 scripts/check-ac-tests.py >/dev/null && pass "check-ac-tests"

# 3) Module boundary + headless purity (S3).
boundary tui/go.mod
( cd server && go test ./tests/boundary/ -count=1 >/dev/null ) && pass "S3 module boundary"
( cd tui && go test ./tests/acceptance/ -run 'TestHeadlessStillZeroUIAndCoreGreen' -count=1 >/dev/null ) && pass "S3 headless zero-UI + core green"

# 4) S1/S2 acceptance scripts plus the real TUI app and PTY smoke tests.
( cd tui && go test ./tests/acceptance/ -run 'TestE2EScriptsS1ToS3' -count=1 >/dev/null ) && pass "S1/S2 acceptance"
( cd tui && go test ./tests/app/ ./tests/toolkit/ -count=1 >/dev/null ) && pass "TUI app + PTY"

# 5) Reproducible + signed artifacts (S4).
( cd tui && go test ./tests/acceptance/ -run 'TestM7ArtifactsReproducibleAndSigned' -count=1 >/dev/null ) && pass "S4 reproducible+signed"

echo "M7-GATE: PASS ($checks checks)"
