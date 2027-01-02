package server_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wftestkit"
	"github.com/crayonlu/wonderful/server/app"
)

const placeholderImageBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="

func isImageUserChunk(n map[string]any) bool {
	if n["method"] != "session/update" {
		return false
	}
	p, _ := n["params"].(map[string]any)
	upd, _ := p["update"].(map[string]any)
	if upd == nil || upd["sessionUpdate"] != "user_message_chunk" {
		return false
	}
	content, _ := upd["content"].(map[string]any)
	return content["type"] == "image"
}

func assertMetadataOnlyImageChunk(t *testing.T, n map[string]any, wantReplay bool) {
	t.Helper()
	p, _ := n["params"].(map[string]any)
	meta, _ := p["_meta"].(map[string]any)
	replay, _ := meta["com.wonderful/isReplay"].(bool)
	if replay != wantReplay {
		t.Fatalf("isReplay = %v, want %v", replay, wantReplay)
	}
	upd, _ := p["update"].(map[string]any)
	content, _ := upd["content"].(map[string]any)
	if content["mimeType"] != "image/png" || content["uri"] != "shot.png" {
		t.Fatalf("image content = %+v, want image/png shot.png", content)
	}
	if _, has := content["data"]; has {
		t.Fatalf("raw base64 data leaked into image chunk: %+v", content)
	}
	imgMeta, _ := content["_meta"].(map[string]any)
	if imgMeta["com.wonderful/sha256"] != "deadbeef" ||
		imgMeta["com.wonderful/width"] != float64(640) ||
		imgMeta["com.wonderful/height"] != float64(480) {
		t.Fatalf("image _meta = %+v, want deadbeef 640x480", imgMeta)
	}
	raw, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), placeholderImageBase64) || strings.Contains(string(raw), "iVBOR") {
		t.Fatalf("base64 image bytes leaked onto the wire: %s", raw)
	}
}

// TestServerImagePlaceholderLiveAndResumed checks that a real wf-server emits
// metadata-only image user_message_chunk notifications on both a live
// session/prompt carrying an ACP image block and a resumed session/load replay
// of persisted ImageRefs (0207 AC-207-06).
func TestServerImagePlaceholderLiveAndResumed(t *testing.T) {
	p := wftestkit.StartFakeProvider(t,
		wftestkit.TextStep(wftestkit.SSEOpenAIText("ok", "stop", nil)))
	h := newHarness(t, p, app.Options{})
	c := h.dial(nil)
	sid := h.newSession(c, "img")

	c.mustCall("session/prompt", map[string]any{
		"sessionId": sid,
		"prompt": []map[string]any{
			{"type": "text", "text": "describe this"},
			{
				"type": "image", "mimeType": "image/png", "uri": "shot.png",
				"data": placeholderImageBase64,
				"_meta": map[string]any{
					"com.wonderful/sha256": "deadbeefcafe",
					"com.wonderful/width":  640,
					"com.wonderful/height": 480,
				},
			},
		},
	})
	live := c.waitFor(3*time.Second, isImageUserChunk)
	if live == nil {
		t.Fatalf("no live image chunk emitted (frames=%d)", len(c.all()))
	}
	assertMetadataOnlyImageChunk(t, live, false)

	// Persist a durable user turn carrying the inline image reference through
	// the same control seam the server uses for its own history.
	drv, ok := h.srv.Registry().Driver(sid)
	if !ok {
		t.Fatalf("no driver for %s", sid)
	}
	cx := &wfcontrol.ControlCtx{}
	drv.BindControlSeams(cx)
	if cx.Session == nil {
		t.Fatal("control seam did not expose durable session")
	}
	pngBytes, err := base64.StdEncoding.DecodeString(placeholderImageBase64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cx.Session.AppendUserMessage(t.Context(), wfdurable.RootConversationID, message.ItemUser{
		Gen:     1,
		Content: []message.Content{{Type: "text", Text: "replayed prompt"}},
		Attachments: []message.ImageRef{{
			Sha256: "deadbeefcafe", Mime: "image/png", Bytes: pngBytes,
			OriginalPath: "/tmp/shot.png", Width: 640, Height: 480,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	c2 := h.dial(nil)
	c2.mustCall("session/load", map[string]any{"sessionId": sid, "cwd": mustAbs(t)})
	// The live prompt above now also genuinely ingests and persists its image on
	// the turn, so select the manually seeded "shot.png" chunk specifically.
	replayed := c2.waitFor(3*time.Second, func(n map[string]any) bool {
		if !isImageUserChunk(n) {
			return false
		}
		p, _ := n["params"].(map[string]any)
		upd, _ := p["update"].(map[string]any)
		content, _ := upd["content"].(map[string]any)
		return content["uri"] == "shot.png"
	})
	if replayed == nil {
		t.Fatalf("session/load did not replay image chunk (frames=%d)", len(c2.all()))
	}
	assertMetadataOnlyImageChunk(t, replayed, true)
}
