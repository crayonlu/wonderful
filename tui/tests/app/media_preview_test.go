package app_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/app"
)

func writeSamplePNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: 100, B: uint8(y * 7), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "demo-preview.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAttachChipSendAndImageViewerOpen(t *testing.T) {
	copied := ""
	h := newHarnessWithConfig(t, nil, func(cfg *app.Config) {
		cfg.CopyFunc = func(s string) error { copied = s; return nil }
	})
	h.ready()
	seedSession(h, "s1", "media-sess", filepath.Dir(writeSamplePNG(t)), "idle")
	pngPath := writeSamplePNG(t)
	// Use session cwd for @ token resolution too.
	h.m.SelectSession("s1")

	// /attach <path> attaches chip above composer without touching prompt draft.
	h.runes("/attach " + pngPath)
	h.key("enter")
	sc := h.screen()
	if !strings.Contains(sc, "▣ 1:demo-preview.png") || !strings.Contains(sc, "Attached image") {
		t.Fatalf("image chip bar not shown after /attach:\n%s", sc)
	}

	// Backspace on empty draft removes the chip.
	h.key("backspace")
	if strings.Contains(h.screen(), "▣ 1:demo-preview.png") {
		t.Fatalf("Backspace on empty draft did not remove image chip:\n%s", h.screen())
	}

	// Attach again and send prompt with text -> session/prompt carries image block.
	h.runes("/attach " + pngPath)
	h.key("enter")
	h.runes("what is in this picture?")
	h.key("enter")
	time.Sleep(200 * time.Millisecond)
	calls := h.rpc.callsOf("session/prompt")
	if len(calls) == 0 {
		t.Fatal("session/prompt was not called")
	}
	rawBlocks, ok := calls[len(calls)-1].Params["prompt"].([]any)
	if !ok {
		t.Fatalf("session/prompt prompt is not block list: %T", calls[len(calls)-1].Params["prompt"])
	}
	foundImage := false
	for _, raw := range rawBlocks {
		b, ok := raw.(map[string]any)
		if ok && b["type"] == "image" {
			foundImage = true
			meta, _ := b["_meta"].(map[string]any)
			if meta["com.wonderful/localPath"] != pngPath {
				t.Fatalf("image block localPath meta = %v, want %s", meta["com.wonderful/localPath"], pngPath)
			}
		}
	}
	if !foundImage {
		t.Fatalf("session/prompt missing image block: %+v", rawBlocks)
	}

	// Seed a transcript image badge locally and click it -> pinned image modal + tea.Image.
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       map[string]any{"type": "text", "text": "[image: image/png " + pngPath + " 64x32]"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 5},
	})
	_ = h.m.View()
	lines := strings.Split(h.screen(), "\n")
	badgeY, badgeX := -1, -1
	for i, l := range lines {
		if idx := strings.Index(l, "[image:"); idx >= 0 {
			badgeY, badgeX = i, idx
			break
		}
	}
	if badgeY < 0 {
		t.Fatalf("image badge line not rendered:\n%s", h.screen())
	}
	_, cmd := h.m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: badgeX, Y: badgeY})
	h.m.RunCmd(cmd)
	v := h.m.View()
	if len(v.Images) != 1 || v.Images[0].Image == nil || v.Images[0].Image.Bounds().Dx() != 64 {
		t.Fatalf("expected pinned modal with 64px image in View().Images, got %+v\n%s", len(v.Images), h.screen())
	}
	if !strings.Contains(h.screen(), "Copy image") || !strings.Contains(h.screen(), "[Open]") {
		t.Fatalf("pinned image viewer action buttons missing:\n%s", h.screen())
	}
	// Copy path via 'p' uses injected CopyFunc (safe, never touches real clipboard).
	h.key("p")
	if copied != pngPath {
		t.Fatalf("p did not copy image local path via CopyFunc: %q", copied)
	}
	h.key("esc")
	if len(h.m.View().Images) != 0 {
		t.Fatal("Esc did not close pinned image modal / clear tea.Image overlays")
	}
}

