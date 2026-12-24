package wfdurable_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// A secret the model echoes (in prose, a tool argument or a tool result) must
// never reach the session database in plaintext.
func TestLogRedactsSecretsOnWrite(t *testing.T) {
	const secret = "sk-SECRET-1234567890"
	dir := t.TempDir()
	s := openSession(t, dir)
	s.SetRedactor(func(v string) string { return strings.ReplaceAll(v, secret, "[REDACTED:openai:1]") })

	conv := wfdurable.RootConversationID
	ctx := context.Background()
	if _, err := s.AppendUser(ctx, conv, "deploy with key "+secret); err != nil {
		t.Fatal(err)
	}
	log := s.ConversationLog(conv)
	gen := message.Generation(1)
	call := message.ItemToolCall{ID: "c1", Name: "run_shell", Gen: gen,
		Arguments: []byte(`{"command":"export KEY=` + secret + `"}`)}
	if err := log.RecordAssistant(gen, message.ItemAssistant{
		Gen: gen, Stop: message.StopToolUse,
		Content: []message.AssistantBlock{{Type: "text", Text: "using " + secret}},
	}, []message.ItemToolCall{call}); err != nil {
		t.Fatal(err)
	}
	if err := log.RecordToolResults(gen, []message.ItemToolResult{{
		ID: "c1", Gen: gen, Content: []message.Content{{Type: "text", Text: "token=" + secret}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(dir + "/" + e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("plaintext secret found in %s", e.Name())
		}
	}
}

// The compaction summary is model-produced, so it can quote a secret the user
// pasted. It lands in the same database as everything else.
func TestRecordCompactionIsRedacted(t *testing.T) {
	const secret = "sk-COMPACT-99887766"
	dir := t.TempDir()
	s := openSession(t, dir)
	s.SetRedactor(func(v string) string { return strings.ReplaceAll(v, secret, "[REDACTED:openai:1]") })
	conv := wfdurable.RootConversationID
	log := s.ConversationLog(conv)
	gen := message.Generation(1)
	if _, err := s.AppendUser(context.Background(), conv, "deploy with "+secret); err != nil {
		t.Fatal(err)
	}
	if err := log.RecordCompaction(gen, wfcore.CompactionEvent{
		Summary: "The user configured the key " + secret + " and then asked to deploy.",
		RuntimeState: "<runtime-state>\nbackground_jobs_running:\n- job " + secret +
			"\n</runtime-state>",
		FirstKept:    0,
		TokensBefore: 10,
		TokensAfter:  4,
		Trigger:      "ratio",
		Mode:         "summary",
		Level:        1,
		Details:      map[string]any{"note": "referenced " + secret},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, e := range mustListDir(t, dir) {
		b, err := os.ReadFile(dir + "/" + e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("plaintext secret in compaction record %s", e)
		}
	}
}

func mustListDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// Entry payloads and documents carry model-provided text (team task titles,
// control op arguments, plan/todo state). They go through the same choke point.
func TestEntryPayloadAndDocumentAreRedacted(t *testing.T) {
	const secret = "sk-PAYLOAD-44556677"
	dir := t.TempDir()
	s := openSession(t, dir)
	s.SetRedactor(func(v string) string { return strings.ReplaceAll(v, secret, "[REDACTED:openai:1]") })
	conv := wfdurable.RootConversationID
	ctx := context.Background()
	if _, err := s.Commit(ctx, func(tx *wfdurable.Tx) error {
		tx.Append(conv, "team", 1, nil, map[string]any{
			"task": "rotate the key " + secret,
			"meta": map[string]any{"notes": []any{"uses " + secret}},
		})
		return tx.PutDocument(conv, "wf.todo", 1, map[string]any{
			"items": []map[string]any{{"id": "1", "content": "deploy with " + secret}},
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, e := range mustListDir(t, dir) {
		b, err := os.ReadFile(dir + "/" + e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("plaintext secret in entry payload/document: %s", e)
		}
	}
}
