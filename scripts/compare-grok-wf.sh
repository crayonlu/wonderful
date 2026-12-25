#!/usr/bin/env bash
# Compare wonderful (`wf`) and Grok Build (`grok`) on the same single-turn task
# in the same workspace. Both run headless; this records wall time, exit code,
# output and (when reported) token usage. They use different models/backends, so
# treat timing as harness-overhead context, not a model-quality verdict.
#
# usage: scripts/compare-grok-wf.sh <workspace-dir> -- <prompt>
set -euo pipefail
cd "$(dirname "$0")/.."

if [ $# -lt 3 ] || [ "$2" != "--" ]; then
  echo "usage: $0 <workspace-dir> -- <prompt>" >&2
  exit 2
fi
ws=$1
shift 2
prompt=$*

mkdir -p "$ws"
out_dir=benchmarks/results
mkdir -p "$out_dir"
stamp=$(date +%Y-%m-%d)

wf_bin=${WF_BIN:-$(command -v wf || true)}
if [ -z "$wf_bin" ]; then
  wf_bin=$(mktemp -t wf-review-XXXXXX)
  CGO_ENABLED=0 go build -trimpath -o "$wf_bin" ./cmd/wf
fi
grok_bin=${GROK_BIN:-$(command -v grok || true)}
if [ -z "$grok_bin" ]; then
  echo "grok not found; set GROK_BIN" >&2
  exit 1
fi

run_one() {
  local name=$1; shift
  local start end dur code
  start=$(python3 -c 'import time;print(time.time())')
  set +e
  ( cd "$ws" && timeout 300 "$@" >"/tmp/${name}.out" 2>"/tmp/${name}.err" )
  code=$?
  set -e
  end=$(python3 -c 'import time;print(time.time())')
  dur=$(python3 -c "print(round($end-$start,3))")
  echo "$name|$code|$dur"
}

wf_res=$(run_one wf "$wf_bin" run --prompt "$prompt" --output-format json --retries 2)
grok_res=$(run_one grok "$grok_bin" -p "$prompt" --output-format json --always-approve --cwd "$ws")

python3 - "$stamp" "$prompt" "$wf_res" "$grok_res" <<'PY'
import json, os, sys
stamp, prompt, wf_res, grok_res = sys.argv[1:5]

def parse(line, outfile):
    name, code, dur = line.split("|")
    text = ""
    try:
        with open(outfile, "r", errors="replace") as f:
            text = f.read()
    except FileNotFoundError:
        pass
    usage = None
    try:
        obj = json.loads(text)
        usage = obj.get("usage")
        text = obj.get("text") or obj.get("result") or text
    except Exception:
        pass
    return {"harness": name, "exit_code": int(code), "duration_s": float(dur),
            "usage": usage, "output_chars": len(text), "output_head": text[:400]}

record = {
    "schema": "wf.bench.v1",
    "date": stamp,
    "prompt": prompt,
    "runs": [parse(wf_res, "/tmp/wf.out"), parse(grok_res, "/tmp/grok.out")],
    "note": "different models/backends; timing is harness-overhead context, not model quality",
}
path = f"benchmarks/results/{stamp}-grok-vs-wf.json"
with open(path, "w") as f:
    json.dump(record, f, indent=2)
print(f"wrote {path}")
for r in record["runs"]:
    print(f"{r['harness']:6} exit={r['exit_code']} duration={r['duration_s']}s chars={r['output_chars']} usage={r['usage']}")
PY
rm -f /tmp/wf.out /tmp/wf.err /tmp/grok.out /tmp/grok.err
