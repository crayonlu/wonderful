#!/usr/bin/env bash
# Bootstrap labels, milestones, and file one GitHub issue per issues/NNNN-*.md.
# Idempotent: labels are force-updated; existing issues (matched by title) are skipped.
# Requires `gh auth status` to be green. Written for bash 3.2 (macOS default).
set -euo pipefail
cd "$(dirname "$0")/.."

REPO="${WF_REPO:-crayonlu/wonderful}"
echo "repo: $REPO"

# ---- labels ----
LABELS=(
  "type:plugin|1d76db|Implementable plugin spec"
  "type:meta|5319e7|Process / infrastructure"
  "area:kernel|0e8a16|Plugin registry, config, message model, events"
  "area:runtime|1d76db|Turn engine, provider, session, streaming"
  "area:context|fbca04|Token meter, compaction, memory, prompt, skills"
  "area:tools|d93f0b|Tool registry and built-in tools"
  "area:orchestration|bfd4f2|Subagents, workflow, schedule, continue, team"
  "area:safety|b60205|Approvals, sandbox, rewind, redaction, credentials"
  "area:extensibility|c2e0c6|Hooks, policy, MCP"
  "area:interop|006b75|Headless contract, ACP, SDK"
  "area:ux|f9d0c4|TUI, slash commands"
  "area:quality|ededed|Testkit, docs lint, benchmarks"
  "area:release|000000|Release engineering"
  "priority:P0|b60205|Blocks the spine / must ship first"
  "priority:P1|d93f0b|Important"
  "priority:P2|fbca04|Later / secondary"
  "status:proposed|ededed|Spec written, not started"
)
for l in "${LABELS[@]}"; do
  IFS='|' read -r name color desc <<< "$l"
  gh label create "$name" --repo "$REPO" --color "$color" --description "$desc" --force >/dev/null
done
echo "labels ok"

# ---- milestones ----
ms_title() {
  case "$1" in
    M1) echo "M1 Minimal headless agent" ;;
    M2) echo "M2 Context & memory" ;;
    M3) echo "M3 Tools" ;;
    M4) echo "M4 Multi-agent & orchestration" ;;
    M5) echo "M5 Safety, recovery & interop" ;;
    M6) echo "M6 Quality, UX & SOTA proof" ;;
  esac
}
existing_ms=$(gh api "repos/$REPO/milestones?state=all&per_page=100" --jq '.[].title' 2>/dev/null || true)
for k in M1 M2 M3 M4 M5 M6; do
  title="$(ms_title "$k")"
  if ! printf '%s\n' "$existing_ms" | grep -qxF "$title"; then
    gh api "repos/$REPO/milestones" -f title="$title" >/dev/null 2>&1 || true
  fi
done
echo "milestones ok"

area_for() {
  case "${1:0:2}" in
    00) echo area:kernel;; 01) echo area:runtime;; 02) echo area:context;;
    03) echo area:tools;; 04) echo area:orchestration;; 05) echo area:safety;;
    06) echo area:extensibility;; 07) echo area:interop;; 08) echo area:ux;;
    09) echo area:quality;; 10) echo area:release;; *) echo area:kernel;;
  esac
}
type_for() {
  case "$1" in 0901|0902|1001|1002) echo type:meta;; *) echo type:plugin;; esac
}

existing_titles=$(gh issue list --repo "$REPO" --state all --limit 500 --json title --jq '.[].title' 2>/dev/null || true)

created=0; skipped=0
shopt -s nullglob
for f in issues/[0-9][0-9][0-9][0-9]-*.md; do
  num=$(basename "$f" | cut -d- -f1)
  title=$(head -1 "$f" | sed -E 's/^# //')
  if [ -z "$title" ]; then echo "skip (no title): $f"; continue; fi
  if printf '%s\n' "$existing_titles" | grep -qxF "$title"; then
    echo "skip (exists): #$num $title"; skipped=$((skipped+1)); continue
  fi
  msraw=$(grep -m1 '^| 里程碑 |' "$f" | sed -E 's/.*\| *(M[0-9]).*/\1/' || true)
  ms_label=""
  [ -n "$msraw" ] && ms_label="$(ms_title "$msraw")"
  prio=$(grep -m1 '^| 优先级 |' "$f" | sed -E 's/.*\| *(P[0-9]).*/\1/' || true)
  labels="$(type_for "$num"),$(area_for "$num"),status:proposed"
  [ -n "$prio" ] && labels="$labels,priority:$prio"

  if [ -n "$ms_label" ]; then
    gh issue create --repo "$REPO" --title "$title" --body-file "$f" --label "$labels" --milestone "$ms_label" >/dev/null && echo "created #$num"
  else
    gh issue create --repo "$REPO" --title "$title" --body-file "$f" --label "$labels" >/dev/null && echo "created #$num"
  fi
  created=$((created+1))
done
echo "done: created=$created skipped=$skipped"
