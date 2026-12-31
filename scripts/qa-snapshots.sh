#!/usr/bin/env bash
# qa-snapshots.sh — capture real-terminal PNG screenshots of wf-tui with vhs.
# Isolated fake OpenAI-compatible server; never reads ~/.wonderful/config.toml.
#
# Usage:
#   ./scripts/qa-snapshots.sh [OUT_DIR]
# Default OUT_DIR: /tmp/wf-tui-snapshots
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
out_dir="${1:-/tmp/wf-tui-snapshots}"

if ! command -v vhs >/dev/null 2>&1; then
  echo "qa-snapshots: vhs is not installed." >&2
  echo "Install Charmbracelet VHS, then re-run:" >&2
  echo "  brew install vhs" >&2
  echo "  # or: go install github.com/charmbracelet/vhs@latest" >&2
  exit 2
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "qa-snapshots: python3 is required for the local fake model server." >&2
  exit 2
fi

resolve_bin() {
  local name="$1"
  if command -v "$name" >/dev/null 2>&1; then
    command -v "$name"
    return
  fi
  if [[ -x "${HOME}/.local/bin/${name}" ]]; then
    echo "${HOME}/.local/bin/${name}"
    return
  fi
  echo "qa-snapshots: ${name} not found on PATH or in ~/.local/bin" >&2
  echo "Build it with: ./scripts/dev.sh --tui --server" >&2
  exit 2
}

tui_bin="$(resolve_bin wf-tui)"
server_bin="$(resolve_bin wf-server)"

# macOS caps Unix-socket paths at 104 bytes; keep the temp root short.
work="$(mktemp -d /tmp/wfs.XXXXXX)"
fake_pid=""
server_pid=""

cleanup() {
  local pid=""
  if [[ -n "${fake_pid}" ]] && kill -0 "${fake_pid}" 2>/dev/null; then
    kill -TERM "${fake_pid}" 2>/dev/null || true
    wait "${fake_pid}" 2>/dev/null || true
  fi
  if [[ -n "${server_pid}" ]] && kill -0 "${server_pid}" 2>/dev/null; then
    pid="${server_pid}"
  elif [[ -f "${work}/server/server.json" ]]; then
    pid="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("pid") or "")' \
      "${work}/server/server.json" 2>/dev/null || true)"
  fi
  if [[ -n "${pid}" ]] && kill -0 "${pid}" 2>/dev/null; then
    kill -TERM "${pid}" 2>/dev/null || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
      kill -0 "${pid}" 2>/dev/null || break
      sleep 0.1
    done
    kill -KILL "${pid}" 2>/dev/null || true
    if [[ "${pid}" == "${server_pid}" ]]; then
      wait "${server_pid}" 2>/dev/null || true
    fi
  fi
  rm -rf "${work}"
}
trap cleanup EXIT

real_home="${HOME}"
mkdir -p "${work}/home/Library" "${work}/sessions" "${work}/ws" "${work}/server" "${out_dir}"
# Keep user fonts visible after HOME isolation so vhs can render a crisp mono face.
if [[ -d "${real_home}/Library/Fonts" ]]; then
  ln -s "${real_home}/Library/Fonts" "${work}/home/Library/Fonts"
fi
cat >"${work}/ws/SNAPSHOT.md" <<'EOF'
# Demo notes

wonderful snapshot fixture.
token: SNAPSHOT_FILE_OK
EOF
cat >"${work}/ws/RELEASE.md" <<'EOF'
# Release checklist

offline smoke fixture.
token: RELEASE_FILE_OK
EOF

cat >"${work}/fake-openai.py" <<'PY'
#!/usr/bin/env python3
"""Deterministic OpenAI-compatible SSE server for wf-tui snapshots."""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

