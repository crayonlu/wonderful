package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/app"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func TestFormatOpResultCoversCoreOpsAndBoundsSize(t *testing.T) {
	cases := []struct {
		name    string
		op      string
		args    string
		result  string
		want    string
		wantErr reducer.EntryKind
	}{
		{"compact", "context.compact", `{"hint":"tests"}`, `{"summary":"summarized context","freedTokens":200}`, "compacted context", reducer.EntryCompaction},
		{"status", "context.status", `{}`, `{"tokens":{"used":512,"window":8192},"percent":6}`, "tokens.used: 512", reducer.EntryNotice},
		{"usage", "usage.get", `{}`, `{"totalTokens":512,"sessions":2}`, "totalTokens: 512", reducer.EntryNotice},
		{"cost", "cost.get", `{}`, `{"totalCost":0.25}`, "totalCost: 0.25", reducer.EntryNotice},
		{"doctor", "doctor.run", `{}`, `{"status":"healthy","warnings":0}`, "status: healthy", reducer.EntryNotice},
		{"skills empty", "skill.list", `{}`, `[]`, "none configured", reducer.EntryNotice},
		{"skills", "skill.list", `{}`, `[{"name":"review"},{"name":"test"}]`, "review", reducer.EntryNotice},
		{"mcp", "mcp.list", `{}`, `{"servers":[{"name":"fs"}]}`, "fs", reducer.EntryNotice},
		{"hooks", "hooks.list", `{}`, `["pre-commit"]`, "pre-commit", reducer.EntryNotice},
		{"models", "model.list", `{}`, `[{"id":"m1"},{"id":"m2"}]`, "m1", reducer.EntryNotice},
		{"model set", "model.set", `{"model":"new/model"}`, `{}`, "model set to new/model", reducer.EntryNotice},
		{"effort", "effort.set", `{"effort":"high"}`, `{}`, "effort set to high", reducer.EntryNotice},
		{"rename", "session.rename", `{"title":"New Title"}`, `{}`, "session renamed to New Title", reducer.EntryNotice},
		{"plan enter", "plan.enter", `{"goal":"refactor"}`, `{"status":"active"}`, "status: active", reducer.EntryNotice},
		{"plan view", "plan.view", `{}`, `{}`, "no active plan", reducer.EntryNotice},
		{"unknown empty", "custom.op", `{}`, `{}`, "custom.op: ok", reducer.EntryNotice},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, text := app.FormatOpResult(tc.op, json.RawMessage(tc.args), json.RawMessage(tc.result))
			if kind != tc.wantErr {
				t.Fatalf("kind = %q, want %q", kind, tc.wantErr)
			}
			if text == "" || !strings.Contains(text, tc.want) {
				t.Fatalf("text = %q, want substring %q", text, tc.want)
			}
			if len(text) > 512 || strings.Count(text, "\n")+1 > 12 {
				t.Fatalf("unbounded text (%d bytes, %d lines): %q", len(text), strings.Count(text, "\n")+1, text)
			}
		})
	}

	// Oversized JSON (> 4 KiB) must degrade to a bounded compact summary.
	big := `{"payload":"` + strings.Repeat("x", 9000) + `"}`
	kind, text := app.FormatOpResult("custom.big", json.RawMessage(`{}`), json.RawMessage(big))
	if kind != reducer.EntryNotice || text == "" || len(text) > 512 {
		t.Fatalf("large result = (%q, %d bytes)", kind, len(text))
	}
	// Huge list responses are bounded to 12 lines and 512 bytes.
	items := make([]string, 100)
	for i := range items {
		items[i] = `{"name":"item-` + strings.Repeat("z", 80) + `"}`
	}
	_, text = app.FormatOpResult("skill.list", json.RawMessage(`{}`), json.RawMessage("["+strings.Join(items, ",")+"]"))
	if text == "" || len(text) > 512 || strings.Count(text, "\n")+1 > 12 {
		t.Fatalf("huge list not bounded (%d bytes, %d lines)", len(text), strings.Count(text, "\n")+1)
	}
}