func TestHoverPreviewOptInAndMouseLeave(t *testing.T) {
	h := newHarness(t, nil)
	h.writeConfig("[ui]\nhover_preview = true\n")
	h.rebuild()
	h.ready()
	if h.m.View().MouseMode != tea.MouseModeAllMotion {
		t.Fatalf("hover_preview=true did not enable MouseModeAllMotion: %v", h.m.View().MouseMode)
	}
	pngPath := writeSamplePNG(t)
	seedSession(h, "s1", "hover-media", filepath.Dir(pngPath), "idle")
	h.m.SelectSession("s1")
	h.notify("session/update", map[string]any{
		"sessionId": "s1",
		"update": map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": "Look at this: ![pic](" + pngPath + ")"},
		},
		"_meta": map[string]any{"com.wonderful/seq": 1},
	})
	_ = h.m.View()
	lines := strings.Split(h.screen(), "\n")
	hy, hx := -1, -1
	for i, l := range lines {
		if idx := strings.Index(l, "[image:"); idx >= 0 {
			hy, hx = i, idx+2
			break
		}
	}
	if hy < 0 {
		t.Fatalf("markdown image token not rendered:\n%s", h.screen())
	}
	_, cmd := h.m.Update(tea.MouseMotionMsg{X: hx, Y: hy})
	h.m.RunCmd(cmd) // runs 120ms settle tick + image decode commands
	v := h.m.View()
	if len(v.Images) != 1 || v.Images[0].Image == nil {
		t.Fatalf("hover did not show image preview in View().Images (got %d)\n%s", len(v.Images), h.screen())
	}
	// Move mouse away to header row -> hover preview disappears immediately.
	_, cmd = h.m.Update(tea.MouseMotionMsg{X: 2, Y: 1})
	h.m.RunCmd(cmd)
	if got := len(h.m.View().Images); got != 0 {
		t.Fatalf("moving mouse off image left %d preview images on screen", got)
	}
}

func TestAltVPasteImageAndTextFallbackAndDashboardDispatch(t *testing.T) {
	pngPath := writeSamplePNG(t)
	rawPNG, err := os.ReadFile(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	mode := "image"
	h := newHarnessWithConfig(t, func(r *fakeRPC) {
		r.setHandler("session/new", func(map[string]any) any {
			return map[string]any{"sessionId": "s-dash-media"}
		})
		r.setHandler("session/prompt", func(map[string]any) any { return map[string]any{} })
	}, func(cfg *app.Config) {
		cfg.PasteMediaFunc = func(ctx context.Context) ([]byte, string, error) {
			if mode == "image" {
				return rawPNG, "", nil
			}
			return nil, "pasted clipboard text", nil
		}
	})
	h.ready()
	seedSession(h, "s1", "paste-media", filepath.Dir(pngPath), "idle")
	h.m.SelectSession("s1")

	// Alt+V with image in clipboard -> image chip attached above session composer.
	_, cmd := h.m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModAlt})
	h.m.RunCmd(cmd)
	if !strings.Contains(h.screen(), "▣ 1:clip-") {
		t.Fatalf("Alt+V image did not attach clipboard PNG chip:\n%s", h.screen())
	}

	// Alt+V with text-only clipboard -> text inserted into draft.
	mode = "text"
	h.runes("prefix ")
	_, cmd = h.m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModAlt})
	h.m.RunCmd(cmd)
	if !strings.Contains(h.screen(), "prefix pasted clipboard text") {
		t.Fatalf("Alt+V text fallback did not append clipboard text to draft:\n%s", h.screen())
	}

	// Bracketed paste of an image path line auto-attaches as chip, not raw text.
	_, cmd = h.m.Update(tea.PasteMsg{Content: pngPath + "\n"})
	h.m.RunCmd(cmd)
	if !strings.Contains(h.screen(), "▣ 2:") {
		t.Fatalf("pasting image file path did not create second image chip:\n%s", h.screen())
	}

	// Dashboard /attach then free-text dispatch carries images into the new session's first prompt.
	h.rebuild()
	h.ready()
	clickAt(h, 10, findRow(h.screen(), "Start a task…"))
	h.runes("/attach " + pngPath)
	h.key("enter")
	if !strings.Contains(h.screen(), "1 image(s) attached") {
		t.Fatalf("Dashboard composer caption did not show attached image count:\n%s", h.screen())
	}
	h.runes("describe this image from dashboard")
	h.key("enter")
	time.Sleep(250 * time.Millisecond)
	newCalls := h.rpc.callsOf("session/new")
	promptCalls := h.rpc.callsOf("session/prompt")
	if len(newCalls) == 0 || len(promptCalls) == 0 {
		t.Fatalf("expected session/new and session/prompt from Dashboard dispatch, got new=%d prompt=%d", len(newCalls), len(promptCalls))
	}
	rawBlocks, ok := promptCalls[len(promptCalls)-1].Params["prompt"].([]any)
	if !ok {
		t.Fatalf("Dashboard session/prompt prompt is not block list: %T", promptCalls[len(promptCalls)-1].Params["prompt"])
	}
	foundImg := false
	for _, rb := range rawBlocks {
		if b, ok := rb.(map[string]any); ok && b["type"] == "image" {
			foundImg = true
		}
	}
	if !foundImg {
		t.Fatalf("Dashboard-attached image missing from new session prompt: %+v", rawBlocks)
	}
}
