package wfrun_test

import (
	"context"
	"os"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// AC-404-08: a committed turn refuses redelivery; an uncommitted snapshot is
// resent byte-for-byte without appending a user message.
func TestResendSnapshot(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})),
		wftestkit.TextStep(wftestkit.SSEOpenAIText("pong again", "stop", &wftestkit.Usage{Input: 5, Output: 1, Total: 6})),
	)
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	ctx := context.Background()

	if _, err := wfrun.Run(ctx, wfcli.HeadlessRequest{
		Prompt: "hi", SessionID: "resend-1", Model: "fake/model", MaxTurns: 1,
	}); err != nil {
		t.Fatal(err)
	}
	// The first turn committed, so the stored snapshot is no longer resendable.
	if _, err := wfrun.Run(ctx, wfcli.HeadlessRequest{SessionID: "resend-1", Resend: true}); wfcore.CodeOf(err) != wfcore.WF5407 {
		t.Fatalf("committed resend = %v, want WF5407", err)
	}

	// Install an uncommitted snapshot, as a crashed turn would leave behind.
	mgr, err := wfdurable.OpenManager(os.Getenv("WF_SESSION_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open("resend-1")
	if err != nil {
		t.Fatal(err)
	}
	conv := wfdurable.RootConversationID
	snap, err := wfcontinue.SnapshotOf(&wfcore.Request{
		Model: "fake/model",
		Messages: []message.Message{message.ItemUser{
			Content: []message.Content{{Type: "text", Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := wfcontinue.SaveSnapshot(ctx, s, conv, snap); err != nil {
		t.Fatal(err)
	}
	beforeUsers := countUsers(s, conv)
	beforeHits := p.Hits()

	resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{SessionID: "resend-1", Resend: true})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	if p.Hits() != beforeHits+1 {
		t.Fatalf("provider hits = %d, want %d", p.Hits(), beforeHits+1)
	}
	if got := countUsers(s, conv); got != beforeUsers {
		t.Fatalf("resend appended a user message: %d -> %d", beforeUsers, got)
	}
}

func countUsers(s *wfdurable.Session, conv wfdurable.ConversationID) int {
	n := 0
	for _, e := range s.Entries(conv) {
		if e.Kind == wfdurable.KindUser {
			n++
		}
	}
	return n
}
