#!/usr/bin/env python3
"""AC lint (BF-D9.1): every green AC must name a Go test that exists.

For each `| AC-... | ... | ✅ |` row, take backtick tokens that look like
`TestX`/`BenchmarkX` (optionally ending in `*` for a prefix) and require a
matching `func TestX`/`func BenchmarkX` in the Go sources. Rows that are not
green are skipped: an unfinished AC may name a test that does not exist yet.
"""
import glob
import re
import sys

SOURCES = (
    glob.glob("tests/**/*.go", recursive=True)
    + glob.glob("internal/**/*.go", recursive=True)
    + glob.glob("server/**/*.go", recursive=True)
    + glob.glob("tui/**/*.go", recursive=True)
)
DEF_RE = re.compile(r"^func (Test|Benchmark)([A-Za-z0-9_]+)\(", re.M)

defined = set()
for path in SOURCES:
    with open(path, encoding="utf-8") as fh:
        for m in DEF_RE.finditer(fh.read()):
            defined.add(m.group(1) + m.group(2))

name_re = re.compile(r"`((?:Test|Benchmark)[A-Za-z0-9_]+)(\*?)`")
row_re = re.compile(r"^\|\s*(AC-[^|]+)\|")
fail = 0
checked = 0
for issue in sorted(glob.glob("issues/[0-9][0-9][0-9][0-9]-*.md")):
    for line in open(issue, encoding="utf-8"):
        if not row_re.match(line) or "✅" not in line:
            continue
        for name, star in name_re.findall(line):
            checked += 1
            ok = any(d.startswith(name) for d in defined) if star else name in defined
            if not ok:
                print(f"MISSING TEST {name}{star} in {issue}")
                fail = 1

if checked == 0:
    print("check-ac-tests: no green AC rows found", file=sys.stderr)
    sys.exit(1)
if fail:
    print("check-ac-tests: FAIL")
    sys.exit(1)
print(f"check-ac-tests: OK ({checked} named tests)")
