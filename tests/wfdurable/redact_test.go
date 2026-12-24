package wfdurable_test

import (
	"context"
	"os"
	"strings"
	"testing"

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
