package wfrun_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// imageURLs pulls every image data URL out of a recorded request body.
func imageURLs(t *testing.T, body string) []string {
	t.Helper()
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("request body: %v", err)
	}
	var urls []string
	for _, m := range req.Messages {
		if len(m.Content) == 0 || m.Content[0] != '[' {
			continue
		}
		var parts []struct {
			Type     string `json:"type"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		if err := json.Unmarshal(m.Content, &parts); err != nil {
			continue
		}
		for _, p := range parts {
			if p.Type == "image_url" && strings.HasPrefix(p.ImageURL.URL, "data:image/") {
				urls = append(urls, p.ImageURL.URL)
			}
		}
	}
	return urls
}

// AC-207-02 end to end: the provider receives the persisted bytes, and a
// resumed run sends exactly the same image.
func TestAttachImageReplayAcrossRuns(t *testing.T) {
	ws := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ws, "shot.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	ok := func(text string) wftestkit.Step {
		return wftestkit.TextStep(wftestkit.SSEOpenAIText(text, "stop", nil))
	}
	p := wftestkit.StartFakeProvider(t, ok("seen"), ok("again"))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))
	t.Setenv("WF_SESSION_ID", "att")

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "att")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "what is this", SessionID: "att", Attachments: []string{path}}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	first := imageURLs(t, p.Bodies()[0])
	if len(first) != 1 {
		t.Fatalf("first request image parts = %d", len(first))
	}

	// Resume in the same session: the recorded image is replayed byte for byte.
	var out2 bytes.Buffer
	w2 := wfheadless.NewWriter(wfheadless.FormatPlain, &out2, "att")
	if _, err := run(t, wfcli.HeadlessRequest{Prompt: "again", SessionID: "att"}, w2); err != nil {
		t.Fatal(err)
	}
	second := imageURLs(t, p.Bodies()[1])
	if len(second) != 1 || second[0] != first[0] {
		t.Fatalf("replayed image differs:\n%s\n%s", first, second)
	}
}

// A rejected attachment leaves a visible placeholder and never fails the run.
func TestAttachRejectedShowsPlaceholder(t *testing.T) {
	ws := t.TempDir()
	path := filepath.Join(ws, "broken.png")
	if err := os.WriteFile(path, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	sandboxEnv(t, writeConfig(t, p.BaseURL()))

	var out bytes.Buffer
	w := wfheadless.NewWriter(wfheadless.FormatPlain, &out, "bad")
	resp, err := run(t, wfcli.HeadlessRequest{Prompt: "look", SessionID: "bad", Attachments: []string{path}}, w)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Exit != wfcore.ExitStop {
		t.Fatalf("exit = %s", resp.Exit)
	}
	body := p.Bodies()[0]
	if !strings.Contains(body, "attachment omitted") || !strings.Contains(body, "wrong_format") {
		t.Fatalf("placeholder missing from the request:\n%s", body)
	}
	if len(imageURLs(t, body)) != 0 {
		t.Fatal("rejected image reached the provider")
	}
}
