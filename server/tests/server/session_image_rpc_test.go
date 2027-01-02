package server_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
	"github.com/crayonlu/wonderful/server/proto"
)

func writeTestPNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 5), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "sample-picture.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func protoErrHasCode(perr *proto.Error, code string) bool {
	if perr == nil {
		return false
	}
	if strings.Contains(perr.Message, code) {
		return true
	}
	b, _ := json.Marshal(perr.Data)
	return strings.Contains(string(b), code)
}

func TestSessionPromptIngestsImageIntoModelTurnAndImageRPC(t *testing.T) {
	p := wftestkit.StartFakeProvider(t, wftestkit.TextStep(wftestkit.SSEOpenAIText("saw image", "stop", nil)))
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "img-ingest")

	pngPath := writeTestPNG(t, 64, 32)
	res := c.mustCall("session/prompt", map[string]any{
		"sessionId": sid,
		"prompt": []map[string]any{
			{"type": "text", "text": "describe attached picture"},
			{"type": "image", "uri": pngPath, "mimeType": "image/png", "name": "sample-picture.png"},
		},
	})
	_ = res

	// Find persisted user attachment on durable session (model ingestion ground truth).
	drv, ok := h.srv.Registry().Driver(sid)
	if !ok {
		t.Fatal("no driver after prompt")
	}
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)
	if cx.Session == nil {
		t.Fatal("no durable session on control seam")
	}
	var stored *message.ImageRef
	for _, e := range cx.Session.Entries(wfdurable.RootConversationID) {
		for _, m := range e.Model {
			if u, ok := m.(message.ItemUser); ok {
				for i := range u.Attachments {
					a := &u.Attachments[i]
					if a.Width == 64 && a.Height == 32 {
						stored = a
					}
				}
			}
		}
	}
	if stored == nil || len(stored.Bytes) == 0 {
		t.Fatal("prompt image was NOT ingested into user turn attachments (silent drop regression)")
	}

	// Fetch via session-scoped RPC using sha prefix: bytes decode and hash-match.
	out := decode[map[string]any](t, c.mustCall("_com.wonderful/session/image", map[string]any{
		"sessionId": sid, "sha256": stored.Sha256[:12],
	}))
	gotBytes, err := base64.StdEncoding.DecodeString(out["data"].(string))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(gotBytes)
	if hex.EncodeToString(sum[:]) != stored.Sha256 {
		t.Fatal("fetched image bytes sha256 mismatch with stored ImageRef")
	}
	if out["mimeType"] != stored.Mime || out["width"].(float64) != 64 || out["height"].(float64) != 32 {
		t.Fatalf("image rpc metadata mismatch: %+v", out)
	}

	// Basename fallback works for live uri references too.
	byName, perr := c.call("_com.wonderful/session/image", map[string]any{
		"sessionId": sid, "path": filepath.Base(pngPath),
	})
	if perr != nil || len(byName) == 0 {
		t.Fatalf("basename lookup failed: %+v", perr)
	}

	// Security: path matching never reads arbitrary files from disk.
	_, perr = c.call("_com.wonderful/session/image", map[string]any{
		"sessionId": sid, "path": "/etc/passwd",
	})
	if !protoErrHasCode(perr, "WF8111") {
		t.Fatalf("expected WF8111 for non-session path, got %+v", perr)
	}
	_, perr = c.call("_com.wonderful/session/image", map[string]any{
		"sessionId": sid, "sha256": "ffffffffffff",
	})
	if !protoErrHasCode(perr, "WF8111") {
		t.Fatalf("expected WF8111 for unknown sha, got %+v", perr)
	}
	_, perr = c.call("_com.wonderful/session/image", map[string]any{})
	if !protoErrHasCode(perr, "WF8110") {
		t.Fatalf("expected WF8110 for empty params, got %+v", perr)
	}
}
