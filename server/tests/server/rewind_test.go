package server_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

type rewindPointsReply struct {
	Points []struct {
		EntryID       uint64 `json:"entryId"`
		CreatedAt     string `json:"createdAt"`
		FileSnapshots int    `json:"numFileSnapshots"`
		PromptPreview string `json:"promptPreview"`
	} `json:"points"`
	CanUndo bool `json:"canUndo"`
}

func rewindList(t *testing.T, c *client, sid string) rewindPointsReply {
	t.Helper()
	raw := c.mustCall("_com.wonderful/rewind/list", map[string]any{"sessionId": sid})
	var out rewindPointsReply
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode rewind/list: %v (%s)", err, raw)
	}
	return out
}

func shortWS(t *testing.T, prefix string) string {
	t.Helper()
	ws, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	return ws
}

// TestServerRewindListRestoreAndUndo drives two write turns through the server,
// then restores the file and conversation to the second checkpoint and undoes
// the restore (0827 AC-1).
func TestServerRewindListRestoreAndUndo(t *testing.T) {
	ws := shortWS(t, "wfrew")
	target := filepath.Join(ws, "a.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c1", "write", fmt.Sprintf(`{"path":%q,"content":"one"}`, target))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done one", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("c2", "write", fmt.Sprintf(`{"path":%q,"content":"two"}`, target))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done two", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "rw", ws)
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("first")})
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("second")})

	if got, err := os.ReadFile(target); err != nil || string(got) != "two" {
		t.Fatalf("after two turns file = %q err=%v", got, err)
	}
	list := rewindList(t, c, sid)
	if len(list.Points) < 2 {
		t.Fatalf("checkpoints = %d, want >= 2", len(list.Points))
	}
	// Checkpoint 2 was taken before turn 2, i.e. after turn 1 wrote "one".
	targetPoint := list.Points[1]
	if targetPoint.PromptPreview != "second" {
		t.Fatalf("second checkpoint prompt = %q", targetPoint.PromptPreview)
	}

	raw := c.mustCall("_com.wonderful/rewind/preview", map[string]any{
		"sessionId": sid, "targetEntryId": targetPoint.EntryID,
	})
	var preview struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(raw, &preview); err != nil {
		t.Fatalf("decode preview: %v (%s)", err, raw)
	}
	if !strings.Contains(strings.Join(preview.Files, ","), "a.txt") {
		t.Fatalf("preview files = %v, want a.txt", preview.Files)
	}

	// Without force the worktree-changed guard reports the conflict and does
	// not touch the disk.
	raw = c.mustCall("_com.wonderful/rewind/to", map[string]any{
		"sessionId": sid, "targetEntryId": targetPoint.EntryID, "scope": "both",
	})
	var conflict struct {
		Success   bool     `json:"success"`
		Conflicts []string `json:"conflicts"`
		Error     string   `json:"error"`
	}
	if err := json.Unmarshal(raw, &conflict); err != nil {
		t.Fatalf("decode conflict result: %v (%s)", err, raw)
	}
	if conflict.Success || !strings.Contains(strings.Join(conflict.Conflicts, ","), "a.txt") || conflict.Error == "" {
		t.Fatalf("expected a reported conflict, got %s", raw)
	}
	if got, _ := os.ReadFile(target); string(got) != "two" {
		t.Fatalf("conflict path modified the file: %q", got)
	}

	raw = c.mustCall("_com.wonderful/rewind/to", map[string]any{
		"sessionId": sid, "targetEntryId": targetPoint.EntryID, "scope": "both", "force": true,
	})
	var res struct {
		Success  bool     `json:"success"`
		Reverted []string `json:"revertedFiles"`
		CanUndo  bool     `json:"canUndo"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("decode rewind/to: %v (%s)", err, raw)
	}
	if !res.Success || !res.CanUndo {
		t.Fatalf("rewind/to result = %s", raw)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "one" {
		t.Fatalf("after rewind file = %q err=%v, want one", got, err)
	}

	raw = c.mustCall("_com.wonderful/rewind/undo", map[string]any{"sessionId": sid})
	var undo struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(raw, &undo); err != nil || !undo.Success {
		t.Fatalf("rewind/undo = %s (err=%v)", raw, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "two" {
		t.Fatalf("after undo file = %q err=%v, want two", got, err)
	}
}

// TestServerRewindRejectsBusySession refuses a rewind while a turn is running
// and leaves the disk untouched (0827 AC-2).
func TestServerRewindRejectsBusySession(t *testing.T) {
	ws := shortWS(t, "wfrewb")
	target := filepath.Join(ws, "a.txt")
	if err := os.WriteFile(target, []byte("sentinel"), 0o644); err != nil {
		t.Fatal(err)
	}
	slow := wftestkit.SSEOpenAITextChunks([]string{"slow ", "answer"}, "stop", nil)
	delay := 300
	p := wftestkit.StartFakeProvider(t, wftestkit.Step{Fixture: &slow, ChunkDelayMS: &delay})
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "rwbusy", ws)

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("go")})
	waitActivity(t, h, sid, "working", 5*time.Second)
	// The runtime flips to running before the checkpoint commit; poll briefly.
	list := rewindList(t, c, sid)
	for i := 0; len(list.Points) == 0 && i < 200; i++ {
		time.Sleep(10 * time.Millisecond)
		list = rewindList(t, c, sid)
	}
	if len(list.Points) == 0 {
		t.Fatal("no checkpoint recorded for the running turn")
	}
	_, perr := c.call("_com.wonderful/rewind/to", map[string]any{
		"sessionId": sid, "targetEntryId": list.Points[0].EntryID, "scope": "files", "force": true,
	})
	if perr == nil || perr.Data.Code != "WF7205" {
		t.Fatalf("rewind on a busy session = %+v, want WF7205", perr)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "sentinel" {
		t.Fatalf("busy rewind touched the worktree: %q err=%v", got, err)
	}
	<-resCh
}

// TestRewindScopedToSingleSession: rewinding session A restores only A's files
// (0827 AC-3).
func TestRewindScopedToSingleSession(t *testing.T) {
	wsA := shortWS(t, "wfrewsa")
	wsB := shortWS(t, "wfrewsb")
	fileA := filepath.Join(wsA, "a.txt")
	fileB := filepath.Join(wsB, "b.txt")
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a1", "write", fmt.Sprintf(`{"path":%q,"content":"a-one"}`, fileA))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("a2", "write", fmt.Sprintf(`{"path":%q,"content":"a-two"}`, fileA))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("b1", "write", fmt.Sprintf(`{"path":%q,"content":"b-one"}`, fileB))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("b2", "write", fmt.Sprintf(`{"path":%q,"content":"b-two"}`, fileB))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sidA := h.newSessionAt(c, "rwa", wsA)
	sidB := h.newSessionAt(c, "rwb", wsB)
	for _, prompt := range []string{"a1", "a2"} {
		c.mustCall("session/prompt", map[string]any{"sessionId": sidA, "prompt": promptText(prompt)})
	}
	for _, prompt := range []string{"b1", "b2"} {
		c.mustCall("session/prompt", map[string]any{"sessionId": sidB, "prompt": promptText(prompt)})
	}
	listA := rewindList(t, c, sidA)
	if len(listA.Points) < 2 {
		t.Fatalf("session A checkpoints = %d", len(listA.Points))
	}
	if _, perr := c.call("_com.wonderful/rewind/to", map[string]any{
		"sessionId": sidA, "targetEntryId": listA.Points[1].EntryID, "scope": "files", "force": true,
	}); perr != nil {
		t.Fatalf("rewind A: %+v", perr)
	}
	if got, _ := os.ReadFile(fileA); string(got) != "a-one" {
		t.Fatalf("session A file = %q, want a-one", got)
	}
	if got, _ := os.ReadFile(fileB); string(got) != "b-two" {
		t.Fatalf("session B file changed by A's rewind: %q", got)
	}
	// B still has its own checkpoints, untouched.
	if listB := rewindList(t, c, sidB); len(listB.Points) < 2 {
		t.Fatalf("session B checkpoints = %d, want >= 2", len(listB.Points))
	}
}
