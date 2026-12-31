package server_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

// TestToolEventToDiffContentProducesACPBlock checks the pure server-side
// mapping from write/edit tool arguments to ACP diff content items (0825 AC-1).
func TestToolEventToDiffContentProducesACPBlock(t *testing.T) {
	blocks, ok := app.ToolEventToDiffContent("edit",
		json.RawMessage(`{"path":"/ws/a.go","oldText":"a","newText":"b"}`), "")
	if !ok || len(blocks) != 1 {
		t.Fatalf("edit blocks = %+v ok=%v, want 1 block", blocks, ok)
	}
	b := blocks[0]
	if b.Type != "diff" || b.Path != "/ws/a.go" || b.OldText == nil || *b.OldText != "a" || b.NewText != "b" {
		t.Fatalf("edit diff block = %+v", b)
	}

	// snake_case argument names are accepted as well (issue text form).
	blocks, ok = app.ToolEventToDiffContent("edit",
		json.RawMessage(`{"path":"/ws/a.go","old_string":"a","new_string":"b"}`), "")
	if !ok || len(blocks) != 1 || blocks[0].OldText == nil || *blocks[0].OldText != "a" || blocks[0].NewText != "b" {
		t.Fatalf("snake_case edit blocks = %+v ok=%v", blocks, ok)
	}

	// write: relative path is joined with cwd and oldText is JSON null.
	blocks, ok = app.ToolEventToDiffContent("write",
		json.RawMessage(`{"path":"rel/new.go","content":"hello"}`), "/ws")
	if !ok || len(blocks) != 1 {
		t.Fatalf("write blocks = %+v ok=%v", blocks, ok)
	}
	if blocks[0].Path != "/ws/rel/new.go" || blocks[0].NewText != "hello" {
		t.Fatalf("write block = %+v", blocks[0])
	}
	if blocks[0].OldText != nil {
		t.Fatalf("write oldText must be nil for a new file, got %v", *blocks[0].OldText)
	}
	raw, err := json.Marshal(blocks[0])
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	val, has := obj["oldText"]
	if !has || val != nil {
		t.Fatalf("marshalled diff oldText = %v (present=%v), want explicit null", val, has)
	}
	if obj["type"] != "diff" || obj["path"] != "/ws/rel/new.go" || obj["newText"] != "hello" {
		t.Fatalf("marshalled diff block = %s", raw)
	}

	// edits array produces one diff per edit.
	blocks, ok = app.ToolEventToDiffContent("edit",
		json.RawMessage(`{"path":"/ws/b.go","edits":[{"oldText":"x","newText":"y"},{"oldText":"p","newText":"q"}]}`), "")
	if !ok || len(blocks) != 2 {
		t.Fatalf("edits blocks = %+v ok=%v, want 2", blocks, ok)
	}

	// Unrelated tools and unusable args produce nothing.
	if _, ok := app.ToolEventToDiffContent("read", json.RawMessage(`{"path":"/ws/a.go"}`), ""); ok {
		t.Fatal("read tool produced diff content")
	}
	if _, ok := app.ToolEventToDiffContent("write", json.RawMessage(`{}`), ""); ok {
		t.Fatal("write without path produced diff content")
	}
}

// TestSessionUpdateCarriesACPDiffContent runs a real server + fake provider
// turn whose model calls write: the session/update stream must carry the
// tool_call (with the right toolCallId) and a tool_call_update whose content
// contains the ACP diff block, and the file must really be written.
func TestSessionUpdateCarriesACPDiffContent(t *testing.T) {
	// A short /tmp workspace keeps the path below the high-entropy redaction
	// heuristic (long random temp dirs can look like secret material).
	ws, err := os.MkdirTemp("/tmp", "wfdiff")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	target := filepath.Join(ws, "a.txt")
	args := fmt.Sprintf(`{"path":%q,"content":"hello diff"}`, target)
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write", args)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "diff", ws)
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("write the file")})

	// The write tool actually executed inside the session workspace.
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "hello diff" {
		t.Fatalf("written file = %q err=%v, want hello diff", got, err)
	}

	var toolCallID string
	var diffContent map[string]any
	for _, n := range c.all() {
		if n["method"] != "session/update" {
			continue
		}
		params, _ := n["params"].(map[string]any)
		upd, _ := params["update"].(map[string]any)
		if upd == nil {
			continue
		}
		switch upd["sessionUpdate"] {
		case "tool_call":
			if id, _ := upd["toolCallId"].(string); id == "c1" {
				toolCallID = id
				title, _ := upd["title"].(string)
				if title == "" || title == "c1" || title == "write" {
					t.Fatalf("tool_call title = %q, want a human-readable file path", title)
				}
				if !strings.Contains(title, "a.txt") {
					t.Fatalf("tool_call title = %q, want path containing a.txt", title)
				}
			}
		case "tool_call_update":
			content, _ := upd["content"].([]any)
			if len(content) == 0 {
				continue
			}
			first, _ := content[0].(map[string]any)
			if first["type"] == "diff" {
				diffContent = first
				if id, _ := upd["toolCallId"].(string); id != "c1" {
					t.Fatalf("tool_call_update toolCallId = %q, want c1", id)
				}
			}
		}
	}
	if toolCallID != "c1" {
		t.Fatalf("tool_call toolCallId = %q, want c1 (tool_id mapping)", toolCallID)
	}
	if diffContent == nil {
		t.Fatalf("no tool_call_update carried an ACP diff content block; frames=%d", len(c.all()))
	}
	if diffContent["path"] != target {
		t.Fatalf("diff path = %v, want %s", diffContent["path"], target)
	}
	if diffContent["newText"] != "hello diff" {
		t.Fatalf("diff newText = %v", diffContent["newText"])
	}
	if v, has := diffContent["oldText"]; !has || v != nil {
		t.Fatalf("write diff oldText = %v (present=%v), want null", v, has)
	}
}
