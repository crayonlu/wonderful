#!/usr/bin/env bash
# Enforce the file-size budget in docs/009-engineering-standards.md.
#   *.rs <= 600 lines (soft 400); lib.rs/main.rs <= 200; docs/*.md <= 300; issues/*.md <= 300.
# Generated files listed in scripts/file-size-allowlist.txt are exempt.
set -euo pipefail
cd "$(dirname "$0")/.."

allow=scripts/file-size-allowlist.txt
fail=0

limit_for() {
  case "$1" in
    *.rs) echo 600 ;;
    docs/*.md) echo 300 ;;
    issues/*.md) echo 400 ;;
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
done < <(find . -type f \( -name '*.rs' -o -name '*.md' \) -not -path './target/*' -not -path './refs/*' -not -path './.git/*')

# lib.rs / main.rs stricter cap
while IFS= read -r f; do
  [ -f "$f" ] || continue
  n=$(wc -l < "$f" | tr -d ' ')
  if [ "$n" -gt 200 ]; then echo "TOO LARGE: $f ($n > 200)"; fail=1; fi
done < <(find . -type f \( -name 'lib.rs' -o -name 'main.rs' \) -not -path './target/*' -not -path './refs/*')

if [ $fail -ne 0 ]; then echo "check-file-size: FAIL"; exit 1; fi
echo "check-file-size: OK"