func installOpFeedbackHandler(h *harness) {
	h.rpc.setHandler("_com.wonderful/op/call", func(params map[string]any) any {
		op, _ := params["op"].(string)
		switch op {
		case "op.list":
			return map[string]any{"ok": true, "result": []map[string]any{
				{"id": "op.list"}, {"id": "context.status"}, {"id": "context.compact"},
				{"id": "usage.get"}, {"id": "cost.get"}, {"id": "doctor.run"},
				{"id": "skill.list"}, {"id": "mcp.list"}, {"id": "hooks.list"},
				{"id": "model.list"}, {"id": "model.set"}, {"id": "effort.set"},
				{"id": "session.rename"}, {"id": "plan.enter"}, {"id": "plan.view"},
			}}
		case "context.status":
			return map[string]any{"ok": true, "result": map[string]any{
				"tokens": map[string]any{"used": 512, "window": 8192}, "percent": 6,
			}}
		case "usage.get":
			return map[string]any{"ok": true, "result": map[string]any{"totalTokens": 512, "sessions": 2}}
		case "doctor.run":
			return map[string]any{"ok": true, "result": map[string]any{"status": "healthy", "warnings": 0}}
		case "skill.list":
			return map[string]any{"ok": true, "result": []map[string]any{{"name": "review"}}}
		case "model.set":
			return map[string]any{"ok": true, "result": map[string]any{"model": "new/model"}}
		case "session.rename":
			return map[string]any{"ok": true, "result": map[string]any{"title": "Renamed Title"}}
		case "context.compact":
			return map[string]any{"ok": true, "result": map[string]any{
				"summary": "summarized context", "freedTokens": 200,
			}}
		default:
			return map[string]any{"ok": true, "result": map[string]any{}}
		}
	})
}

func TestAppSlashOpFeedbackRendersInTranscriptAndUpdatesHeader(t *testing.T) {
	h := newHarness(t, nil)
	installOpFeedbackHandler(h)
	h.ready()
	seedSession(h, "s1", "op-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	// Startup discovery must not add transcript entries.
	for _, e := range h.m.State().Sessions["s1"].Entries {
		if strings.Contains(e.Text, "op.list") || strings.Contains(e.Text, "skill.list") {
			t.Fatalf("startup discovery polluted transcript: %+v", e)
		}
	}

	type step struct {
		input string
		want  string
	}
	for _, s := range []step{
		{"/status", "tokens.used: 512"},
		{"/usage", "totalTokens: 512"},
		{"/doctor", "status: healthy"},
		{"/skills", "review"},
		{"/model new/model", "model set to new/model"},
		{"/rename Renamed Title", "session renamed to Renamed Title"},
	} {
		h.runes(s.input)
		h.key("enter")
		if !strings.Contains(h.screen(), s.want) {
			t.Fatalf("%q did not render %q in transcript:\n%s", s.input, s.want, h.screen())
		}
	}
	if got := h.m.State().Roster["s1"].ModelID; got != "new/model" {
		t.Fatalf("roster model = %q, want new/model", got)
	}
	if got := h.m.State().Roster["s1"].Title; got != "Renamed Title" {
		t.Fatalf("roster title = %q, want Renamed Title", got)
	}
	if !strings.Contains(h.screen(), "wonderful / Renamed Title") || !strings.Contains(h.screen(), "new/model") {
		t.Fatalf("header/status bar did not refresh instantly:\n%s", h.screen())
	}
}

func TestAppCompactOpAppendsCompactionEntry(t *testing.T) {
	h := newHarness(t, nil)
	installOpFeedbackHandler(h)
	h.ready()
	seedSession(h, "s1", "compact-session", "/tmp", "idle")
	h.m.SelectSession("s1")

	h.runes("/compact focus on tests")
	h.key("enter")
	var found *reducer.Entry
	entries := h.m.State().Sessions["s1"].Entries
	for i := range entries {
		if entries[i].Kind == reducer.EntryCompaction {
			found = &entries[i]
		}
	}
	if found == nil {
		t.Fatalf("no EntryCompaction appended: %+v", entries)
	}
	if !strings.Contains(found.Text, "compacted context") || !strings.Contains(found.Text, "summarized context") {
		t.Fatalf("compaction text = %q", found.Text)
	}
	if !strings.Contains(h.screen(), "summarized context") {
		t.Fatalf("compaction entry not visible in transcript:\n%s", h.screen())
	}
}
