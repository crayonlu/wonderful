#!/usr/bin/env bash
# Lint the issue specs: every issues/NNNN-*.md must contain the required sections,
# valid title/metadata, and a non-empty AC table. Mirrors docs/004.
# Optional WF_LINT_ROOT (or first positional path) selects another repo root.
set -euo pipefail
script_dir="$(cd "$(dirname "$0")" && pwd)"
python3 - "$script_dir" "$@" <<'PY'
import glob, os, re, subprocess, sys

script_dir = sys.argv[1]
args = sys.argv[2:]
flags = {a for a in args if a.startswith("--")}
pos = [a for a in args if not a.startswith("--")]
unknown = flags - {"--strict"}
if unknown:
    print("check-issues: unknown option(s):", ", ".join(sorted(unknown)))
    sys.exit(1)
root = os.path.abspath(pos[0] if pos else os.environ.get("WF_LINT_ROOT", os.path.dirname(script_dir)))
custom_root = bool(pos or os.environ.get("WF_LINT_ROOT"))

files = sorted(glob.glob(os.path.join(root, "issues", "[0-9][0-9][0-9][0-9]-*.md")))
if not files:
    print("check-issues: no issue files found")
    sys.exit(1)

required = (
    "## 1. 背景与目标",
    "## 2. 参考实现剖析",
    "## 3. wonderful 的 SOTA 设计",
    "## 4. 接口与契约",
    "## 5. 验证方法",
    "## 6. 测试方案",
    "## 7. 验收标准",
    "## 8. 为什么这是 SOTA",
    "## 9. 溯源",
    "## 10. 风险与回滚",
    "| AC |",
)
title_re = re.compile(r"^# [0-9]{4} — .+")
meta_re = {
    "里程碑": re.compile(r"^\|\s*里程碑\s*\|\s*([^|]*)\|"),
    "优先级": re.compile(r"^\|\s*优先级\s*\|\s*([^|]*)\|"),
    "状态": re.compile(r"^\|\s*状态\s*\|\s*([^|]*)\|"),
}
valid_meta = {
    "里程碑": re.compile(r"^(M[0-9]+|—)$"),
    "优先级": re.compile(r"^P[0-9]$"),
    "状态": re.compile(r"^(proposed|in-progress|done|deferred|blocked)(\s.*)?$"),
}
ac_status = {"⬜", "✅", "🟡"}
cite_re = re.compile(r"refs/[a-z0-9-]+/|https?://|\[unverified\]")

fail = False
for f in files:
    rel = os.path.relpath(f, root)
    with open(f, encoding="utf-8", errors="ignore") as fh:
        lines = fh.read().splitlines()
    txt = "\n".join(lines)

    for r in required:
        if r not in txt:
            print(f"MISSING[{r}] in {rel}")
            fail = True

    if not lines or not title_re.match(lines[0]):
        print(f"BAD TITLE in {rel}: expected '# NNNN — <title>' (em dash)")
        fail = True

    for key, mre in meta_re.items():
        val = None
        for line in lines:
            m = mre.match(line)
            if m:
                val = m.group(1).strip()
                break
        if val is None:
            print(f"MISSING[METADATA {key}] in {rel}")
            fail = True
        elif not valid_meta[key].match(val):
            print(f"BAD METADATA [{key}={val}] in {rel}")
            fail = True

    ac_rows = [line for line in lines if line.startswith("| AC-")]
    if not ac_rows:
        print(f"NO AC ROWS in {rel}")
        fail = True
    for row in ac_rows:
        cols = [c.strip() for c in row.strip().strip("|").split("|")]
        status = cols[-1] if cols else ""
        if status not in ac_status:
            print(f"BAD AC STATUS [{status}] in {rel}")
            fail = True

    if not cite_re.search(txt):
        print(f"NO SOURCE CITATION in {rel}")
        fail = True

if fail:
    print("check-issues: FAIL")
    sys.exit(1)
if not custom_root:
    r = subprocess.run([sys.executable, os.path.join(script_dir, "check-ac-tests.py")], cwd=root)
    if r.returncode != 0:
        sys.exit(r.returncode)
print(f"check-issues: OK ({len(files)} issues)")
PY
