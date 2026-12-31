package wfcore_test

import (
	"encoding/json"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

func TestMarshalThinkingDelta(t *testing.T) {
	b, err := wfcore.MarshalAgentEvent(wfcore.ThinkingDelta{Gen: 2, Text: "reason step"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["schema"] != wfcore.EventSchema || m["type"] != "thinking_delta" {
		t.Fatalf("wire = %s", b)
	}
	if m["text"] != "reason step" || int(m["generation"].(float64)) != 2 {
		t.Fatalf("payload = %s", b)
	}
}
