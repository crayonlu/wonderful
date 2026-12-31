package server_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

// sessionUpdateOf returns the outer params and inner ACP update of a
// session/update notification, or nil when n is not one.
func sessionUpdateOf(n map[string]any) (map[string]any, map[string]any) {
	if n["method"] != "session/update" {
		return nil, nil
	}
	p, _ := n["params"].(map[string]any)
	u, _ := p["update"].(map[string]any)
	return p, u
}

func updateKind(n map[string]any) string {
	_, u := sessionUpdateOf(n)
	if u == nil {
		return ""
	}
	s, _ := u["sessionUpdate"].(string)
	return s
}

func isAppendToolUpdate(n map[string]any) bool {
	if updateKind(n) != "tool_call_update" {
		return false
	}
	_, u := sessionUpdateOf(n)
	meta, _ := u["_meta"].(map[string]any)
	app, _ := meta["com.wonderful/append"].(bool)
	return app
}

func contentTextOf(u map[string]any) string {
	content, _ := u["content"].(map[string]any)
	s, _ := content["text"].(string)
	return s
}

func toolContentTextOf(u map[string]any) string {
	items, _ := u["content"].([]any)
	var b strings.Builder
	for _, it := range items {
		m, _ := it.(map[string]any)
		inner, _ := m["content"].(map[string]any)
		if inner != nil {
			b.WriteString(fmt.Sprint(inner["text"]))
		} else if s, ok := m["text"].(string); ok {
			b.WriteString(s)
		}
	}
	return b.String()
}