port_file, log_file = sys.argv[1], sys.argv[2]
MODEL = "demo/wonderful-pro"
MODELS = [
    "demo/wonderful-pro",
    "demo/wonderful-fast",
    "demo/wonderful-mini",
]
REASONING = (
    "Inspecting SNAPSHOT.md and drafting a structured summary.\n"
    "Checking demo notes and token formatting."
)
MARKDOWN = """## SNAPSHOT_REPLY_OK

Read **SNAPSHOT.md** and extracted the demo notes.

- thinking streamed first
- `read` fetched the workspace file
- this reply is **Markdown**

```go
fmt.Println("wonderful")
```
"""
RELEASE_MARKDOWN = (
    "RELEASE_REPLY_OK: Verified offline smoke checklist and rollback notes."
)


def log(msg):
    with open(log_file, "a", encoding="utf-8") as fh:
        fh.write(msg + "\n")


def req_model(req):
    m = req.get("model")
    return m if isinstance(m, str) and m else MODEL


def user_text(req):
    parts = []
    for msg in req.get("messages") or []:
        if not isinstance(msg, dict) or msg.get("role") != "user":
            continue
        content = msg.get("content")
        if isinstance(content, str):
            parts.append(content)
        elif isinstance(content, list):
            for block in content:
                if isinstance(block, dict) and isinstance(block.get("text"), str):
                    parts.append(block["text"])
    return "\n".join(parts)


def chunk(delta, finish=None, model=MODEL):
    body = {
        "id": "snap1",
        "object": "chat.completion.chunk",
        "created": 1,
        "model": model,
        "choices": [{"index": 0, "delta": delta, "finish_reason": finish}],
    }
    return "data: " + json.dumps(body, ensure_ascii=False) + "\n\n"


