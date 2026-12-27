#!/usr/bin/env bash
# Resolve every refs/<repo>/<path>:<line> citation in docs/ and issues/ against the
# checkout, check relative markdown links, and detect refs/LOCK.json SHA drift.
# --allow-missing-refs skips citation resolution when refs/ is not materialized.
# --allow-drift permits a LOCK SHA that differs from the checkout HEAD.
# Optional WF_LINT_ROOT (or first positional path) selects another repo root.
set -euo pipefail
script_dir="$(cd "$(dirname "$0")" && pwd)"
python3 - "$script_dir" "$@" <<'PY'
import json, os, re, subprocess, sys

script_dir = sys.argv[1]
args = sys.argv[2:]
flags = {a for a in args if a.startswith("--")}
pos = [a for a in args if not a.startswith("--")]
unknown = flags - {"--allow-missing-refs", "--allow-drift"}
if unknown:
    print("check-docs: unknown option(s):", ", ".join(sorted(unknown)))
    sys.exit(1)
allow_missing_refs = "--allow-missing-refs" in flags
allow_drift = "--allow-drift" in flags
root = os.path.abspath(pos[0] if pos else os.environ.get("WF_LINT_ROOT", os.path.dirname(script_dir)))

cite_re = re.compile(r"refs/[A-Za-z0-9_.\-/]+:\d+")
link_re = re.compile(r"\]\(([^)#]+\.md[^)]*)\)")

cites = set()
md_files = []
for base in ("docs", "issues"):
    d = os.path.join(root, base)
    if not os.path.isdir(d):
        continue
    for dp, _, fns in os.walk(d):
        for fn in fns:
            if fn.endswith(".md"):
                p = os.path.join(dp, fn)
                md_files.append(p)
                with open(p, encoding="utf-8", errors="ignore") as fh:
                    cites.update(m.group(0) for m in cite_re.finditer(fh.read()))

fail = False
lock_path = os.path.join(root, "refs", "LOCK.json")
entries = {}
if os.path.isfile(lock_path):
    try:
        with open(lock_path, encoding="utf-8") as fh:
            data = json.load(fh)
        entries = data.get("refs", {}) if isinstance(data, dict) else {}
    except (ValueError, OSError) as exc:
        print(f"WF9002: check-docs: invalid refs/LOCK.json: {exc}")
        fail = True
if not isinstance(entries, dict):
    print("WF9002: check-docs: refs/LOCK.json 'refs' must be an object")
    entries = {}
    fail = True

checkouts = {
    name: os.path.join(root, "refs", name)
    for name in entries
    if os.path.isdir(os.path.join(root, "refs", name, ".git"))
}
materialized = os.path.isfile(lock_path) and bool(checkouts)

if not materialized:
    if not allow_missing_refs:
        print("WF9001: check-docs: refs/ not materialized; run ./refs/clone.sh or pass --allow-missing-refs")
        fail = True
else:
    for name, meta in entries.items():
        sha = meta.get("sha") if isinstance(meta, dict) else None
        if not sha:
            continue
        repo = os.path.join(root, "refs", name)
        r = subprocess.run(["git", "-C", repo, "rev-parse", "HEAD"], capture_output=True, text=True)
        actual = r.stdout.strip() if r.returncode == 0 else "<missing>"
        if actual != sha:
            msg = (f"WF9002: LOCK SHA DRIFT refs/{name}: LOCK={sha} HEAD={actual}; "
                   "line numbers may drift, re-baseline per docs/007")
            if allow_drift:
                print("DRIFT (allowed):", msg)
            else:
                print(msg)
                fail = True
    for c in sorted(cites):
        path, line = c.rsplit(":", 1)
        fp = os.path.join(root, path)
        if not os.path.isfile(fp):
            print("WF9003: MISSING FILE:", c)
            fail = True
            continue
        with open(fp, "rb") as fh:
            n = sum(1 for _ in fh)
        if int(line) > n:
            print(f"WF9003: LINE OOR: {c} (file has {n} lines)")
            fail = True

for p in md_files:
    with open(p, encoding="utf-8", errors="ignore") as fh:
        txt = fh.read()
    for m in link_re.finditer(txt):
        link = m.group(1).strip()
        if link.startswith(("http://", "https://", "mailto:")):
            continue
        target = os.path.normpath(os.path.join(os.path.dirname(p), link))
        if not os.path.isfile(target):
            print("WF9003: BROKEN LINK in", os.path.relpath(p, root), "->", link)
            fail = True

print("check-docs: FAIL" if fail else "check-docs: OK (%d citations)" % len(cites))
sys.exit(1 if fail else 0)
PY
