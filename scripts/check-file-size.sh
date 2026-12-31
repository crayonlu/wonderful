#!/usr/bin/env bash
# Enforce the file-size budget in docs/009-engineering-standards.md.
#   *.go <= 1000 lines (soft 600); main.go/doc.go <= 300; docs/*.md <= 500; issues/*.md <= 600.
# Generated files listed in scripts/file-size-allowlist.txt are exempt.
set -euo pipefail
cd "$(dirname "$0")/.."

allow=scripts/file-size-allowlist.txt
fail=0

limit_for() {
  case "$1" in
    *.go) echo 1000 ;;
    docs/*.md) echo 500 ;;
    issues/*.md) echo 600 ;;
    *) echo 0 ;;
  esac
}

while IFS= read -r f; do
  [ -f "$f" ] || continue
  lim=$(limit_for "${f#./}")
  [ "$lim" -eq 0 ] && continue
  if [ -f "$allow" ] && grep -qxF "${f#./}" "$allow"; then continue; fi
  n=$(wc -l < "$f" | tr -d ' ')
  if [ "$n" -gt "$lim" ]; then
    echo "TOO LARGE: $f ($n > $lim)"; fail=1
  fi
# third_party/ is upstream source we maintain for bug fixes, not our code: the
# size budget applies to files this repository authors.
done < <(find . -type f \( -name '*.go' -o -name '*.md' \) -not -path './target/*' -not -path './refs/*' -not -path './.git/*' -not -path './third_party/*')

# main.go / doc.go stricter cap
while IFS= read -r f; do
  [ -f "$f" ] || continue
  n=$(wc -l < "$f" | tr -d ' ')
  if [ "$n" -gt 300 ]; then echo "TOO LARGE: $f ($n > 300)"; fail=1; fi
done < <(find . -type f \( -name 'main.go' -o -name 'doc.go' \) -not -path './target/*' -not -path './refs/*')

if [ $fail -ne 0 ]; then echo "check-file-size: FAIL"; exit 1; fi
echo "check-file-size: OK"