def sse_tool(model=MODEL):
    args = json.dumps({"path": "SNAPSHOT.md"})
    mid = max(1, len(args) // 2)
    parts = [
        chunk({"reasoning_content": REASONING}, model=model),
        chunk({
            "tool_calls": [{
                "index": 0,
                "id": "call_snap_read",
                "type": "function",
                "function": {"name": "read", "arguments": args[:mid]},
            }]
        }, model=model),
        chunk({
            "tool_calls": [{
                "index": 0,
                "function": {"arguments": args[mid:]},
            }]
        }, model=model),
        chunk({}, "tool_calls", model=model),
        "data: [DONE]\n\n",
    ]
    return "".join(parts)


def sse_text(text=MARKDOWN, model=MODEL):
    parts = []
    step = 48
    for i in range(0, len(text), step):
        parts.append(chunk({"content": text[i:i + step]}, model=model))
    parts.append(chunk({}, "stop", model=model))
    parts.append("data: [DONE]\n\n")
    return "".join(parts)


def json_tool(model=MODEL):
    return {
        "id": "snap1",
        "object": "chat.completion",
        "created": 1,
        "model": model,
        "choices": [{
            "index": 0,
            "finish_reason": "tool_calls",
            "message": {
                "role": "assistant",
                "content": None,
                "reasoning_content": REASONING,
                "tool_calls": [{
                    "id": "call_snap_read",
                    "type": "function",
                    "function": {
                        "name": "read",
                        "arguments": json.dumps({"path": "SNAPSHOT.md"}),
                    },
                }],
            },
        }],
    }


def json_text(text=MARKDOWN, model=MODEL):
    return {
        "id": "snap1",
        "object": "chat.completion",
        "created": 1,
        "model": model,
        "choices": [{
            "index": 0,
            "finish_reason": "stop",
            "message": {"role": "assistant", "content": text},
        }],
    }


def wants_tool_followup(req):
    for msg in req.get("messages") or []:
        if not isinstance(msg, dict):
            continue
        if msg.get("role") == "tool" or msg.get("tool_call_id"):
            return True
        if msg.get("role") == "assistant" and msg.get("tool_calls"):
            return True
    return False


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        log("%s - %s" % (self.address_string(), fmt % args))

    def _send(self, code, content_type, body):
        data = body if isinstance(body, bytes) else body.encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path in ("/models", "/v1/models"):
            payload = {
                "object": "list",
                "data": [{"id": m, "object": "model"} for m in MODELS],
            }
            self._send(200, "application/json", json.dumps(payload))
            return
        self._send(404, "application/json", '{"error":{"message":"not found"}}')

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            req = json.loads(raw.decode("utf-8") or "{}")
        except json.JSONDecodeError:
            req = {}
        model = req_model(req)
        utext = user_text(req)
        is_release = "RELEASE.md" in utext
        follow = wants_tool_followup(req)
        stream = bool(req.get("stream", True))
        log("POST %s model=%s stream=%s followup=%s release=%s" % (
            self.path, model, stream, follow, is_release,
        ))
        if not stream:
            if is_release:
                payload = json_text(RELEASE_MARKDOWN, model=model)
            else:
                payload = json_text(MARKDOWN, model=model) if follow else json_tool(model=model)
            self._send(200, "application/json", json.dumps(payload, ensure_ascii=False))
            return
        if is_release:
            body = sse_text(RELEASE_MARKDOWN, model=model)
        else:
            body = sse_text(MARKDOWN, model=model) if follow else sse_tool(model=model)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        for event in body.split("\n\n"):
            if not event:
                continue
            self.wfile.write((event + "\n\n").encode("utf-8"))
            self.wfile.flush()
            time.sleep(0.015)


httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
with open(port_file, "w", encoding="utf-8") as fh:
    fh.write(str(httpd.server_address[1]))
log("listening on 127.0.0.1:%s" % httpd.server_address[1])
httpd.serve_forever()
PY

python3 "${work}/fake-openai.py" "${work}/fake.port" "${work}/fake.log" &
fake_pid=$!
for _ in $(seq 1 50); do
  [[ -s "${work}/fake.port" ]] && break
  sleep 0.05
done
if [[ ! -s "${work}/fake.port" ]]; then
  echo "qa-snapshots: fake OpenAI server did not publish a port" >&2
  cat "${work}/fake.log" >&2 || true
  exit 1
fi
fake_port="$(cat "${work}/fake.port")"

cat >"${work}/config.toml" <<EOF
[plugins]
preset = "headless"

[plugins.options.provider.goai]
default_wire = "openai-completions"
default_model = "demo/wonderful-pro"

[plugins.options.provider.goai.providers.compat]
kind = "compat"
wire = "openai-completions"
model = "demo/wonderful-pro"
base_url = "http://127.0.0.1:${fake_port}/v1"

[plugins.options.provider.goai.providers.fast]
kind = "compat"
wire = "openai-completions"
model = "demo/wonderful-fast"
base_url = "http://127.0.0.1:${fake_port}/v1"

[plugins.options.provider.goai.providers.mini]
kind = "compat"
wire = "openai-completions"
model = "demo/wonderful-mini"
base_url = "http://127.0.0.1:${fake_port}/v1"

[approval]
mode = "yolo"
EOF

export HOME="${work}/home"
export WF_HOME="${work}/home/.wonderful"
export WF_CONFIG="${work}/config.toml"
export WF_SESSION_DIR="${work}/sessions"
export WF_SERVER_SOCKET="${work}/server/s.sock"
export WF_SERVER_BIN="${server_bin}"
export WF_CREDENTIALS_PATH="${work}/home/credentials.toml"
export WF_USAGE_LEDGER="${work}/home/usage.sqlite"
export WF_ASK_HEADLESS_POLICY=no_response
export WF_NO_AUTODISCOVER=1
export WF_HOOKS_CONFIG=""
export WF_TUI_CONFIG="${work}/tui.toml"
: >"${WF_TUI_CONFIG}"
export TERM=xterm-256color
export COLORTERM=truecolor
unset NO_COLOR || true
unset WF_MODEL || true
unset OPENAI_API_KEY OPENAI_BASE_URL || true
unset ANTHROPIC_API_KEY ANTHROPIC_BASE_URL || true
unset DEEPSEEK_API_KEY DEEPSEEK_BASE_URL || true
unset GEMINI_API_KEY GOOGLE_API_KEY GOOGLE_BASE_URL || true
unset OPENROUTER_API_KEY XAI_API_KEY OLLAMA_HOST || true

mkdir -p "${WF_HOME}"
"${server_bin}" --socket "${WF_SERVER_SOCKET}" --session-dir "${WF_SESSION_DIR}" \
  --config "${WF_CONFIG}" >"${work}/server.log" 2>&1 &
server_pid=$!
for _ in $(seq 1 80); do
  if [[ -s "${work}/server/auth-token" ]]; then
    break
  fi
  if ! kill -0 "${server_pid}" 2>/dev/null; then
    echo "qa-snapshots: wf-server exited before becoming ready" >&2
    cat "${work}/server.log" >&2 || true
    exit 1
  fi
  sleep 0.05
done
if [[ ! -s "${work}/server/auth-token" ]]; then
  echo "qa-snapshots: wf-server did not publish auth-token" >&2
  cat "${work}/server.log" >&2 || true
  exit 1
fi

cat >"${work}/launch-tui.sh" <<EOF
#!/usr/bin/env bash
cd "${work}/ws"
exec "${tui_bin}" --socket "${WF_SERVER_SOCKET}" --cwd "${work}/ws"
EOF
chmod +x "${work}/launch-tui.sh"

font_family="Menlo"
if command -v fc-list >/dev/null 2>&1; then
  # Probe with the developer's real HOME so isolated snapshot HOME still
  # sees user-installed fonts. Avoid grep -q: pipefail + SIGPIPE looks like a miss.
  if HOME="${real_home}" fc-list : family 2>/dev/null | grep -i "JetBrainsMono Nerd Font" >/dev/null; then
    font_family="JetBrainsMono Nerd Font"
  elif HOME="${real_home}" fc-list : family 2>/dev/null | grep -i "JetBrains Mono" >/dev/null; then
    font_family="JetBrains Mono"
  fi
fi

write_common_sets() {
  local width="$1" height="$2" fontsize="$3" padding="$4"
  cat <<EOF
Set Shell "bash"
Set FontFamily "${font_family}"
Set FontSize ${fontsize}
Set Width ${width}
Set Height ${height}
Set Padding ${padding}
Set Framerate 30
Set TypingSpeed 8ms
Set WaitTimeout 30s
Set Theme "Catppuccin Mocha"
EOF
}

# vhs 2.0.1 Screenshot accepts a quoted path; unquoted absolute paths fail to parse.
cat >"${work}/wide.tape" <<EOF
$(write_common_sets 1600 900 15 16)
Hide
Type "${work}/launch-tui.sh"
Enter
Show
Wait+Screen@20s /Start a task|No active sessions/
Screenshot "${out_dir}/01-dashboard-empty-1600.png"
Type "n"
Wait+Screen@15s /Ask wonderful/
Screenshot "${out_dir}/02-session-empty-1600.png"
Type "Read SNAPSHOT.md and summarize the demo notes."
Enter
Wait+Screen@30s /SNAPSHOT_REPLY_OK/
Wait+Screen@15s /fmt\.Println/
Wait+Screen@15s /Enter send/
Ctrl+O
Wait+Screen@10s /Checking demo notes|Expanded/
Screenshot "${out_dir}/03-session-transcript-1600.png"
Type "/"
Wait+Screen@10s /\/compact|commands/
Screenshot "${out_dir}/04-slash-palette-1600.png"
Escape
Wait+Screen@10s /Ask wonderful/
Type "?"
Wait+Screen@10s /Keybindings/
Screenshot "${out_dir}/05-help-modal-1600.png"
Escape
Wait+Screen@10s /Enter send/
Type "/model"
Wait+Screen@10s /\/model/
Enter
Wait+Screen@15s /wonderful-fast/
Screenshot "${out_dir}/07-model-picker-1600.png"
Escape
Wait+Screen@10s /Enter send/
Type "/effort"
Wait+Screen@10s /\/effort/
Enter
Wait+Screen@10s /medium/
Screenshot "${out_dir}/08-effort-picker-1600.png"
Escape
Wait+Screen@10s /Enter send/
Ctrl+F
Wait+Screen@10s /Find:/
Type "SNAPSHOT"
Wait+Screen@10s /Find: SNAPSHOT.*[1-9]\//
Screenshot "${out_dir}/09-session-search-1600.png"
Escape
Sleep 100ms
Escape
Wait+Screen@15s /Start a task/
Type "n"
Wait+Screen@15s /Ask wonderful/
Type "Review RELEASE.md for smoke checklist."
Enter
Wait+Screen@30s /RELEASE_REPLY_OK/
Wait+Screen@15s /Enter send/
Escape
Wait+Screen@10s /Type to reply/
Escape
Wait+Screen@15s /Start a task/
Wait+Screen@15s /Read SNAPSHOT\.md/
Wait+Screen@15s /Review RELEASE\.md/
Wait+Screen@15s /offline smoke checklist/
Screenshot "${out_dir}/10-dashboard-populated-1600.png"
Type "/"
Wait+Screen@10s /╭ Search|Search:/
Type "SNAPSHOT"
Wait+Screen@10s /SNAPSHOT/
Screenshot "${out_dir}/11-dashboard-search-1600.png"
EOF

cat >"${work}/narrow.tape" <<EOF
$(write_common_sets 800 600 12 10)
Hide
Type "${work}/launch-tui.sh"
Enter
Show
Wait+Screen@20s /Read SNAPSHOT\.md/
Type "/"
Wait+Screen@10s /╭ Search|Search:/
Type "SNAPSHOT"
Wait+Screen@10s /SNAPSHOT/
Escape
Wait+Screen@10s /Start a task/
Enter
Wait+Screen@20s /SNAPSHOT_REPLY_OK/
Wait+Screen@15s /fmt\.Println/
Ctrl+O
Wait+Screen@10s /Checking demo notes|Expanded/
Screenshot "${out_dir}/06-session-narrow-800.png"
EOF

cat >"${work}/compact.tape" <<EOF
$(write_common_sets 640 420 13 8)
Hide
Type "${work}/launch-tui.sh"
Enter
Show
Wait+Screen@20s /Read SNAPSHOT\.md/
Type "/"
Wait+Screen@10s /╭ Search|Search:/
Type "SNAPSHOT"
Wait+Screen@10s /SNAPSHOT/
Escape
Wait+Screen@10s /Start a task/
Enter
Wait+Screen@20s /fmt\.Println|SNAPSHOT_REPLY_OK/
Type "?"
Wait+Screen@10s /Keybindings/
Screenshot "${out_dir}/12-compact-help-640.png"
Escape
Wait+Screen@10s /Enter send/
Type "/model"
Wait+Screen@10s /\/model/
Enter
Wait+Screen@15s /wonderful-fast/
Screenshot "${out_dir}/13-compact-model-picker-640.png"
EOF

run_tape() {
  local label="$1" tape="$2"
  echo "qa-snapshots: capturing ${label}..."
  if ! vhs "${tape}"; then
    echo "qa-snapshots: ${label} tape failed" >&2
    echo "----- fake.log -----" >&2
    cat "${work}/fake.log" >&2 || true
    echo "----- server.log -----" >&2
    cat "${work}/server.log" >&2 || true
    exit 1
  fi
}

run_tape "wide 1600x900 screens" "${work}/wide.tape"
run_tape "narrow 800x600 session" "${work}/narrow.tape"
run_tape "compact 640x420 overlays" "${work}/compact.tape"

missing=0
for name in \
  01-dashboard-empty-1600.png \
  02-session-empty-1600.png \
  03-session-transcript-1600.png \
  04-slash-palette-1600.png \
  05-help-modal-1600.png \
  06-session-narrow-800.png \
  07-model-picker-1600.png \
  08-effort-picker-1600.png \
  09-session-search-1600.png \
  10-dashboard-populated-1600.png \
  11-dashboard-search-1600.png \
  12-compact-help-640.png \
  13-compact-model-picker-640.png
do
  path="${out_dir}/${name}"
  if [[ ! -s "${path}" ]]; then
    echo "qa-snapshots: missing or empty ${path}" >&2
    missing=1
  fi
done
if [[ "${missing}" -ne 0 ]]; then
  exit 1
fi

echo "qa-snapshots: wrote screenshots to ${out_dir}"
ls -lh "${out_dir}"/*.png
