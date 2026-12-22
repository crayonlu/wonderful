#!/usr/bin/env bash
# Lint the issue specs: every issues/NNNN-*.md must contain the required sections
# and a non-empty acceptance-criteria table. Mirrors docs/004.
set -euo pipefail
cd "$(dirname "$0")/.."

fail=0
shopt -s nullglob
files=(issues/[0-9][0-9][0-9][0-9]-*.md)
if [ ${#files[@]} -eq 0 ]; then
  echo "check-issues: no issue files found"; exit 1
fi

required=(
  "## 1. 背景与目标"
  "## 2. 参考实现剖析"
  "## 3. wonderful 的 SOTA 设计"
  "## 4. 接口与契约"
  "## 5. 验证方法"
  "## 6. 测试方案"
  "## 7. 验收标准"
  "## 8. 为什么这是 SOTA"
  "## 9. 溯源"
  "## 10. 风险与回滚"
  "| AC |"
)

for f in "${files[@]}"; do
  for r in "${required[@]}"; do
    if ! grep -qF -- "$r" "$f"; then
      echo "MISSING [$r] in $f"; fail=1
    fi
  done
  # at least one AC row beyond the header
  rows=$(grep -cE '^\| AC-' "$f" || true)
  if [ "${rows:-0}" -lt 1 ]; then
    echo "NO AC ROWS in $f"; fail=1
  fi
  # at least one citation or explicit unverified marker
  if ! grep -qE 'refs/[a-z0-9-]+/|https?://|\[unverified\]' "$f"; then
    echo "NO SOURCE CITATION in $f"; fail=1
  fi
done

if [ $fail -ne 0 ]; then echo "check-issues: FAIL"; exit 1; fi
python3 scripts/check-ac-tests.py
echo "check-issues: OK (${#files[@]} issues)"