// TestServerProjectsThinkingProgressCompactionAndError verifies that live
// wf.event.v1 frames emitted through hub.PublishAgent (and custom hub events)
// project to their dedicated ACP session/update variants instead of falling
// into session_info_update (0834 AC-1).
func TestServerProjectsThinkingProgressCompactionAndError(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "projection")
	bus := h.srv.Hub()

	// Exact JSON keys emitted by wfcore.MarshalAgentEvent via hub.PublishAgent.
	bus.PublishAgent(sid, wfcore.TextDelta{Gen: 1, Text: "live text"})
	bus.Publish(sid, "thinking_delta", 1,
		json.RawMessage(`{"schema":"wf.event.v1","type":"thinking_delta","text":"reasoning step"}`), false)
	bus.PublishAgent(sid, wfcore.ToolStarted{Gen: 1, ID: "tc-1", Name: "run_shell"})
	bus.PublishAgent(sid, wfcore.ToolProgressed{Gen: 1, ID: "tc-1", Kind: "output_chunk",
		Payload: map[string]any{"text": "chunk one\n"}})
	bus.PublishAgent(sid, wfcore.ToolProgressed{Gen: 1, ID: "tc-1", Kind: "output_chunk",
		Payload: map[string]any{"text": "chunk two\n"}})
	bus.Publish(sid, "tool_started", 1,
		json.RawMessage(`{"type":"tool_started","tool_id":"tc-2","name":"write","rawInput":{"path":"a.txt"}}`), false)
	bus.PublishAgent(sid, wfcore.ToolFinished{Gen: 1, ID: "tc-1", Name: "run_shell", OK: true})
	bus.Publish(sid, "tool_finished", 1,
		json.RawMessage(`{"type":"tool_finished","tool_id":"tc-2","name":"write","ok":false,"text":"write failed"}`), false)
	bus.Publish(sid, "compaction_applied", 1,
		json.RawMessage(`{"type":"compaction_applied","summary":"compacted 3 items"}`), false)
	bus.PublishAgent(sid, wfcore.ErrorEvent{Code: wfcore.WF3301})

	if n := c.waitFor(5*time.Second, func(n map[string]any) bool {
		return updateKind(n) == "error"
	}); n == nil {
		t.Fatal("error session/update never arrived")
	}

	var thought, compaction, errUpd map[string]any
	var toolCall1, toolCall2 map[string]any
	var finished1, finished2 map[string]any
	var chunks []string
	for _, n := range c.all() {
		_, u := sessionUpdateOf(n)
		if u == nil {
			continue
		}
		switch u["sessionUpdate"] {
		case "session_info_update":
			t.Fatalf("unexpected session_info_update: %+v", u)
		case "agent_thought_chunk":
			thought = u
		case "tool_call":
			switch u["toolCallId"] {
			case "tc-1":
				toolCall1 = u
			case "tc-2":
				toolCall2 = u
			}
		case "tool_call_update":
			if meta, _ := u["_meta"].(map[string]any); meta != nil {
				if appendFlag, _ := meta["com.wonderful/append"].(bool); appendFlag {
					chunks = append(chunks, toolContentTextOf(u))
					continue
				}
			}
			switch u["toolCallId"] {
			case "tc-1":
				finished1 = u
			case "tc-2":
				finished2 = u
			}
		case "compaction":
			compaction = u
		case "error":
			errUpd = u
		}
	}
	if thought == nil || contentTextOf(thought) != "reasoning step" {
		t.Fatalf("agent_thought_chunk = %+v, want reasoning step", thought)
	}
	if toolCall1 == nil || toolCall1["title"] != "run_shell" || toolCall1["kind"] != "execute" ||
		toolCall1["status"] != "in_progress" {
		t.Fatalf("tool_call tc-1 = %+v", toolCall1)
	}
	if toolCall2 == nil || toolCall2["kind"] != "edit" || !strings.Contains(fmt.Sprint(toolCall2["rawInput"]), "a.txt") {
		t.Fatalf("tool_call tc-2 rawInput/kind = %+v", toolCall2)
	}
	if title, _ := toolCall2["title"].(string); title != "a.txt" {
		t.Fatalf("tool_call tc-2 title = %q, want a.txt", title)
	}
	if strings.Join(chunks, "") != "chunk one\nchunk two\n" {
		t.Fatalf("streamed tool chunks = %q, want both chunks in order", chunks)
	}
	if finished1 == nil || finished1["status"] != "completed" {
		t.Fatalf("tool_finished tc-1 = %+v", finished1)
	}
	if finished2 == nil || finished2["status"] != "failed" || toolContentTextOf(finished2) != "write failed" {
		t.Fatalf("tool_finished tc-2 = %+v", finished2)
	}
	if compaction == nil || compaction["summary"] != "compacted 3 items" {
		t.Fatalf("compaction update = %+v", compaction)
	}
	if meta, _ := compaction["_meta"].(map[string]any); meta["com.wonderful/type"] != "compaction" {
		t.Fatalf("compaction meta = %+v", meta)
	}
	if errUpd == nil || errUpd["code"] != "WF3301" || errUpd["message"] == "" {
		t.Fatalf("error update = %+v", errUpd)
	}
}

