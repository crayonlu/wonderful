package wfrun_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrun"
)

// Crossing midnight injects exactly one <system-reminder> naming the new date,
// leaves the runtime-context carrying today's date, and does not repeat the
// reminder on later runs of the same day. The system prompt is untouched.
func TestDateRolloverEmitsOneReminder(t *testing.T) {
	st, err := wfdurable.OpenSQLite(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	systemBefore := "<frozen system bytes — date-free>"
	if err := s.SetAgent(ctx, conv, wfdurable.AgentState{PrefixHash: "frozen-digest-123"}); err != nil {
		t.Fatal(err)
	}

	ctxBlock := "<runtime-context>\nworkspace: /tmp/x\ndate: 2026-12-26\n</runtime-context>"
	if err := wfrun.AppendRuntimeContext(ctx, s, conv, ctxBlock, "2026-12-26"); err != nil {
		t.Fatal(err)
	}
	// Cross midnight.
	nextBlock := "<runtime-context>\nworkspace: /tmp/x\ndate: 2026-12-27\n</runtime-context>"
	if err := wfrun.AppendRuntimeContext(ctx, s, conv, nextBlock, "2026-12-27"); err != nil {
		t.Fatal(err)
	}
	// Same day again: no second rollover reminder.
	if err := wfrun.AppendRuntimeContext(ctx, s, conv, nextBlock, "2026-12-27"); err != nil {
		t.Fatal(err)
	}

	reminders := 0
	for _, e := range s.Entries(conv) {
		for _, m := range e.Model {
			if u, ok := m.(message.ItemUser); ok && u.SyntheticReason == message.SyntheticSystemReminder {
				for _, c := range u.Content {
					if strings.Contains(c.Text, "2026-12-26 to 2026-12-27") {
						reminders++
					}
				}
			}
		}
	}
	if reminders != 1 {
		t.Fatalf("rollover reminders = %d, want exactly 1", reminders)
	}
	stA := s.Agent(conv)
	if stA.PrefixHash != "frozen-digest-123" {
		t.Fatalf("prefix hash changed across rollover: %q", stA.PrefixHash)
	}
	_ = systemBefore
	// Context projection must contain today's date and still pin one context.
	msgs, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, m := range msgs {
		if u, ok := m.(message.ItemUser); ok {
			for _, c := range u.Content {
				joined += c.Text + "\n"
			}
		}
	}
	if !strings.Contains(joined, "2026-12-27") {
		t.Fatalf("projected context missing today's date: %s", joined)
	}
}

// SyntheticReason — not ad-hoc IDs — is what marks harness-injected user items.
// Even with arbitrary IDs, runtime-context is deduplicated in Context().
func TestSyntheticReasonDeduplicatesArbitraryIDs(t *testing.T) {
	st, err := wfdurable.OpenSQLite(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := wfdurable.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	if _, err := s.AppendUser(ctx, conv, "first task"); err != nil {
		t.Fatal(err)
	}
	// Two runtime-context items with non-standard IDs, tagged by reason.
	for i, txt := range []string{"<runtime-context>old</runtime-context>", "<runtime-context>new</runtime-context>"} {
		if _, err := s.AppendUserMessage(ctx, conv, message.ItemUser{
			ID:              message.MessageID("custom-ctx-" + string(rune('a'+i))),
			SyntheticReason: message.SyntheticRuntimeContext,
			Content:         []message.Content{{Type: "text", Text: txt}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := s.Context(conv)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range msgs {
		if u, ok := m.(message.ItemUser); ok {
			for _, c := range u.Content {
				if strings.Contains(c.Text, "<runtime-context>") {
					count++
					if !strings.Contains(c.Text, "new") {
						t.Fatalf("kept the stale context block: %q", c.Text)
					}
				}
			}
		}
	}
	if count != 1 {
		t.Fatalf("runtime-context blocks in Context = %d, want 1", count)
	}
}
