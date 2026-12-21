package wfweb_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfoutput"
	"github.com/crayonlu/wonderful/internal/wftool"
	"github.com/crayonlu/wonderful/internal/wfweb"
)

func bigHTML(paragraphs int) string {
	var b strings.Builder
	b.WriteString("<html><head><title>Big</title></head><body><h1>BigDoc</h1>")
	for i := range paragraphs {
		fmt.Fprintf(&b, "<p>paragraph %d carries a stable marker line for the spill assertion</p>", i)
	}
	b.WriteString("</body></html>")
	return b.String()
}

// A fetched document that exceeds the inline budget must leave the tool
// pipeline as a shaped view with a spill file, so a large page cannot blow up
// the context window (0307 AC-07).
func TestWebFetchOutputIsShapedAndSpilled(t *testing.T) {
	page := bigHTML(400)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	}))
	defer srv.Close()

	outCfg := wfoutput.DefaultConfig()
	outCfg.SpillDir = t.TempDir()
	outCfg.DenoiseMinBytes = 64
	outCfg.MaxInlineBytes = 1024
	outCfg.HeadBytes = 256
	svc := wfoutput.NewService(outCfg)

	reg := wftool.New(wftool.Options{Shape: svc.ShapeResult})
	if err := reg.Register("web_fetch", wfweb.FetchTool{F: wfweb.NewFetcher(localConfig())}); err != nil {
		t.Fatal(err)
	}

	args, err := json.Marshal(map[string]any{"url": srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.ExecuteBatch(context.Background(), []wfcore.ToolCall{
		{ID: "c1", Name: "web_fetch", Args: args, Index: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].IsError {
		t.Fatalf("fetch failed: %s", res[0].Content)
	}
	if len(res[0].Content) > outCfg.MaxInlineBytes {
		t.Fatalf("inline result %d bytes over budget %d", len(res[0].Content), outCfg.MaxInlineBytes)
	}
	if !strings.Contains(res[0].Content, "recall with token") {
		t.Fatalf("result was not shaped: %q", res[0].Content)
	}
	if !utf8.ValidString(res[0].Content) {
		t.Fatal("shaped view is not valid UTF-8")
	}

	var spill string
	for _, line := range strings.Split(res[0].Content, "\n") {
		if i := strings.Index(line, "full output: "); i >= 0 {
			spill = strings.TrimSuffix(line[i+len("full output: "):], "]")
		}
	}
	if spill == "" {
		t.Fatalf("no spill path in %q", res[0].Content)
	}
	data, err := os.ReadFile(spill)
	if err != nil {
		t.Fatalf("spill unreadable: %v", err)
	}
	for _, want := range []string{"BigDoc", "paragraph 0 ", "paragraph 399 "} {
		if !strings.Contains(string(data), want) {
			t.Errorf("spill missing %q (kept %d bytes)", want, len(data))
		}
	}
	info, err := os.Stat(spill)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("spill mode = %o, want 600", perm)
	}
}
