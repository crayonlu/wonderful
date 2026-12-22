package wfcontinue_test

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontinue"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

func TestSnapshotRoundtrip(t *testing.T) {
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open("s1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conv := wfdurable.RootConversationID
	req := &wfcore.Request{
		Model: "m", System: []byte("sys"), ReasoningEffort: "low", MaxOutputTokens: 64,
		Messages: []message.Message{message.ItemUser{Content: []message.Content{{Type: "text", Text: "hi"}}}},
	}
	snap, err := wfcontinue.SnapshotOf(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := wfcontinue.SaveSnapshot(ctx, s, conv, snap); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := wfcontinue.LoadSnapshot(s, conv)
	if err != nil || !ok {
		t.Fatalf("load = %v, %v", ok, err)
	}
	back, err := wfcontinue.RequestOf(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if back.Model != "m" || string(back.System) != "sys" || back.ReasoningEffort != "low" || len(back.Messages) != 1 {
		t.Fatalf("request = %+v", back)
	}

	// Resend succeeds while uncommitted, then MarkCommitted blocks it.
	again, err := wfcontinue.ResumeLastRequest(&loaded, func() (string, []byte, error) {
		return loaded.Digest, loaded.Body, nil
	})
	if err != nil || again == nil {
		t.Fatalf("resend = %v", err)
	}
	if err := wfcontinue.MarkCommitted(ctx, s, conv); err != nil {
		t.Fatal(err)
	}
	committed, _, _ := wfcontinue.LoadSnapshot(s, conv)
	if _, err := wfcontinue.ResumeLastRequest(&committed, func() (string, []byte, error) {
		return committed.Digest, committed.Body, nil
	}); wfcore.CodeOf(err) != wfcore.WF5407 {
		t.Fatalf("committed snapshot still resendable: %v", err)
	}
}
