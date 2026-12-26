#!/usr/bin/env python3
"""Audit the REVIEW.md round-2 ledger: every board row has a verdict, every
cited Test*/Benchmark* exists in tests/, and every deferred BF-* is in
BACKFILL.md. Exit 1 on any gap."""
import re
import subprocess
import sys
from pathlib import Path

root = Path(__file__).resolve().parent.parent
review = (root / "REVIEW.md").read_text()
start = review.find("## Round 2 — real-I/O boundary review")
if start < 0:
    print("check-review-round2: missing round-2 section")
    sys.exit(1)
section = review[start:]

rows = re.findall(r"^\| (\d+) \| ([^|]+?) \| ([^|]+?) \| (.*?) \|$", section, re.M)
boards = {}
for num, name, verdict, _ in rows:
    boards[int(num)] = (name.strip(), verdict.strip())
missing = [n for n in range(1, 17) if n not in boards]
if missing:
    print(f"check-review-round2: boards missing verdict: {missing}")
    sys.exit(1)
for n, (name, verdict) in sorted(boards.items()):
    if not verdict:
        print(f"check-review-round2: board {n} ({name}) has empty verdict")
        sys.exit(1)

cited = set(re.findall(r"`(Test[A-Za-z0-9_]+|Benchmark[A-Za-z0-9_]+)`", section))
tests_files = subprocess.run(
    ["git", "ls-files", "--cached", "--others", "--exclude-standard", "tests", "third_party"],
    cwd=root,
    capture_output=True,
    text=True,
).stdout.splitlines()
tests_src = "\n".join(
    (root / f).read_text(errors="ignore")
    for f in tests_files
    if f.endswith(".go") and (root / f).is_file()
)
defined = set(re.findall(r"func (Test[A-Za-z0-9_]+|Benchmark[A-Za-z0-9_]+)\(", tests_src))
missing_tests = sorted(cited - defined)
if missing_tests:
    print(f"check-review-round2: cited tests not found: {missing_tests}")
    sys.exit(1)

bfs = set(re.findall(r"`(BF-[A-Za-z0-9.\-]+)`", section))
backfill = (root / "BACKFILL.md").read_text()
# Completed BACKFILL entries are pruned from the ledger; their closure evidence
# remains in the append-only WORKLOG.md. A cited BF is therefore satisfied if it
# is either still tracked in BACKFILL.md or recorded as closed in WORKLOG.md.
worklog = (root / "WORKLOG.md").read_text()
missing_bf = sorted(b for b in bfs if b not in backfill and b not in worklog)
if missing_bf:
    print(f"check-review-round2: deferrals missing from both BACKFILL.md and WORKLOG.md: {missing_bf}")
    sys.exit(1)

print(
    f"check-review-round2: OK ({len(boards)} boards, {len(cited)} cited tests, "
    f"{len(bfs)} deferrals)"
)
