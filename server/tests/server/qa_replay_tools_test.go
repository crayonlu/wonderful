package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

func TestReplayEmitsThinkingBeforeAssistantText(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "replay-order")

	drv, ok := h.srv.Registry().Driver(sid)
	if !ok {
		t.Fatal("session driver missing")
	}
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)
	if cx.Session == nil {
		t.Fatal("control seam did not expose durable session")
	}
	log := cx.Session.ConversationLog(wfdurable.RootConversationID)
	if err := log.RecordAssistant(1, message.ItemAssistant{
		Content: []message.AssistantBlock{
			{Type: "text", Text: "stored answer first"},
			{Type: "thinking", Text: "stored thinking second"},
			{Type: "text", Text: "stored answer tail"},
			{Type: "reasoning", Text: "stored reasoning tail"},
		},
	}, nil); err != nil {
		t.Fatal(err)
	}

	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid})

	var kinds []string
	var texts []string
	for _, n := range c2.all() {
		_, u := sessionUpdateOf(n)
		if u == nil {
			continue
		}
		kind, _ := u["sessionUpdate"].(string)
		if kind != "agent_thought_chunk" && kind != "agent_message_chunk" {
			continue
		}
		kinds = append(kinds, kind)
		texts = append(texts, contentTextOf(u))
	}
	wantKinds := []string{
		"agent_thought_chunk", "agent_thought_chunk",
		"agent_message_chunk", "agent_message_chunk",
	}
	wantTexts := []string{
		"stored thinking second", "stored reasoning tail",
		"stored answer first", "stored answer tail",
	}
	if strings.Join(kinds, ",") != strings.Join(wantKinds, ",") {
		t.Fatalf("replay kinds = %v, want %v", kinds, wantKinds)
	}
	if strings.Join(texts, ",") != strings.Join(wantTexts, ",") {
		t.Fatalf("replay texts = %v, want %v", texts, wantTexts)
	}
}

func TestMapACPToolKindSearchAndReadTools(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"list_dir", "search"},
		{"glob", "search"},
		{"grep", "search"},
		{"search", "search"},
		{"find", "search"},
		{"filename_search", "search"},
		{"ls", "search"},
		{"list", "search"},
		{"read", "read"},
		{"read_file", "read"},
		{"fs_read", "read"},
		{"write", "edit"},
		{"run_shell", "execute"},
		{"unknown_tool", "other"},
	}
	for _, tc := range cases {
		got := app.MapACPToolKind(tc.name)
		if got != tc.want {
			t.Errorf("MapACPToolKind(%q) = %q, want %q", tc.name, got, tc.want)
		}
		if got == "other" && tc.want != "other" {
			t.Errorf("MapACPToolKind(%q) fell through to other", tc.name)
		}
	}
}

func TestLiveToolCallKindMapsSearchTools(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfkind")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte("kind-check\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("ld-1", "list_dir", `{"path":"."}`)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("listed", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "kind-search", ws)
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("list files")})

	var kind string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range c.all() {
			_, u := sessionUpdateOf(n)
			if u == nil || u["sessionUpdate"] != "tool_call" || u["toolCallId"] != "ld-1" {
				continue
			}
			kind, _ = u["kind"].(string)
		}
		if kind != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if kind != "search" {
		t.Fatalf("live list_dir tool_call kind = %q, want search", kind)
	}
}

func TestLiveToolFinishedCarriesToolOutput(t *testing.T) {
	ws, err := os.MkdirTemp("/tmp", "wfout")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ws) })
	body := "live-tool-output-marker-42"
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte(body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]any{"path": "note.txt"})
	if err != nil {
		t.Fatal(err)
	}
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("rd-1", "read", string(args))),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("read done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSessionAt(c, "live-output", ws)
	c.mustCall("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("read note.txt")})

	var finished map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range c.all() {
			_, u := sessionUpdateOf(n)
			if u == nil || u["sessionUpdate"] != "tool_call_update" || u["toolCallId"] != "rd-1" {
				continue
			}
			if meta, _ := u["_meta"].(map[string]any); meta != nil {
				if appendFlag, _ := meta["com.wonderful/append"].(bool); appendFlag {
					continue
				}
			}
			if st, _ := u["status"].(string); st == "completed" || st == "failed" {
				finished = u
			}
		}
		if finished != nil && strings.Contains(toolContentTextOf(finished), body) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if finished == nil {
		t.Fatal("live tool_finished tool_call_update never arrived")
	}
	got := toolContentTextOf(finished)
	if !strings.Contains(got, body) {
		t.Fatalf("live tool_finished content = %q, want output containing %q", got, body)
	}
	if len(got) > 32<<10 {
		t.Fatalf("live tool_finished content length = %d, want <= 32768", len(got))
	}

	var callKind string
	for _, n := range c.all() {
		_, u := sessionUpdateOf(n)
		if u != nil && u["sessionUpdate"] == "tool_call" && u["toolCallId"] == "rd-1" {
			callKind, _ = u["kind"].(string)
		}
	}
	if callKind != "read" {
		t.Fatalf("live read tool_call kind = %q, want read", callKind)
	}
}
