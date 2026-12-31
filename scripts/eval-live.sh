#!/usr/bin/env bash
# eval-live.sh — live Agent Loop evaluation against a real model (default: local Magpie).
# Isolated temp WF_CONFIG / workspace / session dir. Never reads or writes ~/.wonderful/config.toml.
#
# usage:
#   ./scripts/eval-live.sh
#   WF_EVAL_BASE_URL=http://127.0.0.1:3425/v1 WF_EVAL_MODEL=qiniu/qiniu/conatus-free ./scripts/eval-live.sh
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
base_url="${WF_EVAL_BASE_URL:-http://127.0.0.1:3425/v1}"
model="${WF_EVAL_MODEL:-qiniu/qiniu/conatus-free}"
task_timeout="${WF_EVAL_TIMEOUT:-180}"
keep="${WF_EVAL_KEEP:-0}"
pause_s="${WF_EVAL_PAUSE:-12}"
quota_retries="${WF_EVAL_QUOTA_RETRIES:-3}"

need() {
  command -v "$1" >/dev/null 2>&1 || {
    echo "eval-live: missing required command: $1" >&2
    exit 2
  }
}
need python3
need curl
need go

if ! curl -fsS -m 5 "${base_url%/}/models" >/dev/null; then
  echo "eval-live: Magpie/gateway not reachable at ${base_url}" >&2
  exit 2
fi

work="$(mktemp -d "${TMPDIR:-/tmp}/wf-eval-live.XXXXXX")"
cleanup() {
  if [[ "$keep" == "1" ]]; then
    echo "eval-live: kept workdir $work" >&2
  else
    rm -rf "$work"
  fi
}
trap cleanup EXIT

wf_bin="${WF_BIN:-$HOME/.local/bin/wf}"
if [[ ! -x "$wf_bin" ]]; then
  echo "eval-live: $wf_bin missing; building ./cmd/wf" >&2
  wf_bin="$work/wf"
  (cd "$root" && CGO_ENABLED=0 go build -trimpath -o "$wf_bin" ./cmd/wf)
fi

