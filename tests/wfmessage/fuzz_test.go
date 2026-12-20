package wfmessage_test

import (
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// FuzzValidateTurnNoOrphan enforces that a random mix of calls/results never
// produces an invalid "paired" turn: ValidateTurn either rejects (WF4001/2/4)
// or the turn is genuinely paired. It never panics.
func FuzzValidateTurnNoOrphan(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3})
	f.Add([]byte{3, 3, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		items := make([]message.Item, 0, len(data))
		for _, b := range data {
			id := message.ToolCallID(string(rune('a' + b%8)))
			switch b % 3 {
			case 0:
				items = append(items, message.ItemToolCall{ID: id, Name: "t", Gen: 1})
			case 1:
				items = append(items, message.ItemToolResult{ID: id, Gen: 1})
			default:
				items = append(items, message.ItemUser{ID: message.MessageID(id), Gen: 1})
			}
		}
		turn := &message.Turn{Gen: 1, Items: items}
		err := message.ValidateTurn(turn)
		if err == nil && !message.IsPaired(turn) {
			t.Fatal("ValidateTurn accepted but IsPaired rejected")
		}
		switch wfcore.CodeOf(err) {
		case "", wfcore.WF4001, wfcore.WF4002, wfcore.WF4004:
		default:
			t.Fatalf("unexpected code %s (err=%v)", wfcore.CodeOf(err), err)
		}
	})
}