// TestReplayPreservesThinkingToolInputAndToolResult checks that session/load
// projects reasoning blocks, tool arguments and tool results (with status and
// bounded output) from the durable log (0834 AC-3).
func TestReplayPreservesThinkingToolInputAndToolResult(t *testing.T) {
	p := wftestkit.StartFakeProvider(t)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "replay")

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
			{Type: "reasoning", Text: "replay thinking"},
			{Type: "text", Text: "replay answer"},
		},
	}, []message.ItemToolCall{{
		ID: "tool-1", Name: "run_shell", Arguments: json.RawMessage(`{"command":"echo hi"}`),
	}}); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", 40<<10)
	if err := log.RecordToolResults(1, []message.ItemToolResult{
		{ID: "tool-1", Content: []message.Content{{Type: "text", Text: "replay output"}}, IsError: true},
		{ID: "tool-2", Content: []message.Content{{Type: "text", Text: big}}, IsError: false},
	}); err != nil {
		t.Fatal(err)
	}

	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid})

	var thought, answer, call, result1, result2 map[string]any
	for _, n := range c2.all() {
		params, u := sessionUpdateOf(n)
		if u == nil {
			continue
		}
		if meta, _ := params["_meta"].(map[string]any); meta["com.wonderful/isReplay"] != true {
			t.Fatalf("non-replay notification during session/load: %+v", n)
		}
		switch u["sessionUpdate"] {
		case "agent_thought_chunk":
			thought = u
		case "agent_message_chunk":
			answer = u
		case "tool_call":
			call = u
		case "tool_call_update":
			switch u["toolCallId"] {
			case "tool-1":
				result1 = u
			case "tool-2":
				result2 = u
			}
		}
	}
	if thought == nil || contentTextOf(thought) != "replay thinking" {
		t.Fatalf("replayed thinking = %+v", thought)
	}
	if answer == nil || contentTextOf(answer) != "replay answer" {
		t.Fatalf("replayed assistant text = %+v", answer)
	}
	if call == nil || call["toolCallId"] != "tool-1" || call["title"] != "echo hi" ||
		call["kind"] != "execute" || !strings.Contains(fmt.Sprint(call["rawInput"]), "echo hi") {
		t.Fatalf("replayed tool_call = %+v", call)
	}
	if result1 == nil || result1["status"] != "failed" || toolContentTextOf(result1) != "replay output" {
		t.Fatalf("replayed failed tool result = %+v", result1)
	}
	if result2 == nil || result2["status"] != "completed" {
		t.Fatalf("replayed completed tool result = %+v", result2)
	}
	if got := len(toolContentTextOf(result2)); got == 0 || got > 32<<10 {
		t.Fatalf("replayed tool output length = %d, want 1..32768", got)
	}
}

// TestLiveShellOutputStreamsToAttachedClient drives a real turn where the model
// calls run_shell on a chatty command and verifies an attached client receives
// incremental tool_call_update frames before the turn ends (0834 AC-4).
func TestLiveShellOutputStreamsToAttachedClient(t *testing.T) {
	cmd := `{"command":"for i in 1 2 3 4; do echo chunk-$i; sleep 0.35; done"}`
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIToolCall("sh-call", "run_shell", cmd)),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("shell done", "stop", nil)),
	)
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "live-shell")

	resCh := c.callAsync("session/prompt", map[string]any{"sessionId": sid, "prompt": promptText("run echo loop")})
	deadline := time.Now().Add(12 * time.Second)
	for c.count(isAppendToolUpdate) < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		select {
		case <-resCh:
			t.Fatal("turn finished before incremental tool_call_update frames arrived")
		default:
		}
	}
	select {
	case <-resCh:
		t.Fatal("turn finished before incremental tool_call_update frames arrived")
	default:
	}
	var chunks []string
	var sawCall bool
	for _, n := range c.all() {
		if updateKind(n) == "tool_call" {
			_, u := sessionUpdateOf(n)
			if u["toolCallId"] == "sh-call" {
				sawCall = true
			}
		}
		if isAppendToolUpdate(n) {
			_, u := sessionUpdateOf(n)
			if u["toolCallId"] != "sh-call" {
				t.Fatalf("append chunk has wrong toolCallId: %v", u["toolCallId"])
			}
			chunks = append(chunks, toolContentTextOf(u))
		}
	}
	if !sawCall {
		t.Fatal("no tool_call for sh-call")
	}
	if len(chunks) < 2 || !strings.Contains(strings.Join(chunks, ""), "chunk-") {
		t.Fatalf("expected at least 2 incremental shell output chunks, got %q", chunks)
	}

	select {
	case res := <-resCh:
		if res.err != nil || res.perr != nil {
			t.Fatalf("session/prompt failed: err=%v perr=%+v", res.err, res.perr)
		}
		var out struct {
			StopReason string `json:"stopReason"`
		}
		if err := json.Unmarshal(res.res, &out); err != nil || out.StopReason != "end_turn" {
			t.Fatalf("session/prompt result = %s (err=%v)", res.res, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("session/prompt never returned")
	}
}