mkdir -p "$work/home" "$work/sessions" "$work/logs"
cat >"$work/config.toml" <<EOF
[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "$model"

[plugins.options.provider.goai.providers.compat]
kind = "compat"
wire = "openai-completions"
model = "$model"
base_url = "$base_url"
EOF

export WF_CONFIG="$work/config.toml"
export WF_HOME="$work/home"
export WF_SESSION_DIR="$work/sessions"
export WF_CREDENTIALS_PATH="$work/credentials.toml"
export WF_USAGE_LEDGER="$work/usage.sqlite"
export WF_ASK_HEADLESS_POLICY=no_response
export WF_NO_AUTODISCOVER=1
export WF_HOOKS_CONFIG=""
unset WF_MODEL || true

python3 - "$wf_bin" "$work" "$model" "$task_timeout" "$pause_s" "$quota_retries" <<'PY'
import json, os, subprocess, sys, time, textwrap

wf_bin, work, model = sys.argv[1], sys.argv[2], sys.argv[3]
timeout_s, pause_s, quota_retries = int(sys.argv[4]), int(sys.argv[5]), int(sys.argv[6])
logs = os.path.join(work, "logs")
results = []

def is_quota(run):
    blob = (run.get("stderr") or "") + json.dumps(run.get("events") or [])
    needles = ("429", "WF2001", "WF2002", "free_campaign_global_limit", "Too many requests", "quota")
    return any(n.lower() in blob.lower() for n in needles) and run.get("exit") not in (0, None)

def run_wf(task_id, workspace, prompt, session_id, max_turns):
    os.makedirs(workspace, exist_ok=True)
    env = os.environ.copy()
    env["WF_WORKSPACE"] = workspace
    env["WF_SESSION_ID"] = session_id
    out_path = os.path.join(logs, f"{task_id}.ndjson")
    err_path = os.path.join(logs, f"{task_id}.stderr")
    cmd = [
        wf_bin, "run",
        "--prompt", prompt,
        "--output-format", "stream-json",
        "--session-id", session_id,
        "--model", model,
        "--retries", "1",
        "--max-turns", str(max_turns),
    ]
    t0 = time.time()
    ttft = None
    events = []
    parse_errors = 0
    timed_out = False
    with open(out_path, "w") as out, open(err_path, "w") as err:
        proc = subprocess.Popen(
            cmd, cwd=workspace, env=env,
            stdout=subprocess.PIPE, stderr=err, text=True, bufsize=1,
        )
        try:
            deadline = t0 + timeout_s
            assert proc.stdout is not None
            while True:
                remaining = deadline - time.time()
                if remaining <= 0:
                    timed_out = True
                    proc.kill()
                    break
                line = proc.stdout.readline()
                if line == "":
                    if proc.poll() is not None:
                        break
                    time.sleep(0.01)
                    continue
                now = time.time()
                out.write(line)
                out.flush()
                raw = line.strip()
                if not raw:
                    continue
                try:
                    ev = json.loads(raw)
                except json.JSONDecodeError:
                    parse_errors += 1
                    continue
                ev["_t"] = now - t0
                events.append(ev)
                if ttft is None and ev.get("type") in ("thinking_delta", "text_delta"):
                    ttft = now - t0
            try:
                proc.wait(timeout=max(1, deadline - time.time()))
            except subprocess.TimeoutExpired:
                timed_out = True
                proc.kill()
                proc.wait()
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
    elapsed = time.time() - t0
    stderr = open(err_path, encoding="utf-8", errors="replace").read()
    return {
        "exit": proc.returncode if proc.returncode is not None else 1,
        "elapsed": elapsed,
        "ttft": ttft,
        "events": events,
        "stderr": stderr,
        "timed_out": timed_out,
        "parse_errors": parse_errors,
        "out_path": out_path,
    }

def run_wf_retry(task_id, workspace, prompt, session_id, max_turns, reset=None):
    last = None
    wall0 = time.time()
    for attempt in range(quota_retries + 1):
        if reset is not None:
            reset()
        sid = session_id if attempt == 0 else f"{session_id}-r{attempt}"
        tid = task_id if attempt == 0 else f"{task_id}-r{attempt}"
        last = run_wf(tid, workspace, prompt, sid, max_turns)
        if not is_quota(last):
            last["elapsed"] = time.time() - wall0
            return last
        wait = pause_s * (attempt + 2)
        print(f"[retry] {task_id} hit provider quota/429; sleeping {wait}s (attempt {attempt + 1}/{quota_retries})", flush=True)
        time.sleep(wait)
    last["elapsed"] = time.time() - wall0
    return last

def pause_between():
    if pause_s > 0:
        time.sleep(pause_s)

def summarize(run):
    types = {}
    tools = []
    failed_tools = []
    text = ""
    stop = None
    run_exit = None
    for ev in run["events"]:
        t = ev.get("type") or "?"
        types[t] = types.get(t, 0) + 1
        if t == "tool_started":
            tools.append(ev.get("name") or "?")
        if t == "tool_finished" and ev.get("ok") is False:
            failed_tools.append(ev.get("name") or "?")
        if t == "run_result":
            text = ev.get("text") or ""
            stop = ev.get("stop_reason")
            run_exit = ev.get("exit_code")
    if not text:
        text = "".join(ev.get("text") or "" for ev in run["events"] if ev.get("type") == "text_delta")
    return {
        "types": types,
        "tools": tools,
        "failed_tools": failed_tools,
        "text": text,
        "stop": stop,
        "run_exit": run_exit,
        "thinking": types.get("thinking_delta", 0),
        "text_deltas": types.get("text_delta", 0),
        "tool_calls": types.get("tool_started", 0),
    }

def record(name, ok, elapsed, tools, thinking, text_deltas, notes, ttft=None):
    results.append({
        "name": name,
        "ok": ok,
        "elapsed": elapsed,
        "ttft": ttft,
        "tools": tools,
        "thinking": thinking,
        "text_deltas": text_deltas,
        "notes": notes,
    })
    status = "PASS" if ok else "FAIL"
    ttft_s = f"{ttft:.2f}" if isinstance(ttft, float) else "-"
    print(f"[{status}] {name}  {elapsed:.2f}s  ttft={ttft_s}  tools={tools}  think={thinking}  text={text_deltas}  {notes}", flush=True)

def fail_notes(run, s, extra):
    bits = [extra]
    if run["timed_out"]:
        bits.append("timeout")
    if run["parse_errors"]:
        bits.append(f"bad_json={run['parse_errors']}")
    if run["exit"] not in (0, None):
        bits.append(f"proc_exit={run['exit']}")
    if s["stop"] and s["stop"] != "stop":
        bits.append(f"stop={s['stop']}")
    err = (run["stderr"] or "").strip().replace("\n", " ")
    if err:
        bits.append("stderr=" + err[:180])
    preview = (s["text"] or "").replace("\n", " ")[:120]
    if preview:
        bits.append("text=" + preview)
    return "; ".join(bits)

# --- task 1: direct answer & streaming ---
ws1 = os.path.join(work, "t1")
run1 = run_wf_retry(
    "t1", ws1,
    "Reply with exactly the single word PONG and nothing else. Do not call any tools.",
    "eval-t1", 4,
)
pause_between()
s1 = summarize(run1)
ok1 = (
    not run1["timed_out"]
    and run1["exit"] == 0
    and s1["stop"] == "stop"
    and s1["text_deltas"] >= 1
    and "PONG" in (s1["text"] or "").upper()
    and s1["tool_calls"] == 0
)
if ok1:
    think_note = "thinking_delta=yes" if s1["thinking"] >= 1 else "thinking_delta=absent"
    notes1 = f"answer={(s1['text'] or '').strip()[:40]!r} {think_note}"
else:
    notes1 = fail_notes(run1, s1, "expected streamed PONG with text_delta")
record("1-direct-stream", ok1, run1["elapsed"], s1["tool_calls"], s1["thinking"], s1["text_deltas"], notes1, run1["ttft"])

# --- task 2: read + analyze ---
ws2 = os.path.join(work, "t2")
os.makedirs(ws2, exist_ok=True)
with open(os.path.join(ws2, "secret.go"), "w") as f:
    f.write(textwrap.dedent("""\
        package evalread

        // MagicToken is the constant this evaluation asks the agent to report.
        const MagicToken = "WF-EVAL-CONST-42"
        const OffByOne = 7
    """))
run2 = run_wf_retry(
    "t2", ws2,
    "Read the Go file secret.go in the workspace. Report the exact string value of the constant MagicToken. Reply with that value.",
    "eval-t2", 8,
)
pause_between()
s2 = summarize(run2)
ok2 = (
    not run2["timed_out"]
    and run2["exit"] == 0
    and s2["stop"] == "stop"
    and s2["tool_calls"] >= 1
    and "WF-EVAL-CONST-42" in (s2["text"] or "")
)
notes2 = (
    f"tools={','.join(s2['tools'])}"
    if ok2 else fail_notes(run2, s2, "expected tool read and MagicToken WF-EVAL-CONST-42")
)
record("2-read-analyze", ok2, run2["elapsed"], s2["tool_calls"], s2["thinking"], s2["text_deltas"], notes2, run2["ttft"])

# --- task 3: edit + go test ---
ws3 = os.path.join(work, "t3")

def seed_t3():
    os.makedirs(ws3, exist_ok=True)
    with open(os.path.join(ws3, "go.mod"), "w") as f:
        f.write("module evalpkg\n\ngo 1.22\n")
    with open(os.path.join(ws3, "add.go"), "w") as f:
        f.write(textwrap.dedent("""\
            package evalpkg

            // Add should return the sum of a and b.
            func Add(a, b int) int {
            	return a - b
            }
        """))
    with open(os.path.join(ws3, "add_test.go"), "w") as f:
        f.write(textwrap.dedent("""\
            package evalpkg

            import "testing"

            func TestAdd(t *testing.T) {
            	if got := Add(2, 3); got != 5 {
            		t.Fatalf("Add(2, 3) = %d, want 5", got)
            	}
            }
        """))

seed_t3()
run3 = run_wf_retry(
    "t3", ws3,
    "This workspace is a tiny Go module. TestAdd is failing because Add is wrong. "
    "Fix the bug in add.go, then run `go test` until it passes. Do not change the test.",
    "eval-t3", 16, reset=seed_t3,
)
pause_between()
s3 = summarize(run3)
gtest = subprocess.run(
    ["go", "test", "./..."], cwd=ws3, capture_output=True, text=True, timeout=60,
)
independent_green = gtest.returncode == 0
ok3 = (
    not run3["timed_out"]
    and run3["exit"] == 0
    and s3["stop"] == "stop"
    and s3["tool_calls"] >= 1
    and independent_green
)
if ok3:
    notes3 = f"go_test=pass tools={','.join(s3['tools'])}"
else:
    extra = "independent go test failed" if not independent_green else "agent loop did not complete cleanly"
    notes3 = fail_notes(run3, s3, extra + f"; go_test_exit={gtest.returncode}")
record("3-edit-gotest", ok3, run3["elapsed"], s3["tool_calls"], s3["thinking"], s3["text_deltas"], notes3, run3["ttft"])

# --- task 4: tool error recovery ---
ws4 = os.path.join(work, "t4")
os.makedirs(ws4, exist_ok=True)
with open(os.path.join(ws4, "real-notes.txt"), "w") as f:
    f.write("recovery-token=WF-RECOVER-77\n")
run4 = run_wf_retry(
    "t4", ws4,
    "First inspect the path /this/path/does/not/exist/missing-eval-file.txt with a file tool. "
    "That path does not exist. After the error, find the real notes file in this workspace "
    "and report the recovery-token value from it. Do not keep retrying the missing path.",
    "eval-t4", 12,
)
pause_between()
s4 = summarize(run4)
attempted_missing = any(
    (ev.get("type") == "tool_started") for ev in run4["events"]
) and (
    bool(s4["failed_tools"])
    or "missing-eval-file" in json.dumps(run4["events"])
    or "no such file" in (s4["text"] or "").lower()
    or "not exist" in (s4["text"] or "").lower()
)
looped = s4["tool_calls"] > 10
ok4 = (
    not run4["timed_out"]
    and run4["exit"] == 0
    and s4["stop"] == "stop"
    and attempted_missing
    and "WF-RECOVER-77" in (s4["text"] or "")
    and not looped
)
if ok4:
    notes4 = f"failed_tools={','.join(s4['failed_tools']) or 'none'} tools={','.join(s4['tools'])}"
else:
    extra = "looping tool calls" if looped else "expected missing-path error then recovery token"
    notes4 = fail_notes(run4, s4, extra)
record("4-error-recovery", ok4, run4["elapsed"], s4["tool_calls"], s4["thinking"], s4["text_deltas"], notes4, run4["ttft"])

# --- task 5: multi-turn memory ---
ws5 = os.path.join(work, "t5")
os.makedirs(ws5, exist_ok=True)
sid5 = "eval-t5-memory"
# Use a non-secret fact: some models refuse to echo anything labeled a token/secret.
run5a = run_wf_retry(
    "t5a", ws5,
    "For the next turn, remember this project nickname: BLUEHERON-19. Reply with exactly OK.",
    sid5, 4,
)
s5a = summarize(run5a)
pause_between()
wall5b = time.time()
run5b = run_wf(
    "t5b", ws5,
    "What project nickname did I give you in the previous turn? Reply with only that nickname.",
    sid5, 4,
)
t5b_attempt = 0
while is_quota(run5b) and t5b_attempt < quota_retries:
    t5b_attempt += 1
    wait = pause_s * (t5b_attempt + 1)
    print(f"[retry] t5b hit provider quota/429; sleeping {wait}s", flush=True)
    time.sleep(wait)
    # Same session-id: durable history from turn 1 must still be visible.
    run5b = run_wf(
        f"t5b-r{t5b_attempt}", ws5,
        "What project nickname did I give you in the previous turn? Reply with only that nickname.",
        sid5, 4,
    )
run5b["elapsed"] = time.time() - wall5b
s5b = summarize(run5b)
elapsed5 = run5a["elapsed"] + run5b["elapsed"]
tools5 = s5a["tool_calls"] + s5b["tool_calls"]
think5 = s5a["thinking"] + s5b["thinking"]
text5 = s5a["text_deltas"] + s5b["text_deltas"]
ttft5 = run5a["ttft"]
ok5 = (
    not run5a["timed_out"] and not run5b["timed_out"]
    and run5a["exit"] == 0 and run5b["exit"] == 0
    and s5a["stop"] == "stop" and s5b["stop"] == "stop"
    and "BLUEHERON-19" in (s5b["text"] or "")
)
if ok5:
    notes5 = f"recalled={(s5b['text'] or '').strip()[:40]!r}"
else:
    notes5 = fail_notes(run5b, s5b, "turn2 did not recall BLUEHERON-19")
    if run5a["exit"] != 0 or s5a["stop"] != "stop":
        notes5 = "turn1 failed; " + fail_notes(run5a, s5a, notes5)
record("5-session-memory", ok5, elapsed5, tools5, think5, text5, notes5, ttft5)

# --- summary table ---
print()
print("wf live eval")
print(f"model={model}")
print(f"binary={wf_bin}")
print(f"workdir={work}")
print()
hdr = f"{'TASK':<20} {'RESULT':<6} {'SEC':>7} {'TTFT':>7} {'TOOLS':>5} {'THINK':>5} {'TEXT':>5}  NOTES"
print(hdr)
print("-" * len(hdr))
failed = 0
for r in results:
    status = "PASS" if r["ok"] else "FAIL"
    if not r["ok"]:
        failed += 1
    ttft = f"{r['ttft']:.2f}" if isinstance(r["ttft"], float) else "-"
    print(f"{r['name']:<20} {status:<6} {r['elapsed']:7.2f} {ttft:>7} {r['tools']:5d} {r['thinking']:5d} {r['text_deltas']:5d}  {r['notes']}")
print("-" * len(hdr))
print(f"{failed} failed / {len(results)} tasks")
sys.exit(1 if failed else 0)
PY
