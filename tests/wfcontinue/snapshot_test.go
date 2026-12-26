package wfcontinue_test

import (
	"context"
	"encoding/json"
	"strings"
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
	// The snapshot stores a reference, so the messages must already be in the
	// durable log (as they are in a real run: append first, then request).
	if _, err := s.AppendUser(ctx, conv, "hi"); err != nil {
		t.Fatal(err)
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
	// The stored document must be a reference: no request body bytes persisted.
	doc, ok := s.Document(conv, "wf.continue")
	if !ok {
		t.Fatal("wf.continue missing")
	}
	var raw map[string]any
	if err := json.Unmarshal(doc.Value, &raw); err != nil {
		t.Fatal(err)
	}
	if _, present := raw["body"]; present {
		t.Fatal("wf.continue still stores a raw request body")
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

// The snapshot document goes through the session redactor: a secret embedded in
// system instructions or messages must not sit in wf.continue (BF-0404-SNAPSHOT).
func TestSnapshotRedactsStoredParameters(t *testing.T) {
	dir := t.TempDir()
	mgr, err := wfdurable.OpenManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	s, err := mgr.Open("redacted-snap")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "sk-ant-api03-snapshotsmustneverpersistthisvalue0123456789ABCDEFGHIJKL"
	s.SetRedactor(func(txt string) string {
		return strings.ReplaceAll(txt, secret, "[REDACTED:credential:1]")
	})
	conv := wfdurable.RootConversationID
	ctx := context.Background()
	req := &wfcore.Request{
		Model: "m", System: []byte("token=" + secret),
		Messages: []message.Message{message.ItemUser{Content: []message.Content{{Type: "text", Text: "key is " + secret}}}},
	}
	if _, err := s.AppendUser(ctx, conv, "key is "+secret); err != nil {
		t.Fatal(err)
	}
	snap, err := wfcontinue.SnapshotOf(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := wfcontinue.SaveSnapshot(ctx, s, conv, snap); err != nil {
		t.Fatal(err)
	}
	doc, ok := s.Document(conv, "wf.continue")
	if !ok {
		t.Fatal("wf.continue missing")
	}
	if strings.Contains(string(doc.Value), secret) {
		t.Fatalf("snapshot document contains the raw secret: %s", doc.Value)
	}
}
