#!/usr/bin/env python3
"""BACKFILL.md ledger lint (issue 0902, plan goal: no open tails).

Sections and their contracts:

- `## Open entries` — MUST contain zero `| BF-` rows.
- `## External blockers` — items that cannot be closed inside this repo. Each row
  must name a concrete blocker (not "—" or "none") and a callback trigger, and at
  least one non-`✅` AC row in `issues/` must cite the BF id.
- `## Declined` — items the user explicitly declined; not open work, kept for
  auditability.
- Completed entries are pruned from this file once closed (their test names and
  evidence live in `WORKLOG.md` and `tests/`). If a `## Closed entries` section is
  present, each row must name a real `func Test...` / `func Benchmark...` in
  `tests/` (or `third_party/goai`) and must NOT be cited by a non-`✅` AC row.

Also checks: no BF id appears twice anywhere; no issue's non-`✅` AC row cites a BF
id that lives under `Closed entries` or is absent from the ledger entirely.

Pure filesystem reads (no repo build). Supports `--file`, `--issues-dir` and
`--tests-root` so negative fixtures can point it at temporary trees.
"""
import argparse
import glob
import os
import re
import sys


def load_defined_tests(tests_root, fork_root):
    defined = set()
    roots = [tests_root]
    if fork_root and os.path.isdir(fork_root):
        roots.append(fork_root)
    for root in roots:
        for p in glob.glob(os.path.join(root, "**", "*.go"), recursive=True):
            if not p.endswith("_test.go"):
                continue
            with open(p, encoding="utf-8") as fh:
                for m in re.finditer(r"^func (?:Test|Benchmark)([A-Za-z0-9_]+)\(", fh.read(), re.M):
                    defined.add(m.group(1))
    return defined


def parse_sections(text):
    sections = {}
    cur = None
    for line in text.splitlines():
        if line.startswith("## "):
            cur = line[3:].strip()
            sections[cur] = []
        elif cur is not None:
            sections[cur].append(line)
    return sections


def parse_rows(lines):
    out = []
    for line in lines:
        if line.startswith("| BF-"):
            cells = [c.strip() for c in line.split("|")[1:-1]]
            out.append((cells[0], cells))
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--file", default="BACKFILL.md")
    ap.add_argument("--issues-dir", default="issues")
    ap.add_argument("--tests-root", default="tests")
    ap.add_argument("--fork-root", default="third_party/goai")
    args = ap.parse_args()

    with open(args.file, encoding="utf-8") as fh:
        sections = parse_sections(fh.read())
    defined = load_defined_tests(args.tests_root, args.fork_root)

    # Non-green AC rows -> BF ids they cite.
    non_green_cites = {}
    green_cites = {}
    for issue in sorted(glob.glob(os.path.join(args.issues_dir, "[0-9][0-9][0-9][0-9]-*.md"))):
        for line in open(issue, encoding="utf-8"):
            if not line.startswith("| AC-"):
                continue
            cells = [c.strip() for c in line.split("|")[1:-1]]
            is_green = cells and cells[-1] == "✅"
            ids = set(re.findall(r"BF-[A-Za-z0-9.-]+", line))
            for bid in ids:
                target = green_cites if is_green else non_green_cites
                target.setdefault(bid, set()).add(os.path.basename(issue))

    errors = []
    seen = {}

    open_rows = parse_rows(sections.get("Open entries", []))
    for bid, cells in open_rows:
        blocker = cells[3] if len(cells) > 3 else "?"
        errors.append(f"OPEN ROW {bid} still under '## Open entries' (blocker: {blocker})")
        seen[bid] = seen.get(bid, 0) + 1

    closed_rows = parse_rows(sections.get("Closed entries", []))
    for bid, cells in closed_rows:
        seen[bid] = seen.get(bid, 0) + 1
        ev = " ".join(cells[2:])
        names = re.findall(r"(?:Test|Benchmark)([A-Za-z0-9_]+)", ev)
        real = [n for n in names if n in defined]
        if not real:
            errors.append(f"CLOSED WITHOUT REAL TEST {bid}: evidence names no existing test ({ev[:80]})")
        if bid in non_green_cites:
            errors.append(
                f"CONTRADICTION {bid}: listed under '## Closed entries' but non-green AC rows cite it: {sorted(non_green_cites[bid])}"
            )

    ext_rows = parse_rows(sections.get("External blockers", []))
    for bid, cells in ext_rows:
        seen[bid] = seen.get(bid, 0) + 1
        blocker = cells[3] if len(cells) > 3 else ""
        trigger = cells[4] if len(cells) > 4 else ""
        for label, val in (("blocker", blocker), ("callback trigger", trigger)):
            if not val or val in ("—", "-", "无", "none", "None"):
                errors.append(f"EXTERNAL ROW {bid} missing concrete {label} ({val!r})")
        if bid not in non_green_cites:
            errors.append(
                f"ORPHAN EXTERNAL ROW {bid}: no non-green AC row cites it, so its external claim is unverified"
            )

    for bid, cnt in sorted(seen.items()):
        if cnt > 1:
            errors.append(f"DUPLICATE BF ID {bid} appears {cnt} times")

    for bid, issues in sorted(non_green_cites.items()):
        if bid not in seen:
            errors.append(f"MISSING LEDGER ROW {bid}: cited by non-green AC rows {sorted(issues)} but absent from BACKFILL")

    for e in errors:
        print("BF-LINT", e)
    if errors:
        print(f"check-backfill: FAIL ({len(errors)} problems)")
        return 1
    parts = []
    if closed_rows:
        parts.append(f"{len(closed_rows)} closed with tests")
    parts.append(f"{len(ext_rows)} external-blocked")
    parts.append("0 open")
    print("check-backfill: OK (" + ", ".join(parts) + ")")
    return 0


if __name__ == "__main__":
    sys.exit(main())
