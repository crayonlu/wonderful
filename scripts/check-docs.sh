#!/usr/bin/env bash
# Resolve every refs/<repo>/<path>:<line> citation in docs/ and issues/ against the
# checkout, and check that relative markdown links point at existing files.
# Requires refs/ to be materialized (./refs/clone.sh) for the citation check.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 - <<'PY'
import os, re, sys

root = os.getcwd()
fail = False
refs_ok = os.path.isdir(os.path.join(root, "refs", "pi", ".git"))
cite_re = re.compile(r"refs/[A-Za-z0-9_.\-/]+:\d+")
link_re = re.compile(r"\]\(([^)#]+\.md[^)]*)\)")

cites = set()
md_files = []
for base in ("docs", "issues"):
    if not os.path.isdir(base):
        continue
    for dp, _, fns in os.walk(base):
        for fn in fns:
            if fn.endswith(".md"):
                p = os.path.join(dp, fn)
                md_files.append(p)
                txt = open(p, encoding="utf-8", errors="ignore").read()
                cites.update(m.group(0) for m in cite_re.finditer(txt))

if cites and refs_ok:
    for c in sorted(cites):
        path, line = c.rsplit(":", 1)
        fp = os.path.join(root, path)
        if not os.path.isfile(fp):
            print("MISSING FILE:", c); fail = True
            continue
        n = sum(1 for _ in open(fp, "rb"))
        if int(line) > n:
            print("LINE OOR:", c, f"(file has {n} lines)"); fail = True
elif cites and not refs_ok:
    print("check-docs: refs/ not materialized; skipping citation resolution")

for p in md_files:
    txt = open(p, encoding="utf-8", errors="ignore").read()
    for m in link_re.finditer(txt):
        link = m.group(1).strip()
        if link.startswith(("http://", "https://", "mailto:")):
            continue
        target = os.path.normpath(os.path.join(os.path.dirname(p), link))
        if not os.path.isfile(target):
            print("BROKEN LINK in", p, "->", link); fail = True

print("check-docs: FAIL" if fail else "check-docs: OK (%d citations)" % len(cites))
sys.exit(1 if fail else 0)
PY
