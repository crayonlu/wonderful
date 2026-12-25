package wfheadless_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfwirecheck"
)

// Parallel tool goroutines emit progress events concurrently with model text
// deltas; the Writer must emit dense seq 0..N with no interleaved JSON lines,
// and run_result must carry the full assistant text.
func TestStreamJSONConcurrentOnAgentIsDenseAndValid(t *testing.T) {
	var buf bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatStreamJSON, &buf, "conc")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_ = w.OnAgent(context.Background(), wfcore.ToolProgressed{ID: messageID(g), Payload: map[string]any{"text": strings.Repeat("x", 200), "i": i}})
			}
		}(g)
	}
	for i := 0; i < 100; i++ {
		_ = w.OnAgent(context.Background(), wfcore.TextDelta{Gen: 1, Text: "a"})
	}
	wg.Wait()
	_, err := w.Result(wfheadless.StopReasonStop, wfheadless.Usage{TotalTokens: 10})
	if err != nil {
		t.Fatal(err)
	}
	objs, iss := wfwirecheck.NDJSONIssues(buf.Bytes(), true)
	if len(iss) != 0 {
		t.Fatalf("NDJSON issues: %v (first bytes: %.120s)", iss, buf.Bytes())
	}
	if len(objs) != 8*50+100+1 {
		t.Fatalf("records = %d", len(objs))
	}
	last := objs[len(objs)-1]
	if last["type"] != "run_result" || last["text"] != strings.Repeat("a", 100) {
		t.Fatalf("run_result wrong: type=%v textLen=%d", last["type"], len(fmt.Sprint(last["text"])))
	}
	for _, m := range objs[:len(objs)-1] {
		b, _ := json.Marshal(m)
		if !json.Valid(b) {
			t.Fatal("corrupted JSON event object")
		}
	}
}

func messageID(g int) message.ToolCallID { return message.ToolCallID(fmt.Sprintf("c%d", g)) }
